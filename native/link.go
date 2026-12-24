package main

// link.go: keeps the open board and the server alike, in the background: saves edits, takes over what others changed and
// opens the board that is wanted. The event stream (events.go) wakes it; without the stream it asks again and again.

import (
	"errors"
	"fmt"
	"log"
	"slices"
	"time"
)

const (
	pollEvery = 1500 * time.Millisecond
	pollLive  = 30 * time.Second // on the event stream: only to be sure
	saveAfter = 120 * time.Millisecond
)

// poke wakes the link; more pokes than one are the same.
func (u *ui) poke() {
	select {
	case u.wake <- struct{}{}:
	default:
	}
}

// link runs until the window closes.
func (u *ui) link() {
	for {
		u.round()
		wait := pollEvery
		u.mu.Lock()
		if u.live && u.trouble == "" && (u.doc == nil || !u.busy()) {
			wait = pollLive
		}
		u.mu.Unlock()
		select {
		case <-u.wake:
			time.Sleep(saveAfter) // the next edit of the same gesture may follow at once
		case <-time.After(wait):
		}
	}
}

func (u *ui) problem(err error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	s := ""
	if err != nil {
		s = tr("no connection: is Sketchback open?")
		var refused *refusal
		if errors.As(err, &refused) {
			s = refused.Error()
		}
		if u.doc != nil && !u.doc.unsent().empty() {
			s += tr(" · waiting to be saved")
		}
	}
	if s != u.trouble {
		u.trouble = s
		u.refresh()
	}
}

// round saves, looks for changes and switches the board, one after another, so that nothing overtakes.
func (u *ui) round() {
	ok := u.save()
	ps, err := u.c.projects()
	if err != nil {
		u.problem(err)
		return
	}
	if ok {
		u.problem(nil)
	}
	u.mu.Lock()
	if !slices.EqualFunc(ps, u.projects, func(a, b projectInfo) bool {
		return a.ID == b.ID && a.Title == b.Title && slices.EqualFunc(a.Boards, b.Boards, func(a, b boardInfo) bool { return a.ID == b.ID && a.Title == b.Title })
	}) {
		u.refresh()
	}
	u.projects = ps
	revs, first := map[string]int{}, ""
	for _, p := range ps {
		for _, b := range p.Boards {
			revs[b.ID] = b.Rev
			if first == "" {
				first = b.ID
			}
		}
	}
	if _, there := revs[u.want]; !there {
		u.want = first
	}
	want, open, rev, waiting := u.want, "", -1, false
	if u.doc != nil {
		open, rev, waiting = u.doc.id, u.doc.rev, !u.doc.unsent().empty()
	}
	busy := u.busy()
	u.mu.Unlock()
	if want == "" || waiting && !ok || busy && open == want || open == want && revs[want] == rev {
		return
	}
	b, err := u.c.board(want)
	if err != nil {
		u.problem(err)
		return
	}
	files := u.missingFiles(b)
	u.mu.Lock()
	defer u.mu.Unlock()
	u.keep(files)
	defer func() {
		if u.doc != nil && u.doc.id == b.ID {
			u.setGate(b.Gate)
		}
	}()
	switch {
	case u.want != want:
	case u.doc != nil && u.doc.id == want:
		if !u.busy() { // otherwise the next round takes it over
			before := u.doc.els
			came := u.doc.merge(b)
			u.changed(came)
			if u.flow {
				u.flow = false
				u.arrive(slices.DeleteFunc(slices.Clone(came), func(e *element) bool { return indexOf(before, e.ID) >= 0 }))
			}
			if linked(came) {
				u.loadStates()
			}
		}
	case u.doc != nil && !u.doc.unsent().empty(): // edited meanwhile: save first
		u.poke()
	default:
		u.open(newDoc(b, u.p.text.measure))
	}
	u.refresh()
}

// save sends what has not been saved; false when it did not work.
func (u *ui) save() bool {
	u.mu.Lock()
	d := u.doc
	if d == nil || u.busy() {
		u.mu.Unlock()
		return true
	}
	c, els, ids := d.unsent(), d.els, u.selectedIDs()
	was := d.rev
	pick := !slices.Equal(ids, u.sentSel)
	u.mu.Unlock()
	if !c.empty() {
		rev, err := u.c.ops(d.id, u.id, c)
		if err != nil {
			u.problem(err)
			return false
		}
		u.mu.Lock()
		if d.saved(els, c); rev == was+1 && d.rev == was {
			d.rev = rev
		} else {
			d.rev = -1 // someone else drew in between: load the board
		}
		u.mu.Unlock()
	}
	if pick {
		if err := u.c.post(boardPath(d.id, "/selection"), map[string]any{"ids": ids}, nil); err == nil {
			u.mu.Lock()
			u.sentSel = ids
			u.mu.Unlock()
		}
	}
	return true
}

// flush saves the last edits before the window closes.
func (u *ui) flush() {
	u.mu.Lock()
	u.endAction()
	u.finishTyping()
	u.mu.Unlock()
	for range 3 {
		if u.save() {
			return
		}
		time.Sleep(300 * time.Millisecond)
	}
	log.Print("the last drawings could not be saved")
}

// sendNote passes a note on to Claude; the answer comes back as a note next to it.
func (u *ui) sendNote(id, text string) {
	board := u.doc.id
	if u.quiet {
		u.say(tr("The note is on the board (quiet mode: it did not go to Claude)"))
		return
	}
	go func() {
		err := u.tell(board, "/chat", map[string]any{"text": text, "note": id})
		u.mu.Lock()
		defer u.mu.Unlock()
		if err != nil {
			u.say(fmt.Sprintf(tr("The note is on the board but did not go to Claude: %v"), err))
		} else {
			u.say(tr("The note went to Claude: the answer will come beside it"))
		}
	}()
}
