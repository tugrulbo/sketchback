package main

// The plan gate: before coding Claude draws the plan on the board and waits for the user's answer with ask_approval. The user
// says "✓ Approve" or "✎ Correct" on the card on the board (writes the correction or draws it); until then the tool
// returns and is called again (every 45 s, like listen). The gate is in memory only: if the server closes Claude asks again.
// With options it is a choice instead: Claude drew 2-4 designs, each in its own frame; the card asks "Which one?" and the
// user picks one on the card or with the "✓ Pick this" button above it on the board. The answer is "pick:<id>".

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

var gateWait = 45 * time.Second // below the 60 s answer limit of Claude Code

// how the answers begin: helpers.go looks for them
const (
	pickedText   = "✓ the user picked:"
	approvedText = "✓ the user approved the plan."
)

const gateSilence = 20 // after this many empty returns (~15 min) Claude stops waiting

type gate struct {
	ID       string    `json:"id"`
	Question string    `json:"question"`
	Elements []string  `json:"elements,omitempty"`
	Options  []choice  `json:"options,omitempty"`
	Asked    time.Time `json:"asked"`

	answer, note string
	done         chan struct{}
}

var gates = struct {
	sync.Mutex
	m      map[string]*gate // board → open gate
	silent map[string]int
}{m: map[string]*gate{}, silent: map[string]int{}}

// openGate opens a gate on the board; if the same question is waiting already it returns that one.
func openGate(board, question string, elements []string, options []choice) *gate {
	gates.Lock()
	defer gates.Unlock()
	if g := gates.m[board]; g != nil && g.answer == "" && g.Question == question {
		g.Elements, g.Options = elements, options
		return g
	}
	g := &gate{ID: newID(), Question: question, Elements: elements, Options: options, Asked: time.Now(), done: make(chan struct{})}
	gates.m[board] = g
	gates.silent[board] = 0
	return g
}

// pendingGate is the open gate for the window to show (nil if none).
func pendingGate(board string) *gate {
	gates.Lock()
	defer gates.Unlock()
	if g := gates.m[board]; g != nil && g.answer == "" {
		c := *g
		return &c
	}
	return nil
}

func answerGate(board, id, answer, note string) (*gate, error) {
	pick, picking := strings.CutPrefix(answer, "pick:")
	if answer != "approve" && answer != "revise" && !picking {
		return nil, errors.New("answer must be approve, revise or pick:<id>")
	}
	gates.Lock()
	defer gates.Unlock()
	g := gates.m[board]
	if g == nil || g.ID != id || g.answer != "" {
		return nil, errors.New(tr("this approval request is no longer open"))
	}
	if picking && !slices.ContainsFunc(g.Options, func(o choice) bool { return o.ID == pick }) {
		return nil, errors.New(tr("there is no such option"))
	}
	g.answer, g.note = answer, strings.TrimSpace(note)
	close(g.done)
	return g, nil
}

// takeGate closes an answered gate (Claude got the answer).
func takeGate(board string, g *gate) {
	gates.Lock()
	defer gates.Unlock()
	if gates.m[board] == g {
		delete(gates.m, board)
		delete(gates.silent, board)
	}
}

type approvalIn struct {
	Board    string   `json:"board" jsonschema:"board the plan is drawn on"`
	Question string   `json:"question,omitempty" jsonschema:"short question to the user, in their language (default: 'Shall I start with this plan?', with options 'Which one?')"`
	Elements []string `json:"elements,omitempty" jsonschema:"boxes of the plan; highlighted on the board when the user points at the card"`
	Options  []choice `json:"options,omitempty" jsonschema:"design options (2-4): for each its frame (or box) on the board and a short name; the user picks one"`
}

// choice one design to choose from: the frame (or shape) it is drawn in.
type choice struct {
	ID    string `json:"id" jsonschema:"id of the frame the option is drawn in (shape:frame, label 'A · …')"`
	Label string `json:"label" jsonschema:"short name (e.g. 'A · Board with phases')"`
}

func askApproval(ctx context.Context, store *Store, hub *Hub, brain *Brain, in approvalIn) (toolOut, error) {
	v, err := store.Get(in.Board)
	if err != nil {
		return toolOut{}, err
	}
	if hub.ClientCount() == 0 {
		return toolOut{}, errors.New("no window is open: tell the user to open the app, the plan will wait for approval on the board")
	}
	onBoard := func(id string) bool {
		return slices.ContainsFunc(v.Elements, func(e Element) bool { return str(e, "id") == id })
	}
	var opts []choice
	for _, o := range in.Options {
		if !onBoard(o.ID) {
			return toolOut{}, fmt.Errorf("the option %q is not on the board: draw it first (every option in its own frame)", o.ID)
		}
		if o.Label = shorten(strings.TrimSpace(o.Label), 60); o.Label == "" {
			o.Label = o.ID
		}
		opts = append(opts, o)
	}
	if len(opts) == 1 || len(opts) > 4 {
		return toolOut{}, errors.New("give 2-4 options (no options for a single plan)")
	}
	q := shorten(strings.TrimSpace(in.Question), 300)
	if q == "" && opts != nil {
		q = "Hangisi?"
	} else if q == "" {
		q = tr("Shall I start with this plan?")
	}
	var ids []string
	for _, id := range in.Elements {
		if onBoard(id) {
			ids = append(ids, id)
		}
	}
	g := openGate(in.Board, q, ids, opts)
	if !slices.Contains(hub.OpenBoards(), in.Board) {
		hub.Broadcast("", Op{"type": "focus", "board": in.Board})
	}
	hub.Broadcast(in.Board, Op{"type": "gate", "board": in.Board, "gate": pendingGate(in.Board)})

	timer := time.NewTimer(gateWait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return toolOut{}, ctx.Err()
	case <-timer.C:
		gates.Lock()
		gates.silent[in.Board]++
		n := gates.silent[in.Board]
		gates.Unlock()
		if n >= gateSilence {
			return textOut("the user has not answered for %d minutes: stop waiting and say in the chat that the plan is waiting for approval on the board (the card stays open; ask_approval again later)", int(gateWait.Minutes()*gateSilence)), nil
		}
		return textOut("no answer yet (the card is on the user's screen): repeat the same call; do not start on code before approval"), nil
	case <-g.done:
	}
	takeGate(in.Board, g)
	note := ""
	if g.note != "" {
		note = "\nthe user's note: " + g.note
	}
	if pick, ok := strings.CutPrefix(g.answer, "pick:"); ok {
		label := pick
		for _, o := range g.Options {
			if o.ID == pick {
				label = o.Label
			}
		}
		return textOut(pickedText+" %s (%s).%s\nCarry out the one picked; if there is a note change it accordingly. Do not delete the other options (the user compares). "+
			"Write the decision with map_board decisions.", label, pick, note), nil
	}
	if g.answer == "approve" {
		return textOut(approvedText+"%s\nCarry it out now. Set status:\"doing\" on the box you start, status:\"done\" on a finished one and tie it to its place in the code with code:\"file:line\" "+
			"(apply_ops update). If the plan changes ask_approval again.", note), nil
	}
	out, err := readBoard(ctx, store, hub, brain, getBoardIn{Board: in.Board, small: true}, false)
	if err != nil {
		return toolOut{}, err
	}
	out.Text = fmt.Sprintf("✎ the user asked for a correction.%s\nLook at their changes and notes on the board, correct the plan, then call ask_approval again; do not start on code before approval.\n\n%s", note, out.Text)
	return out, nil
}
