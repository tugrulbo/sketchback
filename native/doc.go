package main

// doc.go: the open board as it is edited: undo, what has not been saved yet, and changes that come from elsewhere (Claude,
// another window).

import (
	"bytes"
	"encoding/json"
	"slices"
)

const undoSteps = 200

type doc struct {
	id, title, project string
	root               string // code folder: the board has the clean look
	rev                int
	els                []*element    // as on screen
	synced             []*element    // as the server has them
	pencil             []*suggestion // Claude's suggestions that wait for a decision
	syncedPencil       []*suggestion // as the server has them
	version            string        // of the drawing, as the server names it
	tour               *tour         // what Claude tells about the board
	undo, redo         []step
	m                  measure
}

// step is the board before an edit, and the suggestions that the edit took or dropped.
type step struct {
	els   []*element
	items []*suggestion
}

func newDoc(b *board, m measure) *doc {
	for _, e := range b.Elements {
		e.normalize(m)
	}
	b.normalizePencil(m)
	return &doc{id: b.ID, title: b.Title, project: b.Project, root: b.Root, rev: b.Rev, version: b.Version, els: b.Elements, synced: b.Elements, pencil: b.Pencil, syncedPencil: b.Pencil, tour: b.Tour, m: m}
}

func (d *doc) find(id string) *element {
	if i := indexOf(d.els, id); i >= 0 {
		return d.els[i]
	}
	return nil
}

func indexOf(els []*element, id string) int {
	return slices.IndexFunc(els, func(e *element) bool { return e.ID == id })
}

// replaced returns the list with changed versions of its elements.
func replaced(els []*element, now ...*element) []*element {
	out := slices.Clone(els)
	for _, e := range now {
		if i := indexOf(out, e.ID); i >= 0 {
			out[i] = e
		}
	}
	return out
}

func without(els []*element, gone map[string]bool) []*element {
	return slices.DeleteFunc(slices.Clone(els), func(e *element) bool { return gone[e.ID] })
}

// commit makes the change one undo step.
func (d *doc) commit(next []*element) { d.commitFrom(d.els, next) }

// commitFrom does it for a change that was already shown while the mouse was down.
func (d *doc) commitFrom(before, next []*element) {
	next = routeArrows(next)
	if slices.Equal(before, next) {
		d.els = next
		return
	}
	d.remember(before)
	d.els = next
}

func (d *doc) remember(els []*element) {
	d.undo = append(d.undo, step{els: els})
	if len(d.undo) > undoSteps {
		d.undo = slices.Delete(d.undo, 0, 1)
	}
	d.redo = nil
}

func (d *doc) travel(from, to *[]step, back bool) bool {
	n := len(*from)
	if n == 0 {
		return false
	}
	s := (*from)[n-1]
	*from = (*from)[:n-1]
	*to = append(*to, step{d.els, s.items})
	d.els = s.els
	if len(s.items) > 0 {
		if d.pencil = minus(d.pencil, s.items); back {
			d.pencil = append(d.pencil, s.items...)
		}
	}
	return true
}

func (d *doc) undoStep() bool { return d.travel(&d.undo, &d.redo, true) }
func (d *doc) redoStep() bool { return d.travel(&d.redo, &d.undo, false) }

// change is what turns one list of elements into another.
type change struct {
	put    []*element
	gone   map[string]bool
	order  []string // only when the order cannot be guessed
	remove []string

	decided  []*suggestion // taken or dropped
	restored []*suggestion // brought back by undo
}

func (c change) empty() bool {
	return len(c.put)+len(c.remove)+len(c.order)+len(c.decided)+len(c.restored) == 0
}

func diff(prev, next []*element) change {
	c := change{gone: map[string]bool{}}
	was, is := make(map[string]*element, len(prev)), make(map[string]bool, len(next))
	for _, e := range prev {
		was[e.ID] = e
	}
	var actual, expected []string
	for _, e := range next {
		is[e.ID] = true
		actual = append(actual, e.ID)
		if was[e.ID] != e {
			c.put = append(c.put, e)
		}
	}
	for _, e := range prev {
		if is[e.ID] {
			expected = append(expected, e.ID)
		} else {
			c.gone[e.ID] = true
			c.remove = append(c.remove, e.ID)
		}
	}
	for _, e := range next {
		if was[e.ID] == nil {
			expected = append(expected, e.ID)
		}
	}
	if !slices.Equal(actual, expected) {
		c.order = actual
	}
	return c
}

func (c change) apply(els []*element) []*element {
	out := without(els, c.gone)
	for _, e := range c.put {
		if i := indexOf(out, e.ID); i >= 0 {
			out[i] = e
		} else {
			out = append(out, e)
		}
	}
	if c.order != nil {
		pos := make(map[string]int, len(c.order))
		for i, id := range c.order {
			pos[id] = i
		}
		at := func(e *element) int {
			if i, ok := pos[e.ID]; ok {
				return i
			}
			return 1 << 30
		}
		slices.SortStableFunc(out, func(a, b *element) int { return at(a) - at(b) })
	}
	return out
}

// ops is the change in the form POST /api/boards/{id}/ops takes.
func (c change) ops() []map[string]any {
	out := []map[string]any{}
	for _, e := range c.put {
		out = append(out, map[string]any{"op": "put", "element": e.data()})
	}
	if len(c.remove) > 0 {
		out = append(out, map[string]any{"op": "remove", "ids": c.remove})
	}
	if c.order != nil {
		out = append(out, map[string]any{"op": "order", "ids": c.order})
	}
	return out
}

func (d *doc) unsent() (c change) {
	if !sameList(d.synced, d.els) {
		c = diff(d.synced, d.els)
	}
	c.decided, c.restored = minus(d.syncedPencil, d.pencil), minus(d.pencil, d.syncedPencil)
	return c
}

// saved notes what the server has now.
func (d *doc) saved(els []*element, c change) {
	d.synced = els
	d.syncedPencil = append(minus(d.syncedPencil, c.decided), minus(c.restored, d.syncedPencil)...)
}

func sameData(a, b *element) bool {
	x, _ := json.Marshal(a.data())
	y, _ := json.Marshal(b.data())
	return bytes.Equal(x, y)
}

// merge takes over the board as the server has it now and puts what has not been saved yet on top. Elements that did not
// change keep their identity (and their finished drawing). It reports the elements that came or changed.
func (d *doc) merge(b *board) (came []*element) {
	local := d.unsent()
	was := make(map[string]*element, len(d.synced))
	for _, e := range d.synced {
		was[e.ID] = e
	}
	server := make([]*element, len(b.Elements))
	for i, e := range b.Elements {
		e.normalize(d.m)
		if old := was[e.ID]; old != nil && sameData(old, e) {
			e = old
		} else {
			came = append(came, e)
		}
		server[i] = e
	}
	if !slices.Equal(server, d.synced) {
		d.remember(d.els)
		d.synced, d.els = server, server
		if !local.empty() {
			d.els = local.apply(server)
		}
	}
	b.normalizePencil(d.m)
	if !samePencil(d.syncedPencil, b.Pencil) {
		d.syncedPencil = b.Pencil
		d.pencil = append(minus(b.Pencil, slices.Concat(local.decided, local.restored)), local.restored...)
	}
	d.rev, d.title, d.project, d.root, d.version, d.tour = b.Rev, b.Title, b.Project, b.Root, b.Version, b.Tour
	return came
}

func (b *board) normalizePencil(m measure) {
	for _, s := range b.Pencil {
		if s.Element != nil {
			s.Element.normalize(m)
		}
	}
}

func samePencil(a, b []*suggestion) bool {
	x, _ := json.Marshal(rawOf(a))
	y, _ := json.Marshal(rawOf(b))
	return bytes.Equal(x, y)
}
