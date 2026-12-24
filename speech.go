package main

// Talking while drawing: the words the user says or types (native/talk.go) are tied by the server to the elements drawn or pointed at meanwhile;
// so "this box" carries which box it is. Sound does not reach the server and is not stored, only the text goes into the board file.
// Instant signs: concepts the brain recognises in the words (by code, no tokens) and, if Claude is listening (listen), its short reply.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	maxSpeech     = 200
	maxSpeechText = 1000
	touchBefore   = 1500 * time.Millisecond // what was drawn right before the words is "this" too
	touchAfter    = 2500 * time.Millisecond // a drawing finished after the words ended
	speakingMax   = 30 * time.Second        // words whose end never came (window closed)
	maxSilences   = 3
)

var (
	listenQuiet = 2500 * time.Millisecond // after a pause this long it is Claude's turn
	listenMax   = 45 * time.Second        // must stay below the 60 s answer limit of Claude Code
)

type Speech struct {
	ID       string    `json:"id"`
	Time     time.Time `json:"time"` // when the words ended
	Text     string    `json:"text"`
	Elements []string  `json:"elements,omitempty"` // drawn or changed while speaking
	Pointed  []string  `json:"pointed,omitempty"`  // pointed at with the mouse or selected
	Mapped   bool      `json:"mapped,omitempty"`   // worked into the map
}

type speechIn struct {
	ID       string   `json:"id"` // existing words: correct the text, an empty text deletes them
	Text     string   `json:"text"`
	Ms       int64    `json:"ms"` // how long the words took
	Pointed  []string `json:"pointed"`
	Speaking bool     `json:"speaking"` // started to speak, no text yet
	End      bool     `json:"end"`      // switched the microphone off
}

// ---------- live state (in memory only) ----------

type touch struct {
	id string
	at time.Time
}

type talkState struct {
	seq      int64 // grows with everything the user says or draws
	last     time.Time
	speaking time.Time
	called   int64 // the turn at which the user called "Claude, …"
	ended    int64
	touches  []touch
}

type talkBook struct {
	mu     sync.Mutex
	boards map[string]*talkState
	silent map[string]int // viewer + board → silent returns in a row
}

func (t *talkBook) with(board string, fn func(*talkState)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := t.boards[board]
	if s == nil {
		s = &talkState{}
		t.boards[board] = s
	}
	fn(s)
}

// heard: up to which moment (ms) the viewer was given the words. listened: up to which turn listen returned.
var (
	heard    = &seenTracker{m: map[string]int64{}}
	listened = &seenTracker{m: map[string]int64{}}
)

// drawnBy are the elements the operations really drew: arrows following a moved shape do not count.
func drawnBy(old []Element, ops []Op) []string {
	ids := touchedIDs(old, ops)
	var out []string
	for id := range ids {
		if i := indexOf(old, id); i >= 0 && str(old[i], "type") == "arrow" && (ids[str(old[i], "from")] || ids[str(old[i], "to")]) {
			continue
		}
		if id != "" {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

// touchedLocked writes what the user drew into the live state; ties it to words that just ended without an element. Call it holding s.mu.
func (s *Store) touchedLocked(b *Board, old []Element, ops []Op) {
	if len(ops) == 0 || onlyMeasured(old, ops) {
		return
	}
	now, ids := time.Now(), drawnBy(old, ops)
	s.talk.with(b.ID, func(t *talkState) {
		t.seq++
		t.last = now
		t.touches = slices.DeleteFunc(t.touches, func(x touch) bool { return now.Sub(x.at) > time.Minute })
		for _, id := range ids {
			t.touches = append(t.touches, touch{id, now})
		}
	})
	if n := len(b.Speech); n > 0 {
		last := b.Speech[n-1]
		if len(last.Elements) == 0 && !last.Mapped && now.Sub(last.Time) < touchAfter {
			if last.Elements = existing(b.Elements, ids); len(last.Elements) > 0 {
				b.Speech = slices.Clone(b.Speech)
				b.Speech[n-1] = last
				s.scheduleSaveLocked(b)
				s.hub.Broadcast(b.ID, Op{"type": "speech", "board": b.ID, "speech": last, "where": last.where(b.Elements)})
			}
		}
	}
}

func existing(els []Element, ids []string) []string {
	var out []string
	for _, id := range ids {
		if indexOf(els, id) >= 0 && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out[:min(len(out), 12)]
}

// where are the elements the words are tied to, by the names the user sees.
func (x Speech) where(els []Element) string {
	kinds := map[string]string{"rect": "box", "ellipse": "ellipse", "diamond": "decision", "arrow": "arrow", "line": "line", "pen": "hand drawing", "text": "text", "comment": "note"}
	var out []string
	for _, id := range slices.Concat(x.Elements, x.Pointed) {
		i := indexOf(els, id)
		if i < 0 {
			continue
		}
		name := strings.Join(strings.Fields(str(els[i], "label")+str(els[i], "text")), " ")
		if name = shorten(name, 24); name == "" && str(els[i], "shape") == "image" {
			name = tr("picture")
		} else if name == "" {
			name = tr(kinds[str(els[i], "type")])
		}
		if name != "" && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	if len(out) > 4 {
		out = append(out[:4], "…")
	}
	return strings.Join(out, ", ")
}

// Speak stores the words; existing words that come with an empty text are deleted.
func (s *Store) Speak(board string, in speechIn) (*Speech, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.boards[board]
	if b == nil {
		return nil, fmt.Errorf("%w: %s", ErrNoBoard, board)
	}
	now := time.Now()
	if in.Speaking || in.End {
		s.talk.with(board, func(t *talkState) {
			t.speaking, t.ended = now, 0 // if the user started to speak again the old end does not count
			if in.End {
				t.speaking = time.Time{}
				t.seq++
				t.ended, t.last = t.seq, now
			}
		})
		return nil, nil
	}
	text := strings.Join(strings.Fields(in.Text), " ")
	if runes(text) > maxSpeechText {
		return nil, fmt.Errorf(tr("words can have at most %d characters"), maxSpeechText)
	}
	var out *Speech
	if in.ID != "" {
		i := slices.IndexFunc(b.Speech, func(x Speech) bool { return x.ID == in.ID })
		if i < 0 {
			return nil, errors.New(tr("these words are gone"))
		}
		b.Speech = slices.Clone(b.Speech)
		if text == "" {
			b.Speech = slices.Delete(b.Speech, i, i+1)
		} else {
			// corrected words go to Claude again
			b.Speech[i].Text, b.Speech[i].Time, b.Speech[i].Mapped = text, now, false
			out = &b.Speech[i]
		}
	} else {
		if text == "" {
			return nil, errors.New(tr("there are no words"))
		}
		x := Speech{ID: "say-" + newID()[:6], Time: now, Text: text, Pointed: existing(b.Elements, in.Pointed)}
		from := now.Add(-min(time.Duration(max(in.Ms, 0))*time.Millisecond, time.Minute) - touchBefore)
		s.talk.with(board, func(t *talkState) {
			var ids []string
			for _, o := range t.touches {
				if o.at.After(from) {
					ids = append(ids, o.id)
				}
			}
			x.Elements = existing(b.Elements, ids)
			t.seq++
			t.last, t.speaking = now, time.Time{}
			if callsClaude(text) {
				t.called = t.seq
			}
		})
		if len(x.Elements)+len(x.Pointed) == 0 {
			x.Pointed = existing(b.Elements, b.Selection)
		}
		x.Pointed = slices.DeleteFunc(x.Pointed, func(id string) bool { return slices.Contains(x.Elements, id) })
		b.Speech = append(slices.Clone(b.Speech), x)
		b.Speech = b.Speech[max(0, len(b.Speech)-maxSpeech):]
		out = &b.Speech[len(b.Speech)-1]
	}
	b.Updated = now // the map does not know these words
	s.scheduleSaveLocked(b)
	s.hub.Broadcast("", Op{"type": "boards"})
	if out != nil {
		c := *out
		out = &c
	}
	return out, nil
}

// SpeechMapped counts the words the viewer heard as worked into the map; what was said meanwhile waits.
func (s *Store) SpeechMapped(board, viewer string) {
	until, ok := heard.get(viewer, board)
	if !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.boards[board]
	if b == nil {
		return
	}
	list, changed := slices.Clone(b.Speech), false
	for i := range list {
		if !list[i].Mapped && list[i].Time.UnixMilli() <= until {
			list[i].Mapped, changed = true, true
		}
	}
	if changed {
		b.Speech = list
		s.scheduleSaveLocked(b)
	}
}

// callsClaude: do the words start by calling Claude? Speech recognition may write the name in different ways.
func callsClaude(text string) bool {
	first, _, _ := strings.Cut(foldText(text), " ")
	first = strings.TrimFunc(first, func(r rune) bool { return !unicode.IsLetter(r) })
	return slices.Contains([]string{"claude", "cloud", "klod", "clod", "klot", "klaud", "kloud"}, first)
}

// ---------- instant sign from the brain ----------

type knownThing struct {
	Name     string `json:"name"`
	Boards   int    `json:"boards"`
	Decision string `json:"decision,omitempty"`
}

// KnownIn are concepts in the words known from other boards, and a decision about them. Text matching only.
func (b *Brain) KnownIn(board, text string) []knownThing {
	out := []knownThing{}
	said := " " + strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return ' '
	}, foldText(text))
	project := b.store.projectOf(board)
	v := b.view()
	for _, c := range v.Concepts {
		k := foldText(c.Name)
		if k == "claude" && callsClaude(text) { // a call, not a subject
			continue
		}
		others := slices.DeleteFunc(slices.Clone(c.Boards), func(id string) bool { return id == board })
		// the start of a word is enough, so that it can take an ending; short names match by chance
		if len(others) == 0 || runes(k) < 3 || !strings.Contains(said, " "+k) || runes(k) < 5 && !strings.Contains(said+" ", " "+k+" ") {
			continue
		}
		x := knownThing{Name: c.Name, Boards: len(others)}
		for _, p := range v.Projects {
			for _, bb := range p.Boards {
				if p.ID != project || bb.Map == nil || bb.ID == board || x.Decision != "" {
					continue
				}
				if i := slices.IndexFunc(bb.Map.Decisions, func(d string) bool { return matches(k, d) }); i >= 0 {
					x.Decision = shorten(bb.Map.Decisions[i], 90)
				}
			}
		}
		if out = append(out, x); len(out) == 2 {
			break
		}
	}
	return out
}

// ---------- text for Claude ----------

// speechLines are words the viewer has not heard yet and that are not in the map.
func speechLines(sb *strings.Builder, viewer string, v BoardView, full bool) (n int) {
	last, _ := heard.get(viewer, v.ID)
	name := func(ids []string) string {
		out := make([]string, len(ids))
		for i, id := range ids {
			out[i] = id
			if at := indexOf(v.Elements, id); at >= 0 {
				if l := str(v.Elements[at], "label") + str(v.Elements[at], "text"); l != "" {
					out[i] += fmt.Sprintf(" %q", shorten(strings.Join(strings.Fields(l), " "), 30))
				}
			} else {
				out[i] += " (deleted)"
			}
		}
		return strings.Join(out, ", ")
	}
	for _, x := range v.Speech {
		if !full && (x.Mapped || x.Time.UnixMilli() <= last) {
			continue
		}
		if n++; n == 1 {
			sb.WriteString("SPEECH (what the user said while drawing; may have been written by a machine, with wrong words):\n")
		}
		fmt.Fprintf(sb, "- %q", x.Text)
		if len(x.Elements) > 0 {
			sb.WriteString(" · drew meanwhile: " + name(x.Elements))
		}
		if len(x.Pointed) > 0 {
			sb.WriteString(" · pointed at: " + name(x.Pointed))
		}
		sb.WriteByte('\n')
	}
	if k := len(v.Speech); k > 0 {
		heard.set(viewer, v.ID, v.Speech[k-1].Time.UnixMilli())
	}
	return n
}

// ---------- listen: Claude listening live ----------

type listenIn struct {
	Board string `json:"board" jsonschema:"board id"`
	Reply string `json:"reply,omitempty" jsonschema:"a very short answer to what you just heard, in the user's language (at most 140 characters; e.g. 'Got it: stock feeds sales' or a single question); shows on the user's screen at once"`
}

const talkRequest = `The user talks while drawing; you listen. The board and the brain are in this message.
1. Call listen(board): it returns with what the user said and drew when they pause.
2. Write your answer in reply of the next listen: what you understood in one short sentence, or a single question. Not every word needs an answer.
   If the user clearly asked for something (e.g. "put a box here") do it first with a small drawing, then go back to listening.
3. Call again after a silence; stop when the server says so or the user ends the talk, then map the board with map_board.
Do not write long texts in the chat in between: the user is looking at the board.`

func listen(ctx context.Context, store *Store, hub *Hub, brain *Brain, in listenIn) (toolOut, error) {
	v, err := store.Get(in.Board)
	if err != nil {
		return toolOut{}, err
	}
	if !slices.Contains(hub.OpenBoards(), in.Board) {
		return toolOut{}, errors.New("the user is not looking at this board: open it with show_board or ask on which board to talk")
	}
	if r := strings.TrimSpace(in.Reply); r != "" {
		hub.Broadcast(in.Board, Op{"type": "speech", "board": in.Board, "reply": shorten(r, 140)})
	}
	viewer := viewerOf(ctx)
	key := viewer + "\x00" + in.Board
	base, ok := listened.get(viewer, in.Board)
	if !ok {
		last, _ := heard.get(viewer, in.Board)
		store.talk.with(in.Board, func(t *talkState) { base = t.seq })
		if slices.ContainsFunc(v.Speech, func(x Speech) bool { return !x.Mapped && x.Time.UnixMilli() > last }) {
			base = -1 // there are words from before you listened
		}
	}
	hub.Broadcast(in.Board, Op{"type": "speech", "board": in.Board, "listening": true})
	defer hub.Broadcast(in.Board, Op{"type": "speech", "board": in.Board, "listening": false})

	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for end := time.Now().Add(listenMax); ; {
		var fresh, done bool
		var seq int64
		store.talk.with(in.Board, func(t *talkState) {
			now := time.Now()
			seq, done = t.seq, t.ended > max(base, 0)
			talking := !t.speaking.IsZero() && now.Sub(t.speaking) < speakingMax
			fresh = t.seq > base && (done || t.called > base || !talking && now.Sub(t.last) > listenQuiet)
		})
		if fresh {
			listened.set(viewer, in.Board, seq)
			store.talk.quiet(key, false)
			out, err := readBoard(ctx, store, hub, brain, getBoardIn{Board: in.Board, small: true}, true)
			if err != nil {
				return toolOut{}, err
			}
			if done {
				out.Text += "\n\nThe user ended the talk: stop listening, map the board with map_board (reading, links, unsure)."
			}
			return out, nil
		}
		if time.Now().After(end) {
			listened.set(viewer, in.Board, max(base, 0))
			if store.talk.quiet(key, true) >= maxSilences {
				store.talk.quiet(key, false)
				return textOut("silent for a long time: stop listening, tell the user to say \"listen\" again when they are ready"), nil
			}
			return textOut("silent: call again"), nil
		}
		select {
		case <-ctx.Done():
			return toolOut{}, ctx.Err()
		case <-tick.C:
		}
	}
}

// quiet counts silent returns in a row.
func (t *talkBook) quiet(key string, silent bool) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !silent {
		delete(t.silent, key)
		return 0
	}
	t.silent[key]++
	return t.silent[key]
}
