package main

// sidebar.go: the list at the left: the brain and its cards, projects with their boards, the archive. Right click (or the
// pencil that appears) renames; dragging a board onto another project moves it there.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"math"
	"net/url"
	"slices"
	"strings"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
)

const sideWidth = 260

// side is the width of the board list, in pixels.
func (u *ui) side() float64 {
	if u.look.SideClosed {
		return 0
	}
	return math.Min(sideWidth*u.scale, math.Max(140*u.scale, float64(u.size.X)*0.29))
}

type sideRow struct {
	kind     string // new | nav | project | board | archive | empty | add
	id, text string
	project  string
	count    int
	info     *boardBrain
}

// grab is a board on its way to another project.
type grab struct {
	row  sideRow
	from f32.Point
	on   bool
	over string // the project under the mouse
}

func (u *ui) sideRows() []sideRow {
	pending, asked := 0, 0
	for _, b := range u.brain {
		if b.needsMap() {
			pending++
		}
	}
	for _, r := range u.know.Rules {
		if r.Confirmed == nil {
			asked++
		}
	}
	for _, t := range u.know.Glossary {
		if t.Confirmed == nil {
			asked++
		}
	}
	rows := []sideRow{{kind: "new", text: tr("New board")}, {kind: "nav", id: "brain", text: tr("Brain"), count: pending}}
	if u.boardQuery() != "" {
		rows = append(rows, sideRow{kind: "nav", id: "clear-search", text: tr("Clear search")})
	}
	if b := u.know.Badges["recall"]; b.Show {
		rows = append(rows, sideRow{kind: "nav", id: "recall", text: tr("Recall"), count: b.Count})
	}
	if b := u.know.Badges["review"]; b.Show {
		rows = append(rows, sideRow{kind: "nav", id: "review", text: tr("Review"), count: b.Count})
	}
	rows = append(rows, sideRow{kind: "nav", id: "rules", text: tr("Rules"), count: asked}, sideRow{kind: "nav", id: "dev", text: tr("Settings")})
	if u.update.news() {
		rows = append(rows, sideRow{kind: "nav", id: "update", text: fmt.Sprintf(tr("New version %s"), bareVersion(u.update.Latest))})
	}
	for _, p := range u.projects {
		query := u.boardQuery()
		projectMatch := query == "" || strings.Contains(strings.ToLower(p.Title), query)
		if !projectMatch && !slices.ContainsFunc(p.Boards, func(b boardInfo) bool { return u.matchesBoard(b, query) }) {
			continue
		}
		rows = append(rows, sideRow{kind: "project", id: p.ID, text: p.Title, project: p.ID})
		if query == "" && u.collapsed(p) {
			continue
		}
		var old []sideRow
		here := false
		for _, b := range p.Boards {
			if !projectMatch && !u.matchesBoard(b, query) {
				continue
			}
			r := sideRow{kind: "board", id: b.ID, text: b.Title, project: p.ID, info: u.brain[b.ID]}
			if r.info != nil && r.info.Archived {
				old = append(old, r)
				here = here || u.isOpen(b.ID)
				continue
			}
			rows = append(rows, r)
		}
		if len(old) > 0 {
			rows = append(rows, sideRow{kind: "archive", id: p.ID, project: p.ID, count: len(old)})
			if u.archives[p.ID] || here || query != "" {
				rows = append(rows, old...)
			}
		}
		if len(p.Boards) == 0 {
			rows = append(rows, sideRow{kind: "empty", text: tr("no boards yet"), project: p.ID})
		}
	}
	return append(rows, sideRow{kind: "add", text: tr("New project")})
}

func (u *ui) isOpen(board string) bool { return u.doc != nil && u.doc.id == board }

// collapsed: a project with the open board always shows its boards.
func (u *ui) collapsed(p projectInfo) bool {
	return u.look.Folded[p.ID] && !slices.ContainsFunc(p.Boards, func(b boardInfo) bool { return u.isOpen(b.ID) })
}

func (u *ui) sidebar(gtx layout.Context) {
	if u.look.SideClosed {
		return
	}
	gtx.Constraints = layout.Exact(image.Pt(int(u.side()), gtx.Constraints.Max.Y-u.ceiling()))
	defer op.Offset(image.Pt(0, u.ceiling())).Push(gtx.Ops).Pop()
	defer clip.Rect(image.Rectangle{Max: gtx.Constraints.Max}).Push(gtx.Ops).Pop()
	paint.Fill(gtx.Ops, hex("#f8f8fa"))
	bar(gtx, gtx.Constraints.Max.X-1, 0, gtx.Constraints.Max.X, gtx.Constraints.Max.Y, hex(workspaceBorder))
	event.Op(gtx.Ops, &u.list) // the board below must not get these clicks
	pointer.CursorDefault.Add(gtx.Ops)
	if u.area != nil {
		y := u.explorer(gtx, gtx.Constraints.Max.X, gtx.Constraints.Max.Y*46/100)
		defer op.Offset(image.Pt(0, y)).Push(gtx.Ops).Pop()
		gtx.Constraints = layout.Exact(gtx.Constraints.Max.Sub(image.Pt(0, y)))
	}
	rows := u.sideRows()
	u.sideMouse(gtx)
	tall := make([]int, len(rows))
	u.list.Layout(gtx, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		d := u.sideRow(gtx, rows[i])
		tall[i] = d.Size.Y
		return d
	})
	// where the rows lie, for the mouse
	u.rowsAt = u.rowsAt[:0]
	y := -u.list.Position.Offset
	for i := u.list.Position.First; i < len(rows) && i < u.list.Position.First+u.list.Position.Count; i++ {
		u.rowsAt = append(u.rowsAt, rowPlace{rows[i], y, y + tall[i]})
		y += tall[i]
	}
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	defer clip.Rect(image.Rectangle{Max: gtx.Constraints.Max}).Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &u.rowsAt)
}

type rowPlace struct {
	sideRow
	top, bottom int
}

// sideMouse handles what a click of a button does not cover: the right button, and dragging a board.
func (u *ui) sideMouse(gtx layout.Context) {
	under := func(p f32.Point) *rowPlace {
		for i := range u.rowsAt {
			if r := &u.rowsAt[i]; int(p.Y) >= r.top && int(p.Y) < r.bottom {
				return r
			}
		}
		return nil
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &u.rowsAt, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel})
		if !ok {
			return
		}
		e, yes := ev.(pointer.Event)
		if !yes {
			continue
		}
		r := under(e.Position)
		switch e.Kind {
		case pointer.Press:
			switch {
			case r == nil:
			case e.Buttons == pointer.ButtonSecondary && (r.kind == "board" || r.kind == "project"):
				u.rename(r.sideRow)
			case e.Buttons == pointer.ButtonPrimary && r.kind == "board" && u.renaming == "":
				u.carried = &grab{row: r.sideRow, from: e.Position}
			}
		case pointer.Drag:
			if g := u.carried; g != nil {
				g.on = g.on || dist32(e.Position, g.from) > float32(gtx.Dp(8))
				if g.over = ""; r != nil && r.project != g.row.project {
					g.over = r.project
				}
			}
		case pointer.Release:
			if g := u.carried; g != nil && g.on && g.over != "" {
				u.change("/api/boards/"+url.PathEscape(g.row.id), map[string]any{"project": g.over})
			}
			u.carried = nil
		case pointer.Cancel:
			u.carried = nil
		}
	}
}

// change sends a PATCH; the event of the server brings the new list.
func (u *ui) change(path string, body map[string]any) {
	u.later(func() error {
		b, _ := json.Marshal(body)
		return u.c.do("PATCH", path, bytes.NewReader(b), "application/json")
	}, u.poke)
}

func (u *ui) rename(r sideRow) {
	u.renaming, u.renameHad = r.kind+":"+r.id, false
	delete(u.editors, "rename")
	ed := u.editor("rename")
	ed.SetText(r.text)
	ed.SetCaret(ed.Len(), 0)
	u.focusField, u.again = "rename", true
}

// nameField takes the new name; leaving it keeps the old one.
func (u *ui) nameField(gtx layout.Context, r sideRow) layout.Dimensions {
	stop := func() {
		u.renaming, u.again = "", true
		delete(u.editors, "rename")
	}
	sent, d := u.field(gtx, "rename", tr("Name of the new project"), 1)
	name := strings.TrimSpace(u.editor("rename").Text())
	switch has := gtx.Focused(u.editor("rename")); {
	case sent:
		stop()
		switch {
		case name == "" || name == r.text && r.kind != "add":
		case r.kind == "add":
			var v struct{ ID string }
			u.later(func() error { return u.c.post("/api/projects", map[string]any{"title": name}, &v) }, func() { u.newBoard(v.ID) })
		case r.kind == "project":
			u.change("/api/projects/"+url.PathEscape(r.id), map[string]any{"title": name})
		default:
			u.change("/api/boards/"+url.PathEscape(r.id), map[string]any{"title": name})
		}
	case has:
		u.renameHad = true
	case u.renameHad:
		stop()
	}
	return d
}

func (u *ui) sideRow(gtx layout.Context, r sideRow) layout.Dimensions {
	width, h, left := gtx.Constraints.Max.X, gtx.Dp(28), gtx.Dp(8)
	top, size, weight, ink, back := 0, 13, font.Normal, "#343a40", color.NRGBA{}
	text, id, sign := r.text, "", "" // the sign stands in front, in a column of its own
	switch r.kind {
	case "new":
		top, id, weight = gtx.Dp(10), "side:new", font.SemiBold
		back, ink = purple, "#ffffff"
		sign = "+"
	case "nav":
		id = "side:" + r.id
		sign = map[string]string{"brain": "✺", "recall": "?", "review": "☑", "rules": "§", "dev": "⚙", "update": "↑", "clear-search": "×"}[r.id]
		if r.id == "update" {
			ink, weight = "#862e9c", font.SemiBold
		}
		if u.dev != nil && r.id == "dev" || u.dev == nil && (r.id == "brain" && u.brainOn || r.id != "brain" && u.card == r.id) {
			back = chosen
		}
	case "project":
		top, id, weight, ink = gtx.Dp(10), "project:"+r.id, font.SemiBold, "#1e1e1e"
		sign = "▾"
		if i := slices.IndexFunc(u.projects, func(p projectInfo) bool { return p.ID == r.id }); i >= 0 && u.collapsed(u.projects[i]) {
			sign = "▸"
		}
		if g := u.carried; g != nil && g.on && g.over == r.id {
			back = hex("#eebefa")
		}
	case "board":
		id = "board:" + r.id
		if u.isOpen(r.id) && !u.brainOn && u.dev == nil {
			back = chosen
		}
		if b := r.info; b != nil && (b.Faded || b.Archived) {
			ink = "#a5a5b0"
		}
	case "archive":
		id, size, ink = "archive:"+r.id, 12, muted
		text, sign = fmt.Sprintf(tr("Archive (%d)"), r.count), "▸"
		if u.archives[r.id] {
			sign = "▾"
		}
	case "empty":
		size, ink = 12, muted
	case "add":
		top, id, ink, sign = gtx.Dp(12), "side:project", muted, "+"
	}
	full := image.Pt(width-2*left, h)
	if u.renaming == r.kind+":"+r.id {
		in := gtx
		in.Constraints = layout.Constraints{Max: image.Pt(full.X, 1<<20)}
		var d layout.Dimensions
		at(gtx, left, top, func() { d = u.nameField(in, r) })
		return layout.Dimensions{Size: image.Pt(width, top+d.Size.Y+gtx.Dp(2))}
	}
	named := r.kind == "board" || r.kind == "project"
	near := named && (u.clickable(id).Hovered() || u.clickable("rename:"+id).Hovered())
	hit, edit, add := false, false, false
	at(gtx, left, top, func() {
		draw := func(gtx layout.Context) layout.Dimensions {
			end := full.X - gtx.Dp(8)
			free := gtx
			free.Constraints = layout.Constraints{Max: image.Pt(full.X, h)}
			if near {
				end -= gtx.Dp(24)
			}
			if r.kind == "project" {
				end -= gtx.Dp(24)
			}
			if r.kind == "nav" && r.count > 0 { // the badge
				m := op.Record(gtx.Ops)
				d := u.label(free, fmt.Sprint(r.count), 11, font.SemiBold, "#862e9c")
				body := m.Stop()
				w := max(gtx.Dp(18), d.Size.X+gtx.Dp(10))
				end -= w
				at(gtx, end, gtx.Dp(5), func() {
					fill(gtx, image.Rect(0, 0, w, gtx.Dp(18)), 9, hex("#f3d9fa"))
					at(gtx, (w-d.Size.X)/2, (gtx.Dp(18)-d.Size.Y)/2, func() { body.Add(gtx.Ops) })
				})
			}
			if b := r.info; b.needsMap() {
				n := gtx.Dp(8)
				end -= n
				dot, edge := "#ffffff", "#9c36b5"
				if b.Map != nil {
					dot, edge = "#ffd8a8", "#e8590c"
				}
				p := image.Rect(end, (h-n)/2, end+n, (h-n)/2+n)
				paint.FillShape(gtx.Ops, hex(edge), clip.Ellipse(p).Op(gtx.Ops))
				paint.FillShape(gtx.Ops, hex(dot), clip.Ellipse(p.Inset(max(1, gtx.Dp(1)))).Op(gtx.Ops))
				end -= gtx.Dp(6)
			}
			if b := r.info; b != nil && b.Pencil > 0 {
				end -= gtx.Dp(16)
				at(gtx, end, gtx.Dp(5), func() { u.label(free, "✎", 12, font.Normal, pencilInk) })
			}
			free.Constraints.Max.X = gtx.Dp(20)
			if sign != "" {
				at(gtx, gtx.Dp(8), gtx.Dp(5), func() { u.label(free, sign, unitSp(size), weight, ink) })
			}
			start := gtx.Dp(26)
			free.Constraints.Max.X = max(0, end-start-gtx.Dp(4))
			m := op.Record(gtx.Ops)
			d := u.label(free, text, unitSp(size), weight, ink)
			body := m.Stop()
			at(gtx, start, (h-d.Size.Y)/2, func() { body.Add(gtx.Ops) })
			return layout.Dimensions{Size: full}
		}
		if id == "" {
			draw(gtx)
			return
		}
		hit, _ = u.button(gtx, id, "", full, back, hover, draw)
		x, n := full.X, gtx.Dp(24)
		if r.kind == "project" {
			x -= n + gtx.Dp(2)
			at(gtx, x, gtx.Dp(2), func() { add = u.symbol(gtx, "new:"+r.id, "+", tr("New board in this project"), n) })
		}
		if near {
			at(gtx, x-n-gtx.Dp(2), gtx.Dp(2), func() {
				edit = u.symbol(gtx, "rename:"+id, "✎", tr("Rename (right click)"), n)
			})
		}
	})
	switch {
	case add:
		u.newBoard(r.id)
	case edit:
		u.rename(r)
	case hit:
		u.sideClick(r)
	}
	return layout.Dimensions{Size: image.Pt(width, top+h)}
}

func (u *ui) sideClick(r sideRow) {
	u.again = true
	toggle := func(m *map[string]bool) {
		if *m == nil {
			*m = map[string]bool{}
		}
		(*m)[r.id] = !(*m)[r.id]
	}
	switch r.kind {
	case "new":
		u.newBoard("")
	case "nav":
		if r.id == "clear-search" {
			u.editor("workspace:search").SetText("")
			u.list.Position.First, u.list.Position.Offset = 0, 0
			return
		}
		if r.id == "dev" {
			u.openDeveloper()
			return
		}
		u.closeDeveloper()
		if r.id == "update" {
			u.updateOpen = !u.updateOpen
			return
		}
		if r.id != "brain" {
			u.openCard(r.id)
		} else {
			u.showBrain()
		}
	case "project":
		toggle(&u.look.Folded)
		u.keepLook()
	case "archive":
		toggle(&u.archives)
	case "board":
		u.goTo(r.id)
	case "add":
		u.rename(sideRow{kind: "add"})
	}
}

// newBoard opens an empty board with the pen in hand. Without a project: in the one of the open board. An empty board
// without a name is used again. then runs when the board is there.
func (u *ui) newBoard(project string, then ...func()) {
	u.finishTyping()
	if p := u.projectOf(); project == "" && p != nil {
		project = p.ID
	}
	if project == "" && len(u.projects) > 0 {
		project = u.projects[0].ID
	}
	id := ""
	for _, p := range u.know.Projects {
		for _, b := range p.Boards {
			if p.ID == project && (b.Title == "New board" || b.Title == "Yeni tahta") && b.Count == 0 && !b.Archived && !(u.isOpen(b.ID) && len(u.doc.els) > 0) {
				id = b.ID
			}
		}
	}
	go func() {
		var err error
		if project == "" {
			var v struct{ ID string }
			err = u.c.post("/api/projects", map[string]any{"id": "general", "title": tr("General")}, &v)
			project = v.ID
		}
		if id == "" && err == nil {
			id, err = u.c.newBoard(project)
		}
		u.mu.Lock()
		defer u.mu.Unlock()
		if err != nil {
			u.say(err.Error())
			return
		}
		u.goTo(id)
		u.setTool("pen")
		for _, f := range then {
			f()
		}
	}()
}

// goTo opens a board; the link saves the one that is open first.
func (u *ui) goTo(id string) {
	u.closeDeveloper()
	u.endAction()
	u.finishTyping()
	u.leaveBrain()
	u.want = id
	u.poke()
}

func (u *ui) toggleSide() {
	before := u.middle()
	u.look.SideClosed = !u.look.SideClosed
	u.view.x += float64(u.middle() - before) // what was in the middle stays there
	u.keepLook()
	u.again = true
}
