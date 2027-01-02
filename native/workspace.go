package main

// The shared desktop shell. Modes change what is visible, not the stored board.
import (
	"fmt"
	"image"
	"strings"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
)

const (
	workspaceHeaderHeight = 48
	workspaceInk          = "#202333"
	workspaceAccent       = "#7255d9"
	workspaceConfirmed    = "#138c78"
	workspaceBorder       = "#e2e3e9"
)

func (u *ui) workspaceMode() string {
	if u.brainOn {
		return "brain"
	}
	if u.doc != nil && u.doc.root != "" && !u.canvasOnly {
		return "develop"
	}
	return "canvas"
}

func (u *ui) switchWorkspace(mode string) {
	if mode == "develop" && (u.doc == nil || u.doc.root == "") {
		u.say(tr("Link a code folder to this project first."))
		return
	}
	u.closeDeveloper()
	u.closeCard()
	if mode == u.workspaceMode() {
		return
	}
	if mode == "brain" {
		u.showBrain()
		return
	}
	u.endAction()
	u.finishTyping()
	u.stopTour()
	u.leaveBrain()
	u.tendArea() // the panels that the view belongs to, which the brain had hidden
	u.keepMiddle(func() {
		u.canvasOnly = mode == "canvas"
		u.tendArea()
	})
	u.again = true
}

// modeHint says what the name of the mode does not.
func (u *ui) modeHint(mode string) string {
	if n := u.pendingMaps(); mode == "brain" && n > 0 && !u.brainOn {
		return fmt.Sprintf(tr("Boards that Claude has not mapped yet: %d"), n)
	}
	if mode == "develop" && (u.doc == nil || u.doc.root == "") {
		return tr("Link a code folder to this project first.")
	}
	return ""
}

func (u *ui) pendingMaps() (n int) {
	for _, b := range u.brain {
		if b.needsMap() {
			n++
		}
	}
	return
}

// keepMiddle changes the panels around the board: what was in the middle stays there, at the same zoom.
func (u *ui) keepMiddle(change func()) {
	x, y := u.middle(), u.ceiling()
	change()
	u.view.x += float64(u.middle() - x)
	u.view.y += float64(u.ceiling()-y) / 2
}

func (u *ui) workspaceHeader(gtx layout.Context) {
	h, width := gtx.Dp(workspaceHeaderHeight), u.size.X
	defer clip.Rect{Max: image.Pt(width, h)}.Push(gtx.Ops).Pop()
	paint.Fill(gtx.Ops, hex("#ffffff"))
	event.Op(gtx.Ops, &u.headerTag)
	pointer.CursorDefault.Add(gtx.Ops)
	bar(gtx, 0, h-1, width, h, hex(workspaceBorder))

	// The compact controls remain within the header at high DPI.
	n := gtx.Dp(32)
	at(gtx, gtx.Dp(8), (h-n)/2, func() {
		if u.symbol(gtx, "workspace:sidebar", "☰", tr("List of boards (Ctrl+B)"), n) {
			u.toggleSide()
		}
	})
	mode := u.workspaceMode()
	tabWidth := gtx.Dp(86)
	if width < gtx.Dp(640) {
		tabWidth = gtx.Dp(66)
	}
	tabsX := max(gtx.Dp(45), (width-3*tabWidth)/2)
	if width > gtx.Dp(1050) {
		tabsX = (width - 3*tabWidth) / 2
	}
	if tabsX > gtx.Dp(155) {
		in := gtx
		in.Constraints = layout.Constraints{Max: image.Pt(tabsX-gtx.Dp(54), h)}
		at(gtx, gtx.Dp(46), gtx.Dp(13), func() {
			u.label(in, "Sketchback", 16, font.Bold, workspaceInk)
		})
		if u.doc != nil && tabsX > gtx.Dp(350) {
			in.Constraints.Max.X = tabsX - gtx.Dp(180)
			at(gtx, gtx.Dp(166), gtx.Dp(15), func() {
				u.label(in, u.doc.title, 12, font.Normal, muted)
			})
		}
	}
	fill(gtx, image.Rect(tabsX-gtx.Dp(3), gtx.Dp(5), tabsX+3*tabWidth+gtx.Dp(3), h-gtx.Dp(5)), 8, hex("#f6f6f9"))
	for i, tab := range []struct{ id, title string }{{"canvas", tr("Canvas")}, {"brain", tr("Brain")}, {"develop", tr("Develop")}} {
		x := tabsX + i*tabWidth
		ink, back := workspaceInk, color0
		if mode == tab.id && u.dev == nil {
			ink, back = "#ffffff", purple
		} else if tab.id == "develop" && (u.doc == nil || u.doc.root == "") {
			ink = muted
		}
		at(gtx, x, gtx.Dp(8), func() {
			hit, _ := u.button(gtx, "workspace:"+tab.id, u.modeHint(tab.id), image.Pt(tabWidth, h-gtx.Dp(16)), back, hover, func(in layout.Context) layout.Dimensions {
				if n := u.pendingMaps(); tab.id == "brain" && n > 0 {
					u.badge(in, n, tabWidth-in.Dp(3), in.Dp(2))
				}
				return centered(in, func(in layout.Context) layout.Dimensions {
					return u.label(in, tab.title, 13, font.SemiBold, ink)
				})
			})
			if hit {
				u.switchWorkspace(tab.id)
			}
		})
	}
	end := width - gtx.Dp(8)
	if end-tabsX-3*tabWidth >= n {
		at(gtx, end-n, (h-n)/2, func() {
			hint := tr("Settings")
			if u.dev != nil {
				fill(gtx, image.Rect(0, 0, n, n), 6, chosen)
				hint = "" // it would cover the button that closes the page
			}
			if u.symbol(gtx, "workspace:settings", "⚙", hint, n) {
				if u.dev == nil {
					u.openDeveloper()
				} else {
					u.closeDeveloper()
				}
			}
		})
		end -= n + gtx.Dp(8)
	}
	if end-tabsX-3*tabWidth >= gtx.Dp(114) {
		status, ink := tr("AI disconnected"), muted
		if u.settings == nil {
			status = tr("Checking AI")
		} else if u.aiConnected() {
			status, ink = tr("AI ready"), workspaceConfirmed
		}
		in := gtx
		in.Constraints = layout.Constraints{Max: image.Pt(gtx.Dp(122), h)}
		at(gtx, end-gtx.Dp(122), gtx.Dp(15), func() { u.label(in, "● "+status, 12, font.SemiBold, ink) })
		end -= gtx.Dp(130)
	}
	if end-tabsX-3*tabWidth >= gtx.Dp(150) && u.dev == nil {
		w := min(gtx.Dp(200), end-tabsX-3*tabWidth-gtx.Dp(12))
		in := gtx
		in.Constraints = layout.Constraints{Max: image.Pt(w, h)}
		e := u.editor("workspace:search")
		e.SingleLine = true
		before := e.Text()
		at(gtx, end-w, gtx.Dp(8), func() {
			u.field(in, "workspace:search", tr("Search boards"), 1)
		})
		if e.Text() != before {
			u.list.Position.First, u.list.Position.Offset = 0, 0
			if e.Text() != "" && u.look.SideClosed {
				u.toggleSide()
			}
			u.again = true
		}
	}
}

func (u *ui) boardQuery() string {
	if e := u.editors["workspace:search"]; e != nil {
		return foldText(e.Text())
	}
	return ""
}

// foldText is a key for comparing, as in knowledge.go of the server: case, the Turkish i/ı and differences in spaces do not count.
var foldLetters = strings.NewReplacer("İ", "i", "I", "i", "ı", "i")

func foldText(s string) string {
	return strings.ToLower(foldLetters.Replace(strings.Join(strings.Fields(s), " ")))
}

func (u *ui) matchesBoard(b boardInfo, query string) bool {
	contains := func(s string) bool { return strings.Contains(foldText(s), query) }
	if contains(b.Title) {
		return true
	}
	if u.brainOn {
		if known := u.brain[b.ID]; known != nil && known.Map != nil {
			if contains(known.Map.Summary) {
				return true
			}
			for _, value := range known.Map.Decisions {
				if contains(value) {
					return true
				}
			}
		}
	}
	return false
}

// Only an untouched, empty board shows these quick actions. The prompt is
// dismissed as soon as the user chooses a drawing tool or starts a chat.
func (u *ui) emptyBoard(gtx layout.Context) {
	if u.doc == nil || len(u.doc.els) != 0 || len(u.doc.pencil) != 0 || u.tool != "select" || u.chatOpen || u.startShown() || u.room() < gtx.Dp(300) || u.size.Y-u.ceiling() < gtx.Dp(360) {
		return
	}
	w := min(gtx.Dp(388), u.room()-gtx.Dp(28))
	u.island(gtx, &u.tags[31], func(s image.Point) image.Point {
		return image.Pt(u.middle()-s.X/2, u.ceiling()+(u.size.Y-u.ceiling()-s.Y)/2)
	}, func(gtx layout.Context) layout.Dimensions {
		c := &column{u: u, gtx: gtx, w: w - gtx.Dp(28), y: gtx.Dp(14)}
		at(gtx, gtx.Dp(14), 0, func() {
			c.text(tr("Start with an idea"), 22, font.Bold, workspaceInk)
			c.text(tr("Sketch freely, map a workflow, or plan with AI."), 13, font.Normal, muted)
			c.gap(12)
			switch c.pills(pill{id: "empty:draw", text: tr("Start drawing"), back: purple}, pill{id: "empty:shape", text: tr("Add a shape")}, pill{id: "empty:chat", text: tr("Ask AI")}) {
			case 0:
				u.setTool("pen")
			case 1:
				u.setTool("rect")
			case 2:
				u.openChat(true)
			}
			c.gap(10)
		})
		return layout.Dimensions{Size: image.Pt(w, c.y)}
	})
}
