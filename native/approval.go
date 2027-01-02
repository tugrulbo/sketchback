package main

// approval.go: on the Review card the maps that wait for the user's "correct" come one by one. Which maps those are is for the
// server to say (review.go approvable). Nothing is cut short and there is no key for it: an approval counts because it was read.

import (
	"fmt"
	"slices"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
)

// approvalRow is how far the user is; it ends with the card.
type approvalRow struct {
	later, done map[string]bool // boards
	last        *approval       // can be taken back
	top         int             // where the row starts on the card
}

type approval struct{ board, title, mapped, confirmed string }

// approvals are the maps of the project that wait, the one mapped last first.
func (p *projectBrain) approvals() (out []*boardBrain) {
	for _, b := range p.Boards {
		if b.Approvable && !b.Stale && b.Map != nil {
			out = append(out, b)
		}
	}
	when := func(b *boardBrain) time.Time {
		t, _ := time.Parse(time.RFC3339Nano, b.Map.Mapped)
		return t
	}
	slices.SortStableFunc(out, func(a, b *boardBrain) int { return when(b).Compare(when(a)) })
	return
}

func (u *ui) approvalPart(c *column, p *projectBrain) {
	r := &u.row
	list := p.approvals()
	r.top = c.y
	if n := len(list); n > 0 {
		next := slices.IndexFunc(list, func(b *boardBrain) bool { return !r.later[b.ID] })
		if next < 0 {
			c.title(tr("Maps that wait for your approval"), muted)
			c.text(fmt.Sprintf(tr("Put off for later: %d"), n), 13, font.Normal, "#1e1e1e")
			if c.pills(pill{id: "approve:again", text: tr("Look at them again")}) == 0 {
				r.later, u.again = nil, true
			}
		} else {
			done, later := 0, 0
			for _, b := range p.Boards {
				switch waits := slices.Contains(list, b); {
				case waits && r.later[b.ID]:
					later++
				case !waits && r.done[b.ID]:
					done++
				}
			}
			c.title(fmt.Sprintf("%s · %d / %d", tr("Maps that wait for your approval"), done+later+1, done+n), muted)
			u.approvalBox(c, list[next])
		}
	}
	if a := r.last; a != nil {
		c.text(fmt.Sprintf(tr("✓ Approved: %s"), a.title), 12.5, font.Normal, workspaceConfirmed)
		if c.pills(pill{id: "approve:undo", text: tr("Undo"), plain: true, ink: softInk}) == 0 {
			u.takeBack(*a)
		}
	}
}

// approvalBox shows all that "correct" confirms, the links too.
func (u *ui) approvalBox(c *column, b *boardBrain) {
	const ink = "#1e1e1e"
	c.box(hex("#ffffff"), "#dee2e6", 8, func(c *column) {
		c.text(b.Title, 14, font.SemiBold, ink)
		c.text(b.Map.Summary, 13.5, font.Normal, ink)
		list := func(title string, items []string) {
			if len(items) == 0 {
				return
			}
			c.title(title, muted)
			for _, s := range items {
				c.text("• "+s, 13, font.Normal, ink)
			}
		}
		list(tr("Decisions"), b.Map.Decisions)
		list(tr("Open questions"), b.Map.Open)
		var links, same []string
		for _, l := range b.Map.Links {
			links = append(links, l.From+" → "+l.Verb+" → "+l.To)
		}
		for _, a := range b.Map.Same {
			same = append(same, a.Also+" = "+a.Name)
		}
		list(tr("Links"), links)
		list(tr("Names I take for the same thing"), same)
		c.gap(4)
		switch c.pills(pill{id: "approve:yes:" + b.ID, text: tr("✓ Correct"), back: green}, pill{id: "approve:later:" + b.ID, text: tr("Later")},
			pill{id: "approve:fix:" + b.ID, text: tr("Correct it")}, pill{id: "approve:look:" + b.ID, text: tr("See the board"), plain: true, ink: softInk}) {
		case 0:
			u.approve(b)
		case 1:
			u.row.later = with(u.row.later, b.ID)
			u.nextApproval()
		case 2:
			u.correctMap(b.ID)
		case 3:
			u.goTo(b.ID)
		}
	})
}

func with(set map[string]bool, id string) map[string]bool {
	if set == nil {
		set = map[string]bool{}
	}
	set[id] = true
	return set
}

// nextApproval shows the next map from its beginning, also when the last one was long.
func (u *ui) nextApproval() {
	if l := u.listOf("card:review"); l.Position.Offset > u.row.top {
		l.Position = layout.Position{BeforeEnd: true, Offset: u.row.top}
	}
	u.again = true
}

func (u *ui) approve(b *boardBrain) {
	a := approval{board: b.ID, title: b.Title, mapped: b.Map.Mapped}
	u.cardSend(func() error {
		var v struct{ Confirmed string }
		err := u.waitSaved(a.board)
		if err == nil {
			err = u.c.post(boardPath(a.board, "/map/confirm"), map[string]any{"mapped": a.mapped}, &v)
		}
		if a.confirmed = v.Confirmed; err != nil {
			u.loadBrain() // the map may have changed: then it is no longer offered
		}
		return err
	}, func() {
		if u.card == "review" {
			u.row.last, u.row.done = &a, with(u.row.done, a.board)
			u.nextApproval()
		}
	})
}

func (u *ui) takeBack(a approval) {
	u.cardSend(func() error {
		err := u.c.post(boardPath(a.board, "/map/unconfirm"), map[string]any{"mapped": a.mapped, "confirmed": a.confirmed}, nil)
		if err != nil {
			u.loadBrain()
		}
		return err
	}, func() {
		u.row.last = nil
		delete(u.row.done, a.board)
		u.nextApproval()
	})
}

// correctMap leads to the map card of the board, where a correction is written.
func (u *ui) correctMap(id string) {
	u.closeCard()
	u.goTo(id)
	if u.doc.idOrNone() == id {
		u.mapOpen = true
		return
	}
	u.mapWanted = id
}
