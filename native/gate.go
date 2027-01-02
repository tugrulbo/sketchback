package main

// gate.go: Claude drew a plan and waits for the user's yes, or drew designs to choose from (gate.go of the
// server).

import (
	"image"
	"slices"
	"strings"

	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/layout"
)

type gate struct {
	ID       string   `json:"id"`
	Question string   `json:"question"`
	Elements []string `json:"elements"`
	Options  []struct {
		ID    string `json:"id"`
		Label string `json:"label"`
	} `json:"options"`
}

func (u *ui) setGate(g *gate) {
	if g != nil && u.gate != nil && g.ID == u.gate.ID || g != nil && g.ID == u.gateDone {
		return
	}
	u.gate, u.gateError, u.gateFit = g, "", g != nil && len(g.Options) > 0
	u.again = true
}

func (u *ui) answerGate(answer string) {
	g, board := u.gate, u.doc.id
	note := strings.TrimSpace(u.editor("gate:" + g.ID).Text())
	u.gateDone = g.ID
	u.gate = nil
	go func() {
		// tell saves first: the user may have corrected the drawing itself
		err := u.tell(board, "/gate", map[string]any{"id": g.ID, "answer": answer, "note": note})
		u.mu.Lock()
		defer u.mu.Unlock()
		if err == nil {
			delete(u.editors, "gate:"+g.ID)
		} else if u.gateDone == g.ID {
			u.gateDone = ""
			if u.doc != nil && u.doc.id == board && u.gate == nil {
				u.gate, u.gateError = g, err.Error()
			}
		}
		u.refresh()
	}()
}

func (u *ui) gateCard(gtx layout.Context) {
	g := u.gate
	if g == nil {
		return
	}
	tag := &u.tags[6]
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: tag, Kinds: pointer.Enter | pointer.Leave | pointer.Cancel})
		if !ok {
			break
		}
		if e, yes := ev.(pointer.Event); yes {
			u.overGate = e.Kind == pointer.Enter
		}
	}
	answer := ""
	r := u.island(gtx, tag, func(s image.Point) image.Point {
		y := u.bars + gtx.Dp(22)
		if !u.strip.Empty() {
			y = u.strip.Max.Y + gtx.Dp(10)
		}
		if len(g.Options) > 0 {
			if y = u.size.Y - u.rise - s.Y - gtx.Dp(64); len(u.doc.pencil) > 0 {
				y -= gtx.Dp(56) // above the bar of the suggestions
			}
		}
		x := min(u.middle()-s.X/2, u.cardsLeft-s.X-gtx.Dp(8))
		return image.Pt(max(x, int(u.side())+gtx.Dp(8)), y)
	}, func(gtx layout.Context) layout.Dimensions {
		w := gtx.Dp(420)
		if len(g.Options) > 0 {
			w = gtx.Dp(600)
		}
		w = min(w, u.size.X-int(u.side()+u.right())-gtx.Dp(24))
		gtx.Constraints = layout.Constraints{Min: image.Pt(w, 0), Max: image.Pt(w, max(gtx.Dp(120), u.size.Y-u.rise-u.bars-gtx.Dp(126)))}
		return u.scrolled(gtx, "gate", func(c *column) {
			title := tr("Claude is waiting for your approval")
			if len(g.Options) > 0 {
				title = tr("Claude is waiting for you to pick")
			}
			if c.head(title, "#1971c2", "gate:close") {
				u.gate = nil // the question stays open; it comes back when the board is opened again
			}
			if u.gateError != "" {
				c.text(u.gateError, 13, font.Normal, "#c92a2a")
			}
			c.text(g.Question, 17, font.Normal, "#1e1e1e")
			if len(g.Options) > 0 {
				var ps []pill
				for _, o := range g.Options {
					ps = append(ps, pill{id: "gate:pick:" + o.ID, text: o.Label, back: blue})
					if u.clickable("gate:pick:" + o.ID).Hovered() {
						u.light(o.ID)
					}
				}
				if hit := c.pills(ps...); hit >= 0 {
					answer = "pick:" + g.Options[hit].ID
				}
				c.field("gate:"+g.ID, tr(`Note (optional): e.g. "A but with the right panel of B"`), 1)
				if c.pills(pill{id: "gate:none", text: tr("✎ None of them, correct")}) == 0 {
					answer = "revise"
				}
				return
			}
			c.text(tr("The plan is on the board. If you approve, Claude starts on the code and marks the boxes as they get done."), 12, font.Normal, muted)
			if c.field("gate:"+g.ID, tr("Correction (optional): what should change? You can draw it on the board too."), 2) {
				answer = "revise"
			}
			switch c.pills(pill{id: "gate:yes", text: tr("✓ Approve"), back: green}, pill{id: "gate:revise", text: tr("✎ Correct")}) {
			case 0:
				answer = "approve"
			case 1:
				answer = "revise"
			}
			if u.overGate || u.clickable("gate:yes").Hovered() || u.clickable("gate:revise").Hovered() {
				u.light(g.Elements...)
			}
		})
	})
	if u.gateFit { // every design in view, above the card
		u.gateFit = false
		var els []*element
		for _, o := range g.Options {
			if e := u.doc.find(o.ID); e != nil {
				els = append(els, e)
			}
		}
		if len(els) > 0 {
			b := els[0].bounds(u.measure)
			for _, e := range els[1:] {
				o := e.bounds(u.measure)
				b = rect4{min(b[0], o[0]), min(b[1], o[1]), max(b[2], o[2]), max(b[3], o[3])}
			}
			u.fitArea(b[0]-40, b[1]-60, b[2]+40, b[3]+20, 110*u.scale, float64(u.size.Y-r.Min.Y)+20*u.scale)
		}
	}
	if answer != "" {
		u.answerGate(answer)
	}
}

// gateBadges puts "✓ Pick this" above every design on the board.
func (u *ui) gateBadges(gtx layout.Context) {
	g := u.gate
	if g == nil {
		return
	}
	for _, o := range g.Options {
		i := slices.IndexFunc(u.doc.els, func(e *element) bool { return e.ID == o.ID })
		if i < 0 {
			continue
		}
		r := u.onScreen(u.doc.els[i].bounds(u.measure))
		size := image.Pt(gtx.Dp(104), gtx.Dp(28))
		if u.clickable("gate:badge:" + o.ID).Hovered() {
			u.light(o.ID)
		}
		hit := false
		at(gtx, r.Max.X-size.X, r.Min.Y-size.Y-gtx.Dp(6), func() {
			hit, _ = u.button(gtx, "gate:badge:"+o.ID, o.Label, size, blue, blue, func(gtx layout.Context) layout.Dimensions {
				return centered(gtx, func(gtx layout.Context) layout.Dimensions {
					return u.label(gtx, tr("✓ Pick this"), 12.5, font.SemiBold, "#ffffff")
				})
			})
		})
		if hit {
			u.answerGate("pick:" + o.ID)
			return
		}
	}
}
