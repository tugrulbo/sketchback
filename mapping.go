package main

// The Map loop: the user draws → Claude writes what it read on the "How I read it" card (map_board) →
// the user confirms or corrects → the corrections go into the next mapping.

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

var ErrStaleMap = errors.New("the board or the map changed; read the current version again")

// Reading: how Claude read something in the drawing; pointing at it on the card highlights Elements on the board.
type Reading struct {
	Text     string   `json:"text" jsonschema:"what this drawing/text means (short, in the user's language, e.g. 'stock feeds sales')"`
	Elements []string `json:"elements,omitempty" jsonschema:"ids of the elements that say so"`

	Fit          string `json:"fit,omitempty" jsonschema:"relation to what the brain knows: new | fits (agrees with what is known) | conflicts (contradicts an earlier decision or fact)"`
	Against      string `json:"against,omitempty" jsonschema:"with conflicts: the earlier decision or fact it contradicts, as written in the brain"`
	AgainstBoard string `json:"against_board,omitempty" jsonschema:"with conflicts: id of the board of the earlier decision"`
}

// Reply: the user's answer on the card (Question is set) or a free correction (Question is empty).
type Reply struct {
	Question string    `json:"question,omitempty"`
	Answer   string    `json:"answer"`
	Time     time.Time `json:"time"`
}

func (r Reply) String() string {
	if r.Question == "" {
		return "correction: " + r.Answer
	}
	return fmt.Sprintf("%q → %s", r.Question, r.Answer)
}

func joinReplies(rs []Reply) string {
	out := make([]string, len(rs))
	for i, r := range rs {
		out[i] = r.String()
	}
	return strings.Join(out, " · ")
}

// mapRequest is what "Map" sends to Claude; the in-app chat and the MCP prompt "map" use the same text.
func mapRequest(board string) string {
	return fmt.Sprintf(`Map: read the board %s, study it and work it into the brain. The board and a short digest of the brain are in this message: do not call get_board again; call get_brain only to search (query) for a subject that is not in the digest.
1. Read everything the user drew: handwriting, shapes, arrows, colours, marks (★, !, ?, crossed out), things standing side by side.
   SPEECH, if there is any, explains the drawing: "this" is the element named next to it. If words and drawing do not agree ask in unsure.
   The user's answers and corrections outrank your reading. Compare what you read with the decisions, links and notes.
2. Call map_board with the source_version in the BOARD part. If the board changed meanwhile read it again with get_board and write the map from the new reading.
   The server keeps the old map: write only what is new or changed, do not repeat the old. Write texts in the user's language.
   - reading: how you read the drawing, piece by piece, with the ids of the elements. The user will check it.
     fit: new / fits / conflicts. With conflicts write the earlier decision in against; the user picks on the card which one holds,
     do not pick yourself and do not put the new one in decisions. Leave reading out if you are only working in an answer and your reading did not change.
   - links: relations the drawing tells (stock → feeds → sales); often these are the arrows. Use the names of concepts as in the
     brain; do not add relations the user did not draw. The server makes an arrow between two named shapes the proof; if something else tells the
     relation (text, standing side by side, a hand drawing) write the ids of its elements in elements.
   - same: if you saw another name of a concept in the brain and it is certainly the same thing; else ask in unsure.
   - decisions: only new decisions the user really made; not your suggestion or guess.
   - changed: if the user clearly changed a decision, the old one, the new one and the reason they gave.
   - recall: if an important decision was made 1-3 short questions to ask days later (why, what follows from it). If you do not know
     the reason do not write any.
   - unsure: places you are not sure about, at most 3 short questions. Do not invent, ask. suggestions: your comments, at most 3.
   - order: at most 2, when steps or parts stand side by side, the order matters for the work and neither arrows, numbers nor words tell it: the
     card asks which comes first and the user presses the answer. Do not ask when the drawing tells it or it changes nothing. An answer
     ("a → b") goes into links ("a → comes first, then → b", in the user's language); "the order does not matter" goes into decisions.
   - open_questions: new open questions of the project; take out answered ones with remove. title: a short name if the board is still called "%s".
3. If the user stated a lasting way of working (kind: work) or the meaning of a mark (kind: mark, e.g. "★ means important")
   send it to the Rules card for approval with propose_rule. Put the user's words in why and this board in board.
   When you see POSSIBLE RULE judge whether it is a lasting wish. Do not treat a proposal as a rule until the user approves it.
   remember is only for information about the user. Do not store a rule that is waiting or was refused anywhere else.
Do not change the drawing on the board. What is in pencil are your own waiting suggestions: leave them out of your reading, links and decisions. The user sees the result on the card; one sentence is enough as a message.`, board, defaultBoardTitle)
}

// RequestMap records that the user pressed Map; it goes away by itself when map_board is called.
func (b *Brain) RequestMap(board string) error {
	v, err := b.store.Get(board)
	if err != nil {
		return err
	}
	if len(v.Elements) == 0 {
		return errors.New(tr("the board is empty: draw or write something first"))
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.data.Requests == nil {
		b.data.Requests = map[string]time.Time{}
	}
	b.data.Requests[board] = time.Now()
	b.changedLocked()
	return nil
}

func (b *Brain) CancelRequest(board string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.data.Requests, board)
	b.changedLocked()
}

// RequestedBoards are the boards waiting to be mapped, last request first.
func (b *Brain) RequestedBoards() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	ids := make([]string, 0, len(b.data.Requests))
	for id := range b.data.Requests {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(x, y string) int { return b.data.Requests[y].Compare(b.data.Requests[x]) })
	return ids
}

// AddReplies adds the user's answers on the card to the map (the same one is not added twice).
func (b *Brain) AddReplies(board string, replies []Reply) error {
	project := b.store.projectOf(board)
	b.mu.Lock()
	defer b.mu.Unlock()
	m := b.data.Boards[board]
	if m == nil {
		return errors.New(tr("this board has no map yet"))
	}
	for _, r := range replies {
		r.Question, r.Answer = strings.TrimSpace(r.Question), strings.TrimSpace(r.Answer)
		if r.Answer == "" || slices.ContainsFunc(m.Replies, func(o Reply) bool { return o.Question == r.Question && o.Answer == r.Answer }) {
			continue
		}
		r.Time = time.Now()
		m.Replies = append(m.Replies, r)
		m.Confirmed = false
		b.store.signals.replied(project, board, r)
	}
	b.changedLocked()
	return nil
}

// ConfirmMap: the user said "you got it right". It gives the time of the approval, which takes it back (UnconfirmMap).
func (b *Brain) ConfirmMap(board string, mapped time.Time) (time.Time, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	m := b.data.Boards[board]
	if m == nil {
		return time.Time{}, errors.New(tr("this board has no map yet"))
	}
	b.store.mu.Lock()
	defer b.store.mu.Unlock()
	current := b.store.boards[board]
	if current == nil || m.stale(current.versionLocked()) || !m.Mapped.Equal(mapped) {
		return time.Time{}, ErrStaleMap
	}
	if len(m.openConflicts()) > 0 {
		return time.Time{}, errors.New(tr("first pick which side of the contradiction holds"))
	}
	now := time.Now()
	if !m.Confirmed {
		b.store.signals.add(signal{Project: current.Project, Board: board, Kind: "confirm"})
	}
	m.Confirmed, m.Links = true, slices.Clone(m.Links)
	for i := range m.Links {
		if m.Links[i].Confirmed == nil {
			m.Links[i].Confirmed = &now
		}
	}
	b.changedLocked()
	return now, nil
}

// UnconfirmMap takes back the approval given at that time. Links confirmed before it stay confirmed.
func (b *Brain) UnconfirmMap(board string, mapped, confirmed time.Time) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	m := b.data.Boards[board]
	if m == nil {
		return errors.New(tr("this board has no map yet"))
	}
	if !m.Mapped.Equal(mapped) {
		return ErrStaleMap
	}
	m.Confirmed, m.Links = false, slices.Clone(m.Links)
	for i, l := range m.Links {
		if l.Confirmed != nil && l.Confirmed.Equal(confirmed) {
			m.Links[i].Confirmed = nil
		}
	}
	b.store.signals.unconfirmed(board, confirmed)
	b.changedLocked()
	return nil
}
