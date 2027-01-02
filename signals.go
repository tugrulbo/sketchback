package main

// Signals: the user's reactions to Claude's work (data/signals.json). The brain makes skills from them;
// evidence comes from the user only, Claude's own drawing is not a signal. No AI is called.
//
// 	accept / reject   a pencil suggestion was accepted / thrown away
// 	edit / remove     the user changed / deleted an element Claude drew (notes do not count)
// 	confirm / reply   map card: "correct" / a written correction
// 	fact_accept / fact_fix / fact_dismiss   Review card
//
// A decision taken back (Ctrl+Z) leaves the record too; corrections in a row are joined into one.

import (
	"bytes"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	maxSignals     = 500
	maxSignalItems = 30
	editSession    = 10 * time.Minute // corrections with a shorter break than this are one record
)

type signalItem struct {
	ID    string         `json:"id"`
	What  string         `json:"what"`            // rect "Stok"
	Op    string         `json:"op,omitempty"`    // accept / reject: put | update | remove
	Yours bool           `json:"yours,omitempty"` // the user had drawn the element the suggestion touched
	From  map[string]any `json:"from,omitempty"`  // earlier and later value of the changed fields
	To    map[string]any `json:"to,omitempty"`
}

type signal struct {
	ID      string       `json:"id"`
	Time    time.Time    `json:"time"`
	Project string       `json:"project"`
	Board   string       `json:"board,omitempty"`
	Kind    string       `json:"kind"`
	Items   []signalItem `json:"items,omitempty"`
	More    int          `json:"more,omitempty"` // number of elements that did not fit
	Before  string       `json:"before,omitempty"`
	After   string       `json:"after,omitempty"` // reply: question → answer; fact_*: old → new form of the fact
}

type signalBook struct {
	mu        sync.Mutex
	path      string
	list      []signal // from old to new
	saveTimer *time.Timer
}

func openSignals(dir string) *signalBook {
	s := &signalBook{path: filepath.Join(dir, "signals.json")}
	if data, err := os.ReadFile(s.path); err == nil {
		if err := json.Unmarshal(data, &s.list); err != nil {
			log.Printf("signals.json could not be read: %v", err)
			_ = os.Rename(s.path, s.path+".bad") // so that it is not overwritten and lost
		}
	}
	return s
}

func (s *signalBook) changedLocked() {
	if s.saveTimer != nil {
		s.saveTimer.Stop()
	}
	s.saveTimer = time.AfterFunc(300*time.Millisecond, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.saveTimer = nil
		s.writeLocked()
	})
}

// flush writes a waiting write to disk at once (when closing).
func (s *signalBook) flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.saveTimer != nil && s.saveTimer.Stop() {
		s.saveTimer = nil
		s.writeLocked()
	}
}

func (s *signalBook) writeLocked() {
	var out bytes.Buffer // easy to read: one line = one signal
	for i, x := range s.list {
		out.WriteString(map[bool]string{true: "[\n", false: ",\n"}[i == 0])
		out.Write(jsonBytes(x))
	}
	if len(s.list) == 0 {
		out.WriteString("[")
	}
	out.WriteString("\n]\n")
	err := os.WriteFile(s.path+".tmp", out.Bytes(), 0o644)
	if err == nil {
		err = os.Rename(s.path+".tmp", s.path)
	}
	if err != nil {
		log.Printf("signals.json could not be written: %v", err)
	}
}

func (s *signalBook) add(x signal) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.addLocked(x)
}

func (s *signalBook) addLocked(x signal) {
	if x.Board == exampleBoard { // example.go
		return
	}
	x.ID, x.Time = newID(), time.Now()
	x.trim()
	s.list = append(s.list, x)
	s.list = slices.Clone(s.list[max(0, len(s.list)-maxSignals):])
	s.changedLocked()
}

func (x *signal) trim() {
	if over := len(x.Items) - maxSignalItems; over > 0 {
		x.Items, x.More = x.Items[:maxSignalItems:maxSignalItems], x.More+over
	}
}

// dropLocked takes the element out of the newest record of this kind; an empty record is deleted.
func (s *signalBook) dropLocked(board, id string, kinds ...string) {
	for i := len(s.list) - 1; i >= 0; i-- {
		x := &s.list[i]
		if x.Board != board || !slices.Contains(kinds, x.Kind) {
			continue
		}
		at := slices.IndexFunc(x.Items, func(it signalItem) bool { return it.ID == id })
		if at < 0 {
			continue
		}
		x.Items = slices.Delete(slices.Clone(x.Items), at, at+1)
		if len(x.Items)+x.More == 0 {
			s.list = slices.Delete(s.list, i, i+1)
		}
		s.changedLocked()
		return
	}
}

// decided are the pencil decisions; old is the board before the decision.
func (s *signalBook) decided(b *Board, old []Element, yes, no, restored []Op) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, it := range restored {
		s.dropLocked(b.ID, pencilID(it), "accept", "reject")
	}
	for kind, items := range map[string][]Op{"accept": yes, "reject": no} {
		x := signal{Project: b.Project, Board: b.ID, Kind: kind}
		for _, it := range items {
			x.Items = append(x.Items, proposalItem(old, it))
		}
		if len(x.Items) > 0 {
			s.addLocked(x)
		}
	}
}

func proposalItem(old []Element, it Op) signalItem {
	out := signalItem{ID: pencilID(it), Op: str(it, "op")}
	var e Element
	if at := indexOf(old, out.ID); at >= 0 {
		e = old[at]
		out.Yours = str(e, "author") != "claude"
	}
	switch props, _ := it["props"].(map[string]any); {
	case out.Op == "put":
		e = it["element"].(Element)
	case props != nil && e != nil:
		out.From, out.To = fieldChanges(e, setProps(e, props))
	}
	out.What = describe(e)
	return out
}

// describe is the short name of an element: rect "Stock".
func describe(e Element) string {
	kind := str(e, "type")
	if shape := str(e, "shape"); shape != "" {
		kind = shape
	}
	if l := labelOf(e); l != "" {
		kind += ` "` + shorten(l, 60) + `"`
	}
	return kind
}

// fieldChanges are the fields the user may have changed between two states. The path of an arrow does not count: it moves with the shape.
func fieldChanges(old, next Element) (from, to map[string]any) {
	from, to = map[string]any{}, map[string]any{}
	for k, v := range changedProps(old, next) {
		switch k {
		case "points", "group", "bars", "via", "bend":
			continue
		case "x", "y", "w", "h":
			if t := str(next, "type"); t == "arrow" || t == "line" || t == "pen" || isNote(t) && (k == "w" || k == "h") {
				continue
			}
		}
		if k == "svg" { // not the text of the drawing, only that it changed
			from[k], to[k] = svgMark(str(old, k)), svgMark(str(next, k))
			continue
		}
		from[k], to[k] = old[k], v
	}
	return from, to
}

// edited is what the user did to Claude's elements. decided: suggestions decided in the same request, not corrections.
func (s *signalBook) edited(b *Board, old, next []Element, touched, decided map[string]bool) {
	ours := func(e Element) bool {
		id := str(e, "id")
		return touched[id] && !decided[id] && str(e, "author") == "claude" && str(e, "type") != "comment"
	}
	now := map[string]Element{}
	for _, e := range next {
		if touched[str(e, "id")] {
			now[str(e, "id")] = e
		}
	}
	var fixes, gone []signalItem
	for _, e := range old {
		if !ours(e) {
			continue
		}
		id := str(e, "id")
		if n := now[id]; n == nil {
			gone = append(gone, signalItem{ID: id, What: describe(e)})
		} else if from, to := fieldChanges(e, n); len(to) > 0 {
			fixes = append(fixes, signalItem{ID: id, What: describe(e), From: from, To: to})
		}
		delete(now, id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, e := range now { // a deleted one came back
		if ours(e) {
			s.dropLocked(b.ID, id, "remove")
		}
	}
	for _, it := range gone {
		s.dropLocked(b.ID, it.ID, "edit")
	}
	s.joinLocked(b, "remove", gone)
	s.joinLocked(b, "edit", fixes)
}

// joinLocked adds to the correction session that is going on, else opens a new record.
func (s *signalBook) joinLocked(b *Board, kind string, items []signalItem) {
	if len(items) == 0 {
		return
	}
	i := len(s.list) - 1
	for i >= 0 && (s.list[i].Board != b.ID || s.list[i].Kind != kind) {
		i--
	}
	if i < 0 || time.Since(s.list[i].Time) > editSession {
		s.addLocked(signal{Project: b.Project, Board: b.ID, Kind: kind, Items: items})
		return
	}
	x := &s.list[i]
	x.Time, x.Items = time.Now(), slices.Clone(x.Items)
	for _, it := range items {
		at := slices.IndexFunc(x.Items, func(o signalItem) bool { return o.ID == it.ID })
		if at < 0 {
			x.Items = append(x.Items, it)
			continue
		}
		was := x.Items[at]
		from, to := map[string]any{}, map[string]any{}
		for _, src := range []signalItem{it, was} { // the first state from the old record, the last one from the new
			for k := range src.To {
				first, seen := was.From[k]
				if !seen {
					first = it.From[k]
				}
				last, again := it.To[k]
				if !again {
					last = was.To[k]
				}
				if !near(first, last, 0.6) {
					from[k], to[k] = first, last
				}
			}
		}
		was.From, was.To = from, to
		x.Items[at] = was
	}
	x.Items = slices.DeleteFunc(x.Items, func(it signalItem) bool { return kind == "edit" && len(it.To) == 0 }) // it is back in its old state
	x.trim()
	if len(x.Items) == 0 {
		s.list = slices.Delete(s.list, i, i+1)
	}
	s.changedLocked()
}

// replied are the written corrections on the map card. Picking a side and recall answers are information, not behaviour: not counted.
func (s *signalBook) replied(project, board string, r Reply) {
	if strings.HasPrefix(r.Question, recallAsk) || strings.HasPrefix(r.Question, contradiction) {
		return
	}
	s.add(signal{Project: project, Board: board, Kind: "reply", Before: shorten(r.Question, 300), After: shorten(r.Answer, 600)})
}

func (s *signalBook) newest() []signal {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := append([]signal{}, s.list...)
	slices.Reverse(out)
	return out
}

// unconfirmed: the user took back an approval; a slip is not a reaction.
func (s *signalBook) unconfirmed(board string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(s.list)
	s.list = slices.DeleteFunc(s.list, func(x signal) bool { return x.Kind == "confirm" && x.Board == board && !x.Time.Before(at) })
	if len(s.list) != n {
		s.changedLocked()
	}
}

func (s *signalBook) remove(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(s.list)
	s.list = slices.DeleteFunc(s.list, func(x signal) bool { return x.ID == id })
	if len(s.list) == n {
		return false
	}
	s.changedLocked()
	return true
}
