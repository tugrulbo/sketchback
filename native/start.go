package main

// start.go: "Start here", the card on the example board a new user finds at the first start (example.go of the server): whether
// Claude can be reached and how to get it, three small steps that are ticked when done, and the way to a board of one's own.

import (
	"image"

	"gioui.org/font"
	"gioui.org/layout"
)

var exampleBoard = "sketchback-first-steps" // the same id in example.go of the server

const getClaude = "irm https://claude.ai/install.ps1 | iex"

func (u *ui) startShown() bool {
	return u.doc != nil && u.doc.id == exampleBoard && !u.startClosed && !u.brainOn && u.play == nil && !u.panelShown()
}

// startWidth is the place the card takes at the left of the drawing; in a narrow window it lies above it instead.
func (u *ui) startWidth() float64 {
	if w := 300 * u.scale; u.startShown() && float64(u.size.X)-u.side()-u.right() > 2.2*w {
		return w + 12*u.scale
	}
	return 0
}

// startEnd is the right end of the card, 0 without one.
func (u *ui) startEnd() int {
	if w := u.startWidth(); w > 0 {
		return int(u.side() + w)
	}
	return 0
}

// startSteps tells what the user has done on the example.
func (u *ui) startSteps() (decided, mapped bool) {
	b := u.info()
	return len(u.doc.pencil) == 0, b != nil && b.Map != nil
}

// leftCard is where the cards on the left begin: under the strip that says what Claude does.
func (u *ui) leftCard(gtx layout.Context) image.Point {
	return image.Pt(int(u.side())+gtx.Dp(12), max(u.bars, u.strip.Max.Y)+gtx.Dp(8))
}

// besideStart: something this wide at the bottom fits to the right of the card.
func (u *ui) besideStart(gtx layout.Context, width int) bool {
	return u.startAt.Max.X+gtx.Dp(8)+width <= u.size.X-int(u.right())-gtx.Dp(12)
}

func (u *ui) startCard(gtx layout.Context) {
	if u.startAt = (image.Rectangle{}); !u.startShown() {
		return
	}
	u.startAt = u.island(gtx, &u.tags[27], func(image.Point) image.Point { return u.leftCard(gtx) }, func(gtx layout.Context) layout.Dimensions {
		w := max(gtx.Dp(160), min(gtx.Dp(276), u.room()))
		end := u.size.Y - u.rise - gtx.Dp(70)
		u.startAt.Max.X = u.leftCard(gtx).X + w + gtx.Dp(8)
		if !u.pencilAt.Empty() && !u.besideStart(gtx, u.pencilAt.Dx()) {
			end = u.pencilAt.Min.Y - gtx.Dp(16)
		}
		gtx.Constraints = layout.Constraints{Min: image.Pt(w, 0), Max: image.Pt(w, max(gtx.Dp(120), end-u.leftCard(gtx).Y))}
		return u.scrolled(gtx, "start", func(c *column) {
			if c.head(tr("Start here"), workspaceAccent, "start:close") {
				u.startClosed, u.again = true, true
			}
			c.text(tr("Let's draw together."), 20, font.Bold, workspaceInk)
			decided, mapped := u.startSteps()
			connected := u.aiConnected()
			c.item(func(gtx layout.Context) layout.Dimensions {
				gap, h := gtx.Dp(5), gtx.Dp(5)
				w := (c.w - 2*gap) / 3
				for i, done := range []bool{connected, decided && mapped, false} {
					back := hex(workspaceBorder)
					if done {
						back = green
					}
					x := i * (w + gap)
					fill(gtx, image.Rect(x, 0, x+w, h), 2, back)
				}
				return layout.Dimensions{Size: image.Pt(c.w, h)}
			})
			c.gap(6)
			c.text(tr("1 · Connect AI"), 13.5, font.SemiBold, workspaceInk)
			u.startClaude(c)
			c.gap(10)
			c.text(tr("2 · Try your first drawing"), 13.5, font.SemiBold, workspaceInk)
			step := func(done bool, s string) {
				if done {
					c.text("✓ "+s, 13.5, font.Normal, workspaceConfirmed)
				} else {
					c.text("○ "+s, 13.5, font.Normal, "#1e1e1e")
				}
			}
			step(decided, tr("The pale drawing is Claude's suggestion: accept it or throw it away"))
			step(mapped, tr("Press Map: Claude writes what it understood"))
			c.gap(10)
			c.text(tr("3 · Create your workspace"), 13.5, font.SemiBold, workspaceInk)
			step(false, tr("Draw your own idea"))
			c.gap(4)
			switch c.pills(pill{id: "start:own", text: tr("Open my own board"), back: purple, hint: tr("The example goes into the archive")},
				pill{id: "start:show", text: tr("Show me"), ink: "#862e9c", hint: tr("Let Claude explain this board step by step"), off: u.doc.tour == nil}) {
			case 0:
				u.startOwn()
			case 1:
				u.playTour()
			}
		})
	})
}

// startClaude tells whether Claude can be reached and what is missing.
func (u *ui) startClaude(c *column) {
	s := u.settings
	switch {
	case s == nil:
		c.text(tr("Looking for Claude…"), 13, font.Normal, muted)
		return
	case s.Provider != "cli" && s.Ready:
		c.text(tr("✓ Claude is ready, with your API key"), 13, font.Normal, "#2b8a3e")
		return
	case s.Provider == "cli" && s.CLI.Found && s.CLI.LoggedIn:
		c.text(tr("✓ Claude is ready, with your Claude Code subscription"), 13, font.Normal, "#2b8a3e")
		return
	}
	c.box(hex("#fff4e6"), "", 8, func(c *column) {
		again := pill{id: "start:again", text: tr("Look again")}
		ps := []pill{again, {id: "start:key", text: tr("Use an API key"), plain: true}}
		if s.Provider == "cli" && s.CLI.Found {
			c.text(tr("Claude Code is installed but not signed in: type claude once in a terminal."), 13, font.Normal, "#1e1e1e")
		} else {
			c.text(tr("Claude Code is not on this computer. Run this in PowerShell, then type claude once and sign in:"), 13, font.Normal, "#1e1e1e")
			c.text(getClaude, 12, font.Medium, "#495057")
			ps = append([]pill{{id: "start:copy", text: tr("Copy"), back: purple}}, ps...)
		}
		c.text(tr("Drawing and deciding on the suggestion work without it."), 12, font.Normal, muted)
		hit := c.pills(ps...)
		if hit < 0 {
			return
		}
		switch ps[hit].id {
		case "start:copy":
			go u.out.text(getClaude) // waits for the thread of the window
			u.say(tr("Copied"))
		case "start:again":
			u.say(tr("Looking for Claude…"))
			go u.lookForClaude()
		case "start:key":
			u.openChat(true)
			u.chat.gear = true
		}
	})
}

// startOwn opens an empty board of the user; the example goes into the archive once that board is there.
func (u *ui) startOwn() {
	example := u.doc.id
	u.newBoard("", func() { u.archive(example, true) })
}
