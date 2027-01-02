package main

// brain.go: what the brain knows about every project (GET /api/brain), and its own board: the read-only map that the server
// draws (brain_scene.go). A click there leads to a board or to where something was drawn.

import (
	"image"
	"slices"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
)

type badge struct {
	Show  bool `json:"show"`
	Count int  `json:"count"`
}

type knowledge struct {
	Projects []*projectBrain  `json:"projects"`
	Rules    []*rule          `json:"rules"`
	Glossary []*term          `json:"glossary"`
	Badges   map[string]badge `json:"badges"`
	Tuning   struct {
		RecallRound  int  `json:"recall_round"`
		RecallInvite bool `json:"recall_invite"`
		NoFlow       bool `json:"no_flow"`
	} `json:"tuning"`
}

type projectBrain struct {
	ID        string        `json:"id"`
	Title     string        `json:"title"`
	Boards    []*boardBrain `json:"boards"`
	Facts     []*fact       `json:"facts"`
	Reviewed  *time.Time    `json:"reviewed"`
	Reviewing bool          `json:"reviewing"`
}

// fact holds in the whole project; not confirmed: a proposal.
type fact struct {
	ID        string       `json:"id"`
	Text      string       `json:"text"`
	Boards    []string     `json:"boards"`
	Confirmed *time.Time   `json:"confirmed"`
	Changed   *newDecision `json:"changed"` // the decision behind it changed
	Skill     bool         `json:"skill"`
}

type rule struct {
	ID        string     `json:"id"`
	Text      string     `json:"text"`
	Why       string     `json:"why"`
	Confirmed *time.Time `json:"confirmed"`
	Mark      *struct {
		Color   string `json:"color"`
		Symbol  string `json:"symbol"`
		Meaning string `json:"meaning"`
	} `json:"mark"`
}

type term struct {
	ID        string     `json:"id"`
	Term      string     `json:"term"`
	Means     string     `json:"means"`
	Forms     []string   `json:"forms"`
	Why       string     `json:"why"`
	Confirmed *time.Time `json:"confirmed"`
}

// recallItem is a question about an old decision.
type recallItem struct {
	ID       string    `json:"id"`
	Question string    `json:"question"`
	Answer   string    `json:"answer"`
	Elements []string  `json:"elements"`
	Due      time.Time `json:"due"`
	Off      bool      `json:"off"`
}

func (b *boardBrain) needsMap() bool {
	return b != nil && !b.Archived && b.Count > 0 && (b.Map == nil || b.Stale)
}

// projectOf is the project of the open board.
func (u *ui) projectOf() *projectBrain {
	if u.doc != nil && !u.brainOn {
		for _, p := range u.know.Projects {
			if slices.ContainsFunc(p.Boards, func(b *boardBrain) bool { return b.ID == u.doc.id }) {
				return p
			}
		}
	}
	return nil
}

// ---------- the board of the brain ----------

func (u *ui) showBrain() {
	if u.brainOn {
		return
	}
	u.endAction()
	u.finishTyping()
	u.closeCard()
	u.stopTour()
	u.brainOn, u.boardView, u.brainFit = true, u.view, true
	u.brainPanelClosed = false
	if u.doc != nil {
		u.brainDetails = u.doc.id
	}
	u.again = true
	u.poke()
	go u.readBrain()
}

// leaveBrain shows the open board again, where it was.
func (u *ui) leaveBrain() {
	if u.brainOn {
		u.brainOn, u.view, u.brainScene, u.brainEls = false, u.boardView, nil, nil
		u.touch()
	}
}

func (u *ui) readBrain() {
	var els []*element
	if err := u.c.get("/api/brain/scene", &els); err != nil {
		u.mu.Lock()
		defer u.mu.Unlock()
		u.say(tr("The brain could not be read: ") + err.Error())
		return
	}
	s := u.boardScene(&board{ID: "brain:", Rev: -2, Elements: els})
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.brainOn {
		return
	}
	u.brainScene, u.brainEls = s, els
	u.refresh()
}

// brainAt is what a click on the brain leads to.
func (u *ui) brainAt(at f32.Point) *element {
	p := u.toBoard(at)
	for i := len(u.brainEls) - 1; i >= 0; i-- {
		e, tol := u.brainEls[i], u.px(2)
		tip, _ := e.raw["tip"].(string)
		if tip != "" {
			tol = u.px(9)
		} else if !strings.HasPrefix(e.ID, "bb:") && !strings.HasPrefix(e.ID, "bg:") {
			continue
		}
		if e.hit(p[0], p[1], tol, false, u.measure) {
			return e
		}
	}
	return nil
}

func (u *ui) clickBrain(at f32.Point) {
	e := u.brainAt(at)
	if e == nil {
		return
	}
	if proof, _ := e.raw["proof"].(map[string]any); proof != nil {
		board, _ := proof["board"].(string)
		var ids []string
		list, _ := proof["elements"].([]any)
		for _, v := range list {
			if id, ok := v.(string); ok {
				ids = append(ids, id)
			}
		}
		u.showAt(board, ids)
	} else if id, ok := strings.CutPrefix(e.ID, "bb:"); ok {
		u.goTo(id)
	} else if id, ok := strings.CutPrefix(e.ID, "bg:"); ok {
		var els []*element
		for _, o := range u.brainEls {
			if strings.HasPrefix(o.ID, "bk:"+id+":") {
				els = append(els, o)
			}
		}
		u.fitTo(els)
	}
}

// showAt opens a board and marks elements on it until the next click.
func (u *ui) showAt(board string, ids []string) {
	u.goTo(board)
	u.marks, u.marksOn, u.marksNew = ids, board, true
	u.again = true
}

// tendMarks keeps those elements lit; once their board is open it brings them into view.
func (u *ui) tendMarks() {
	if u.doc == nil || u.brainOn || u.marksOn != u.doc.id {
		return
	}
	u.light(u.marks...)
	if u.marksNew {
		u.marksNew = false
		u.reveal(u.marks)
	}
}

// brainBar tells what is shown, and leads back.
func (u *ui) brainBar(gtx layout.Context) {
	u.island(gtx, &u.tags[24], func(s image.Point) image.Point { return image.Pt(u.middle()-s.X/2, u.ceiling()+gtx.Dp(12)) }, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Constraints{Max: image.Pt(max(gtx.Dp(200), u.room()), gtx.Dp(28))}
		text := tr("✺ Brain · click a card to open its board")
		if u.brainScene == nil {
			text = tr("✺ Reading the brain…")
		}
		x := gtx.Dp(8)
		at(gtx, x, gtx.Dp(5), func() { x += u.label(gtx, text, 13, font.Normal, "#862e9c").Size.X + gtx.Dp(12) })
		var d layout.Dimensions
		at(gtx, x, 0, func() {
			var hit int
			if hit, d = u.pills(gtx, []pill{{id: "brain:back", text: tr("Back to the board"), hint: "Esc"}}); hit == 0 {
				u.leaveBrain()
			}
		})
		return layout.Dimensions{Size: image.Pt(x+d.Size.X, d.Size.Y)}
	})
}

// brainRest is how long the mouse rests on a card until its details show: on the way
// to the panel it passes over others, which must not take the place of the chosen one.
const brainRest = 300 * time.Millisecond

func (u *ui) tendBrainDetails(gtx layout.Context) {
	over := ""
	if u.over {
		if e := u.brainAt(u.mouse); e != nil {
			if id, ok := strings.CutPrefix(e.ID, "bb:"); ok && u.brain[id] != nil {
				over = id
			}
			if proof, _ := e.raw["proof"].(map[string]any); proof != nil {
				if id, _ := proof["board"].(string); u.brain[id] != nil {
					over = id
				}
			}
		}
	}
	if over == u.brainDetails {
		over = ""
	}
	if over != u.brainOver {
		u.brainOver, u.brainOverAt = over, gtx.Now
	}
	if over == "" {
		return
	}
	if due := u.brainOverAt.Add(brainRest); gtx.Now.Before(due) {
		gtx.Execute(op.InvalidateCmd{At: due})
		return
	}
	u.brainDetails, u.brainOver, u.again = over, "", true
}

// The inspector reads the existing brain data: it never invents decisions or calls the AI.
func (u *ui) brainInspectorWidth() float64 {
	if !u.brainOn || u.brainPanelClosed || u.brain[u.brainDetails] == nil ||
		float64(u.size.X)-u.side() < 830*u.scale {
		return 0
	}
	return 300 * u.scale
}

func (u *ui) brainInspector(gtx layout.Context) {
	u.tendBrainDetails(gtx)
	w := int(u.brainInspectorWidth())
	b := u.brain[u.brainDetails]
	if w == 0 || b == nil {
		return
	}
	defer op.Offset(image.Pt(u.size.X-w, u.ceiling())).Push(gtx.Ops).Pop()
	size := image.Pt(w, u.size.Y-u.ceiling())
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	paint.Fill(gtx.Ops, hex("#ffffff"))
	event.Op(gtx.Ops, &u.tags[24])
	pointer.CursorDefault.Add(gtx.Ops)
	bar(gtx, 0, 0, 1, size.Y, hex(workspaceBorder))
	gtx.Constraints = layout.Exact(size)
	u.scrolled(gtx, "brain:inspector", func(c *column) {
		c.gap(10)
		if c.head(tr("Board details"), workspaceInk, "brain:details:close") {
			u.brainPanelClosed, u.brainFit, u.again = true, true, true
			return
		}
		c.text(b.Title, 19, font.SemiBold, workspaceInk)
		if m := b.Map; m != nil {
			ink, status := muted, tr("not confirmed")
			if m.Confirmed && !b.Stale {
				ink, status = workspaceConfirmed, tr("confirmed")
			}
			c.text("● "+status, 12, font.SemiBold, ink)
			c.gap(8)
			if m.Summary != "" {
				c.box(hex("#f6f5fc"), workspaceBorder, 10, func(c *column) {
					c.title(tr("Summary"), workspaceInk)
					c.text(m.Summary, 13, font.Normal, workspaceInk)
				})
			}
			if len(m.Decisions) > 0 {
				c.gap(12)
				c.title(tr("Decisions"), workspaceInk)
				for _, decision := range m.Decisions {
					c.text("• "+decision, 13, font.Normal, workspaceInk)
				}
			}
			if len(m.Open) > 0 || len(m.Unsure) > 0 {
				c.gap(12)
				c.title(tr("Open questions"), workspaceInk)
				for _, question := range append(slices.Clone(m.Open), m.Unsure...) {
					c.text("• "+question, 13, font.Normal, "#e8590c")
				}
			}
		} else {
			c.text(tr("not mapped"), 13, font.Normal, muted)
		}
		c.gap(12)
		if c.pills(pill{id: "brain:details:open", text: tr("Open board"), back: purple}) == 0 {
			u.goTo(b.ID)
		}
	})
}

// veil hides the board while a question about it is open: remembering comes before looking.
func (u *ui) veil(gtx layout.Context) {
	r := image.Rect(int(u.side()), u.ceiling(), u.size.X-int(u.right()), u.size.Y)
	bar(gtx, r.Min.X, r.Min.Y, r.Max.X, r.Max.Y, hex("#f8f0fc"))
	area := clip.Rect(r).Push(gtx.Ops)
	event.Op(gtx.Ops, &u.tags[25])
	pointer.CursorDefault.Add(gtx.Ops)
	area.Pop()
	gtx.Constraints = layout.Constraints{Max: image.Pt(r.Dx(), gtx.Dp(30))}
	at(gtx, r.Min.X+r.Dx()/2-gtx.Dp(150), r.Min.Y+r.Dy()/2, func() {
		u.label(gtx, tr("The board shows once you have given your answer"), 15, font.Normal, "#862e9c")
	})
}

// escapeCard closes what lies uppermost.
func (u *ui) escapeCard() bool {
	switch {
	case u.dev != nil:
		u.closeDeveloper()
	case u.exporting:
		u.exporting = false
	case len(u.ghosts) > 0:
		u.dropGhosts()
	case u.card != "":
		u.closeCard()
	case u.brainOn:
		u.leaveBrain()
	default:
		return false
	}
	u.again = true
	return true
}
