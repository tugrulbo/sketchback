package main

// arrive.go: what comes to the board by itself: Claude's drawing appears one element after another, and what was connected
// to a word before is offered in grey (suggest.go of the server; Tab takes it).

import (
	"net/url"
	"slices"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
)

// arrive lets new elements appear in turn: shapes first, then arrows, notes last.
func (u *ui) arrive(els []*element) {
	if u.know.Tuning.NoFlow || len(els) < 2 || len(els) > 300 {
		return
	}
	rank := func(e *element) int {
		switch e.Type {
		case "arrow", "line":
			return 1
		case "comment":
			return 2
		}
		return 0
	}
	els = slices.Clone(els)
	slices.SortStableFunc(els, func(a, b *element) int { return rank(a) - rank(b) })
	gap := min(120*time.Millisecond, 2400*time.Millisecond/time.Duration(len(els)))
	u.arriving = map[string]int{}
	for i, e := range els {
		u.arriving[e.ID] = i
	}
	u.arriveGap, u.arriveAt = gap, time.Time{} // the clock starts with the next frame
	u.touch()
}

// tendArrivals shows what is due.
func (u *ui) tendArrivals(gtx layout.Context) {
	if len(u.arriving) == 0 {
		return
	}
	if u.arriveAt.IsZero() {
		u.arriveAt = gtx.Now
	}
	due := int(gtx.Now.Sub(u.arriveAt) / u.arriveGap)
	for id, i := range u.arriving {
		if i <= due {
			delete(u.arriving, id)
			u.stale = true
		}
	}
	if len(u.arriving) > 0 {
		gtx.Execute(op.InvalidateCmd{At: u.arriveAt.Add(time.Duration(due+1) * u.arriveGap)})
	}
}

func (u *ui) coming(id string) bool {
	_, yes := u.arriving[id]
	return yes
}

// ---------- what was connected to it before ----------

// remind asks what earlier boards connected to this element.
func (u *ui) remind(id string) {
	board := u.doc.id
	go func() {
		if u.waitSaved(board) != nil {
			return
		}
		var list []struct{ Elements []*element }
		if u.c.get(boardPath(board, "/suggest?element="+url.QueryEscape(id)), &list) != nil || len(list) == 0 {
			return
		}
		u.mu.Lock()
		defer u.mu.Unlock()
		if u.doc == nil || u.doc.id != board || u.busy() || u.doc.find(id) == nil {
			return
		}
		u.ghosts = nil
		for _, l := range list {
			if len(l.Elements) == 0 {
				continue
			}
			g := ghost{els: l.Elements}
			for _, e := range l.Elements {
				e.normalize(u.measure)
				g.drawn = append(g.drawn, e.with(map[string]any{"stroke": "#bbbbbb", "fill": "#ffffff"}, u.measure))
			}
			u.ghosts = append(u.ghosts, g)
		}
		u.say(tr("From your earlier boards: Tab adds, Esc closes"))
		u.touch()
	}()
}

type ghost struct{ els, drawn []*element }

func (u *ui) ghostAt(p pt) int {
	return slices.IndexFunc(u.ghosts, func(g ghost) bool { return g.els[0].hit(p[0], p[1], 0, true, u.measure) })
}

func (u *ui) takeGhost(i int) {
	g := u.ghosts[i]
	u.commit(append(slices.Clone(u.doc.els), g.els...)) // drops the other offers
	u.choose(g.els[0].ID)
	u.remind(g.els[0].ID)
}

func (u *ui) dropGhosts() bool {
	had := len(u.ghosts) > 0
	if u.ghosts = nil; had {
		u.touch()
	}
	return had
}

// ghostKey: Tab takes the first offer, Esc drops them.
func (u *ui) ghostKey(ev key.Event) bool {
	if len(u.ghosts) == 0 {
		return false
	}
	switch ev.Name {
	case key.NameTab:
		u.takeGhost(0)
	case key.NameEscape:
		u.dropGhosts()
	default:
		return false
	}
	return true
}
