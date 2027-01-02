package main

// edit.go: drawing and editing with mouse and keyboard: the tools, selecting, moving, resizing, copying.

import (
	"image"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
)

type tool struct{ id, label, key, num string }

var tools = []tool{
	{"select", "Select", "V", "1"}, {"hand", "Move the view", "H", ""}, {"rect", "Box, table, flow shapes", "R", "2"}, {"diamond", "Diamond", "D", "3"},
	{"ellipse", "Ellipse", "O", "4"}, {"arrow", "Arrow", "A", "5"}, {"line", "Line", "L", "6"},
	{"pen", "Pen (hold still for half a second and it becomes a shape)", "P", "7"}, {"text", "Text", "T", "8"},
	{"comment", "Note (question / request for Claude)", "N", "9"}, {"image", "Add a picture or a 3D model (STL); or paste, or drag one in", "I", ""}, {"eraser", "Eraser", "E", "0"},
}

const (
	holdStill = 500 * time.Millisecond // a pen that rests this long turns into a shape
	doubleTap = 400 * time.Millisecond
)

// action is what the mouse is doing while a button is down.
type action struct {
	kind    string        // pan | move | marquee | box | seg | pen | snapped | corner | point | offset | erase
	start   pt            // on the board
	screen  f32.Point     // in the window
	view    view          // pan: where it started
	before  []*element    // for undo
	base    []*element    // move: the list it is worked out from
	origin  map[string]pt // move: which elements, and where they were
	el      *element      // the element being changed, as it was
	h       handle
	box     rect4
	cur     pt // marquee: the other corner
	had     map[string]bool
	moved   bool
	still   time.Time // pen: since when it rests
	stillAt f32.Point
	pen     *element // snapped: the line it was
}

type handle struct {
	kind string // corner | point | offset
	c    string // nw | ne | sw | se
	i    int
	p    pt
}

func (u *ui) busy() bool { return u.act != nil || u.typing != nil || u.turning != nil }

// touch: something on the board looks different.
func (u *ui) touch() { u.stale, u.again = true, true }

// changed prunes the selection after a change of the board.
func (u *ui) changed([]*element) {
	pale := u.pale()
	for id := range u.sel {
		if u.doc.find(id) == nil && indexOf(pale, id) < 0 {
			delete(u.sel, id)
		}
	}
	u.touch()
}

func (u *ui) commit(next []*element) { u.commitFrom(u.doc.els, next) }

func (u *ui) commitFrom(before, next []*element) {
	u.doc.commitFrom(before, next)
	u.ghosts = nil
	u.drew()
	u.changed(nil)
	u.poke()
}

func (u *ui) choose(ids ...string) {
	u.sel = map[string]bool{}
	for _, id := range ids {
		u.sel[id] = true
	}
	u.touch()
	u.poke()
}

func (u *ui) selected() (out []*element) {
	if u.doc == nil {
		return nil
	}
	for _, e := range u.doc.els {
		if u.sel[e.ID] {
			out = append(out, e)
		}
	}
	return
}

func (u *ui) selectedIDs() []string {
	ids := []string{}
	for _, e := range u.selected() {
		ids = append(ids, e.ID)
	}
	return ids
}

func (u *ui) setTool(t string) {
	if t == "image" {
		u.choosePictures()
		return
	}
	u.finishTyping()
	if u.tool = t; t != "select" {
		u.choose()
	}
	u.touch()
}

// px is the size of a CSS pixel on the board.
func (u *ui) px(n float64) float64 { return n * u.scale / u.view.z }

func (u *ui) toBoard(p f32.Point) pt {
	return pt{(float64(p.X) - u.view.x) / u.view.z, (float64(p.Y) - u.view.y) / u.view.z}
}

func (u *ui) measure(s string, size float64) float64 { return u.p.text.measure(s, size) }

// top is the uppermost element under the point.
func (u *ui) top(p pt) *element {
	tol := u.px(6)
	hidden := folded(u.doc.els, u.measure)
	for i := len(u.doc.els) - 1; i >= 0; i-- {
		e := u.doc.els[i]
		if hidden[e.ID] {
			continue
		}
		if e.phase() { // taken by its title or edge: inside you select what it holds
			title := p[1] >= e.Y-frameTitle && p[1] <= e.Y && p[0] >= e.X && p[0] <= e.X+e.W
			empty := *e
			empty.Fill = "transparent"
			if title || empty.hit(p[0], p[1], tol, false, u.measure) {
				return e
			}
		} else if e.hit(p[0], p[1], tol, false, u.measure) {
			return e
		}
	}
	return nil
}

func (u *ui) foldAt(p pt) *element {
	hidden := folded(u.doc.els, u.measure)
	for i := len(u.doc.els) - 1; i >= 0; i-- {
		if e := u.doc.els[i]; e.phase() && !hidden[e.ID] && p[0] >= e.X && p[0] <= e.X+or(e.FontSize, 18)*1.3 && p[1] >= e.Y-frameTitle && p[1] <= e.Y {
			return e
		}
	}
	return nil
}

func (u *ui) handles() []handle {
	sel := u.selected()
	if u.tool != "select" || len(sel) != 1 || u.act != nil && u.act.kind == "move" || u.typing != nil {
		return nil
	}
	e := sel[0]
	ps := e.points()
	switch {
	case e.Type == "dim":
		g := dimGeometry(e, u.measure)
		return []handle{{kind: "point", p: pt{e.X + g.a[0], e.Y + g.a[1]}}, {kind: "point", i: len(ps) - 1, p: pt{e.X + g.b[0], e.Y + g.b[1]}},
			{kind: "offset", p: pt{e.X + (g.p1[0]+g.p2[0])/2, e.Y + (g.p1[1]+g.p2[1])/2}}}
	case e.Type == "line" || e.Type == "arrow":
		last := ps[len(ps)-1]
		return []handle{{kind: "point", p: pt{e.X + ps[0][0], e.Y + ps[0][1]}}, {kind: "point", i: len(ps) - 1, p: pt{e.X + last[0], e.Y + last[1]}}}
	case e.box() || e.Type == "text":
		b, p := e.bounds(u.measure), u.px(4)
		return []handle{{kind: "corner", c: "nw", p: pt{b[0] - p, b[1] - p}}, {kind: "corner", c: "ne", p: pt{b[2] + p, b[1] - p}},
			{kind: "corner", c: "sw", p: pt{b[0] - p, b[3] + p}}, {kind: "corner", c: "se", p: pt{b[2] + p, b[3] + p}}}
	}
	return nil
}

func (u *ui) handleAt(p pt) *handle {
	r := u.px(8)
	for _, h := range u.handles() {
		if math.Abs(h.p[0]-p[0]) <= r && math.Abs(h.p[1]-p[1]) <= r {
			return &h
		}
	}
	return nil
}

// ---------- new elements ----------

// what counts when an element does not say; chosen for a selection it is not carried over to the next drawing
var base = map[string]any{"shape": "", "elbow": false, "tail": "none", "head": "arrow"}

func newStyle() map[string]any {
	return map[string]any{"stroke": "#1e1e1e", "fill": "transparent", "fillStyle": "hachure", "strokeWidth": 2.0, "strokeStyle": "solid", "roughness": 1.0, "round": true, "fontSize": 24.0}
}

func (u *ui) make(props map[string]any) *element {
	d := map[string]any{"id": newID(), "seed": float64(newSeed()), "author": "user"}
	for _, k := range []string{"stroke", "fill", "fillStyle", "strokeWidth", "strokeStyle", "roughness"} {
		d[k] = u.style[k]
	}
	for _, k := range map[any][]string{"rect": {"shape"}, "arrow": {"elbow", "tail", "head"}}[props["type"]] {
		if v, ok := u.style[k]; ok && v != base[k] {
			d[k] = v
		}
	}
	if d["shape"] == "frame" {
		maps.Copy(d, map[string]any{"stroke": "#868e96", "fill": "#f8f9fa", "fillStyle": "solid", "strokeWidth": 1.0, "roughness": 0.0, "fontSize": 22.0})
	}
	maps.Copy(d, props)
	return newElement(d, u.measure)
}

func (u *ui) addDraft(keepTool bool) *element {
	e := u.draft
	u.draft = nil
	if e.phase() { // behind what it holds
		u.commit(append([]*element{e}, u.doc.els...))
	} else {
		u.commit(append(slices.Clone(u.doc.els), e))
	}
	if !keepTool {
		u.setTool("select")
		u.choose(e.ID)
	}
	return e
}

// asShape gives a recognized shape the look of the pen line.
func (u *ui) asShape(pen *element, shape map[string]any) *element {
	d := map[string]any{"stroke": pen.Stroke, "strokeWidth": pen.width(), "fill": "transparent"}
	if pen.Opacity != nil {
		d["opacity"] = *pen.Opacity
	}
	maps.Copy(d, shape)
	return u.make(d)
}

// ---------- the mouse ----------

func (u *ui) press(ev pointer.Event) {
	p := u.toBoard(ev.Position)
	if u.marks, u.again = nil, true; u.exporting {
		u.exporting = false
	}
	again := ev.Time-u.lastPress < doubleTap && dist32(ev.Position, u.lastAt) < float32(5*u.scale) && ev.Buttons == pointer.ButtonPrimary
	u.lastPress, u.lastAt = ev.Time, ev.Position
	u.finishTyping()
	if ev.Buttons.Contain(pointer.ButtonTertiary) || u.space || u.tool == "hand" || u.doc == nil || u.readOnly() {
		u.act = &action{kind: "pan", screen: ev.Position, view: u.view}
		return
	}
	if !ev.Buttons.Contain(pointer.ButtonPrimary) {
		return
	}
	if again && u.tool == "select" {
		u.lastPress = -time.Hour
		u.doubleClick(p)
		return
	}
	shift := ev.Modifiers.Contain(key.ModShift)
	before := u.doc.els
	switch u.tool {
	case "select":
		if f := u.foldAt(p); f != nil {
			var now any = true
			if f.Folded {
				now = nil
			}
			u.commit(replaced(before, f.with(map[string]any{"folded": now}, u.measure)))
			return
		}
		if h := u.handleAt(p); h != nil {
			e := u.selected()[0]
			u.act = &action{kind: h.kind, h: *h, el: e, box: e.bounds(u.measure), before: before}
			return
		}
		if e := u.codeMarkAt(p); e != nil {
			u.openMark(e)
			return
		}
		if hit := u.top(p); hit != nil {
			if shift {
				if u.sel[hit.ID] {
					delete(u.sel, hit.ID)
				} else {
					u.sel[hit.ID] = true
				}
			} else if !u.sel[hit.ID] {
				u.choose(hit.ID)
			}
			if ev.Modifiers.Contain(key.ModAlt) { // drags a copy
				u.doc.els = append(slices.Clone(before), u.copies(withInside(u.sel, before, u.measure), 0)...)
			}
			u.act = &action{kind: "move", start: p, before: before, base: u.doc.els, origin: map[string]pt{}}
			for _, e := range withInside(u.sel, u.doc.els, u.measure) {
				u.act.origin[e.ID] = pt{e.X, e.Y}
			}
		} else if i := u.ghostAt(p); i >= 0 {
			u.takeGhost(i)
			return
		} else if s := u.paleAt(p); s != nil {
			if shift && u.sel[s.ID] {
				delete(u.sel, s.ID)
			} else if shift {
				u.sel[s.ID] = true
			} else {
				u.choose(s.ID)
			}
		} else {
			if !shift {
				u.choose()
			}
			u.act = &action{kind: "marquee", start: p, cur: p, had: maps.Clone(u.sel)}
		}
		u.touch()
		u.poke()
	case "rect", "ellipse", "diamond":
		props := map[string]any{"type": u.tool, "x": p[0], "y": p[1], "w": 0.0, "h": 0.0}
		if u.tool == "rect" {
			props["round"] = u.style["round"]
		}
		u.draft = u.make(props)
		u.act = &action{kind: "box", start: p}
	case "line", "arrow":
		u.draft = u.make(map[string]any{"type": u.tool, "x": p[0], "y": p[1], "points": []any{[]any{0.0, 0.0}, []any{0.0, 0.0}}})
		u.act = &action{kind: "seg", start: p}
	case "pen":
		u.draft = u.make(map[string]any{"type": "pen", "x": p[0], "y": p[1], "fill": "transparent", "points": []any{[]any{0.0, 0.0}}})
		u.act = &action{kind: "pen", start: p, still: u.now, stillAt: ev.Position}
		u.touch()
	case "text", "comment":
		u.startTyping(nil, u.tool, p)
	case "eraser":
		u.act = &action{kind: "erase", before: before}
		u.erase(p)
	}
}

func dist32(a, b f32.Point) float32 { return max(abs32(a.X-b.X), abs32(a.Y-b.Y)) }
func abs32(v float32) float32       { return max(v, -v) }

func (u *ui) erase(p pt) {
	tol := u.px(8)
	hidden := folded(u.doc.els, u.measure)
	next := slices.DeleteFunc(slices.Clone(u.doc.els), func(e *element) bool { return !hidden[e.ID] && e.hit(p[0], p[1], tol, false, u.measure) })
	if len(next) != len(u.doc.els) {
		u.doc.els = next
		u.touch()
	}
}

func (u *ui) drag(ev pointer.Event) {
	a := u.act
	if a == nil {
		return
	}
	if a.kind == "pan" {
		d := ev.Position.Sub(a.screen)
		u.view.x, u.view.y = a.view.x+float64(d.X), a.view.y+float64(d.Y)
		return
	}
	p := u.toBoard(ev.Position)
	shift := ev.Modifiers.Contain(key.ModShift)
	switch a.kind {
	case "move":
		dx, dy := p[0]-a.start[0], p[1]-a.start[1]
		if !a.moved && math.Max(math.Abs(dx), math.Abs(dy)) < u.px(2) { // a click is not a move
			return
		}
		a.moved = true
		next := slices.Clone(a.base)
		for i, e := range next {
			if o, ok := a.origin[e.ID]; ok {
				next[i] = e.at(r1(o[0]+dx), r1(o[1]+dy))
			}
		}
		u.doc.els = routeArrows(next)
	case "marquee":
		a.cur = p
		area := rect4{math.Min(a.start[0], p[0]), math.Min(a.start[1], p[1]), math.Max(a.start[0], p[0]), math.Max(a.start[1], p[1])}
		u.sel = maps.Clone(a.had)
		hidden := folded(u.doc.els, u.measure)
		for _, e := range u.doc.els {
			if !hidden[e.ID] && area.holds(e.bounds(u.measure), 0) {
				u.sel[e.ID] = true
			}
		}
		return // the board itself stays the same
	case "box":
		w, h := p[0]-a.start[0], p[1]-a.start[1]
		if shift {
			m := math.Max(math.Abs(w), math.Abs(h))
			w, h = math.Copysign(m, w), math.Copysign(m, h)
		}
		u.draft = u.draft.sized(math.Min(a.start[0], a.start[0]+w), math.Min(a.start[1], a.start[1]+h), math.Abs(w), math.Abs(h))
	case "seg":
		d := pt{p[0] - a.start[0], p[1] - a.start[1]}
		if shift {
			turn := jsRound(math.Atan2(d[1], d[0])/(math.Pi/12)) * (math.Pi / 12)
			l := math.Hypot(d[0], d[1])
			d = pt{math.Cos(turn) * l, math.Sin(turn) * l}
		}
		u.draft = u.draft.along(a.start[0], a.start[1], [][]float64{{0, 0}, {d[0], d[1]}})
	case "pen":
		u.draft = u.draft.along(u.draft.X, u.draft.Y, append(u.draft.Points, []float64{p[0] - u.draft.X, p[1] - u.draft.Y}))
		if dist32(ev.Position, a.stillAt) > float32(4*u.scale) {
			a.still, a.stillAt = u.now, ev.Position
		}
	case "corner":
		u.doc.els = routeArrows(replaced(a.before, u.resized(a, p, shift)))
	case "point":
		ps := slices.Clone(a.el.Points)
		ps[a.h.i] = []float64{p[0] - a.el.X, p[1] - a.el.Y}
		u.doc.els = replaced(a.before, a.el.along(a.el.X, a.el.Y, ps))
	case "offset":
		u.doc.els = replaced(a.before, a.el.with(map[string]any{"offset": jsRound(dimOffset(a.el, p))}, u.measure))
	case "erase":
		u.erase(p)
	}
	u.touch()
}

// dimOffset is how far the dimension line lies from what it measures when it is dragged to p.
func dimOffset(e *element, p pt) float64 {
	ps := e.points()
	a, b := ps[0], ps[len(ps)-1]
	l := pt{p[0] - e.X - a[0], p[1] - e.Y - a[1]}
	switch e.Axis {
	case "x":
		return l[1]
	case "y":
		return l[0]
	}
	d := or(math.Sqrt(dist2(a, b)), 1)
	return -(b[1]-a[1])/d*l[0] + (b[0]-a[0])/d*l[1]
}

func (u *ui) resized(a *action, p pt, keepRatio bool) *element {
	e, b := a.el, a.box
	ax, ay := b[0], b[1]
	if strings.HasSuffix(a.h.c, "w") {
		ax = b[2]
	}
	if strings.HasPrefix(a.h.c, "n") {
		ay = b[3]
	}
	w0, h0 := or(b[2]-b[0], 1), or(b[3]-b[1], 1)
	w, h := math.Abs(p[0]-ax), math.Abs(p[1]-ay)
	if e.Type == "text" || keepRatio || e.picture() {
		s := math.Max(w/w0, h/h0)
		w, h = w0*s, h0*s
	}
	w, h = math.Max(w, 4), math.Max(h, 4)
	x, y := ax, ay
	if p[0] < ax {
		x = ax - w
	}
	if p[1] < ay {
		y = ay - h
	}
	if e.Type == "text" {
		return e.with(map[string]any{"fontSize": math.Max(8, jsRound(e.FontSize*h/h0)), "x": x, "y": y}, u.measure)
	}
	if e.table() { // its content decides the height and the smallest width
		t := e.with(map[string]any{"w": w}, u.measure)
		if p[0] < ax {
			return t.at(ax-t.W, t.Y)
		}
		return t
	}
	return e.sized(x, y, w, h)
}

// endAction finishes what the mouse was doing.
func (u *ui) endAction() {
	a := u.act
	if a == nil {
		return
	}
	u.act = nil
	if a.kind == "pan" { // nothing was drawn
		return
	}
	u.touch()
	switch a.kind {
	case "move":
		if a.moved || !slices.Equal(a.before, u.doc.els) {
			u.commitFrom(a.before, u.doc.els)
		}
	case "corner", "erase", "offset":
		u.commitFrom(a.before, u.doc.els)
	case "point":
		u.bindEnd(a)
	case "box":
		d := u.draft
		if d.Shape != "" && d.W < 9 { // a click: the usual size
			w, h := 150.0, 80.0
			switch {
			case d.life():
				h = 400
			case d.chart():
				w, h = 420, 280
			case d.Shape == "phone":
				w, h = 320, 600
			case d.Shape == "browser":
				w, h = 900, 540
			case d.phase():
				w, h = 800, 500
			}
			d = d.sized(d.X, d.Y, w, h)
		}
		if d.table() {
			d = d.with(nil, u.measure)
		}
		if u.draft = d; d.W <= 3 && d.H <= 3 {
			u.draft = nil
			return
		}
		u.addDraft(false)
		if d.table() || d.life() || d.chart() || d.frame() {
			u.startTyping(d, "label", pt{})
		}
	case "seg":
		d := u.draft
		end := d.Points[1]
		if math.Hypot(end[0], end[1]) <= u.px(4) {
			u.draft = nil
			return
		}
		u.draft = u.bound(d)
		d = u.addDraft(false)
		if d.Above {
			u.startTyping(d, "label", pt{})
		}
	case "pen":
		u.addDraft(true)
	case "snapped": // the line first, then its shape: Ctrl+Z brings the line back
		shape := u.draft
		u.draft = a.pen
		u.addDraft(true)
		list := slices.Clone(u.doc.els)
		list[indexOf(list, a.pen.ID)] = shape
		u.commit(list)
	}
}

// bound ties a new line to the shapes it starts and ends on.
func (u *ui) bound(d *element) *element {
	end := d.Points[1]
	a, b := shapeAt(u.doc.els, d.X, d.Y, ""), shapeAt(u.doc.els, d.X+end[0], d.Y+end[1], "")
	ra, rb := rowAt(a, d.Y), rowAt(b, d.Y+end[1])
	props := map[string]any{}
	if a != nil {
		if props["from"] = a.ID; ra != nil {
			props["fromRow"] = ra[0]
		}
	}
	if b != nil && (a == nil || b.ID != a.ID || a.life() || ra != nil && rb != nil && ra[0] != rb[0]) {
		if props["to"] = b.ID; rb != nil {
			props["toRow"] = rb[0]
		}
	}
	if props["to"] != nil && a != nil && a.table() && b.table() { // a relation: the end with the primary key is "one"
		one := ra != nil && strings.Contains(ra[2], "PK")
		tail, head := "many", "one"
		if one {
			tail = "one"
			if rb == nil || !strings.Contains(rb[2], "PK") {
				head = "many"
			}
		}
		maps.Copy(props, map[string]any{"elbow": true, "tail": tail, "head": head})
	}
	if a != nil && b != nil && a.life() && b.life() {
		props["above"] = true // a message: its text comes next
	}
	return d.with(props, u.measure)
}

// bindEnd: a line's end dropped on a shape belongs to it, dropped elsewhere it is free.
func (u *ui) bindEnd(a *action) {
	e := u.doc.find(a.el.ID)
	if e == nil || e == a.el {
		return
	}
	next := u.doc.els
	if e.Type != "dim" {
		p := e.Points[a.h.i]
		s := shapeAt(u.doc.els, e.X+p[0], e.Y+p[1], e.ID)
		side, other := "to", e.From
		if a.h.i == 0 {
			side, other = "from", e.To
		}
		props := map[string]any{side: nil, side + "Row": nil}
		if s != nil && (s.ID != other || s.life()) {
			props[side] = s.ID
			if r := rowAt(s, e.Y+p[1]); r != nil {
				props[side+"Row"] = r[0]
			}
		}
		next = replaced(next, e.with(props, u.measure))
	}
	u.commitFrom(a.before, next)
}

// snapPen turns the line into a shape while the button is still down.
func (u *ui) snapPen() {
	if s := recognize(u.draft, u.doc.els); s != nil {
		u.act = &action{kind: "snapped", pen: u.draft}
		u.draft = u.asShape(u.draft, s)
		if next := routeArrows(append(slices.Clone(u.doc.els), u.draft)); len(next) > 0 {
			u.draft = next[len(next)-1]
		}
		u.touch()
	}
}

func (u *ui) doubleClick(p pt) {
	hit := u.top(p)
	if hit == nil { // also inside an empty shape
		tol := u.px(2)
		hidden := folded(u.doc.els, u.measure)
		for i := len(u.doc.els) - 1; i >= 0 && hit == nil; i-- {
			if e := u.doc.els[i]; e.box() && !e.phase() && !hidden[e.ID] && e.hit(p[0], p[1], tol, true, u.measure) {
				hit = e
			}
		}
	}
	switch {
	case hit == nil:
		u.startTyping(nil, "text", p)
	case hit.Shape == "model" && hit.Src != "":
		u.openModel(hit)
	case hit.Type == "text" || hit.Type == "comment":
		u.startTyping(hit, hit.Type, pt{})
	case hit.box() || hit.Type == "arrow":
		u.startTyping(hit, "label", pt{})
	}
}

// ---------- commands ----------

func (u *ui) copies(els []*element, offset float64) []*element {
	ids := map[string]string{}
	for _, e := range els {
		ids[e.ID] = newID()
	}
	var out []*element
	u.sel = map[string]bool{}
	for _, e := range els {
		props := map[string]any{"id": ids[e.ID], "seed": float64(newSeed()), "x": e.X + offset, "y": e.Y + offset, "author": "user"}
		// arrows between copied shapes belong to the copies
		if to := ids[e.From]; to != "" {
			props["from"] = to
		}
		if to := ids[e.To]; to != "" {
			props["to"] = to
		}
		c := e.with(props, u.measure)
		u.sel[c.ID] = true
		out = append(out, c)
	}
	return out
}

func (u *ui) duplicate(els []*element) {
	if len(els) > 0 {
		u.commit(append(slices.Clone(u.doc.els), u.copies(els, 20)...))
	}
}

func (u *ui) command(c string) {
	if u.doc == nil || u.readOnly() && !strings.HasPrefix(c, "zoom") && c != "fit" && c != "side" {
		return
	}
	u.finishTyping()
	cx, cy := float64(u.middle()), float64(u.size.Y)/2
	split := func() (chosen, rest []*element) {
		for _, e := range u.doc.els {
			if u.sel[e.ID] {
				chosen = append(chosen, e)
			} else {
				rest = append(rest, e)
			}
		}
		return
	}
	switch c {
	case "undo", "redo":
		if u.act != nil {
			return
		}
		if c == "undo" && u.doc.undoStep() || c == "redo" && u.doc.redoStep() {
			u.drew()
			u.changed(nil)
			u.poke()
		}
	case "zoomIn":
		u.zoomAt(cx, cy, 1.2)
	case "zoomOut":
		u.zoomAt(cx, cy, 1/1.2)
	case "zoomReset":
		u.zoomAt(cx, cy, u.scale/u.view.z)
	case "fit":
		u.fit()
	case "side":
		u.toggleSide()
	case "export":
		if u.exporting = !u.exporting && len(u.doc.els) > 0; len(u.doc.els) == 0 {
			u.say(tr("The board is empty: there is nothing to export"))
		}
		u.again = true
	case "ask":
		u.openAsk(&asking{ids: u.selectedIDs()})
	case "code":
		if ids := u.selectedIDs(); len(ids) == 1 {
			u.openLinked(ids[0])
		}
	case "delete":
		if items := u.picked(); len(items) > 0 { // a changed element and its suggestion share an id: the suggestion goes first
			u.decide(false, items)
			return
		}
		gone := map[string]bool{}
		for _, e := range withInside(u.sel, u.doc.els, u.measure) {
			gone[e.ID] = true
		}
		u.commit(without(u.doc.els, gone))
	case "duplicate":
		u.duplicate(withInside(u.sel, u.doc.els, u.measure))
	case "front":
		chosen, rest := split()
		u.commit(append(rest, chosen...))
	case "back":
		chosen, rest := split()
		u.commit(append(chosen, rest...))
	case "shape":
		had := map[string]bool{}
		for _, e := range u.doc.els {
			had[e.ID] = true
		}
		next := convert(u.doc.els, u.sel, u.asShape, u.measure)
		if next == nil {
			u.say(tr("No shape was recognised: it must be a closed line (box, circle, triangle), a straight line or an arrow"))
			return
		}
		u.commit(next)
		var ids []string
		for _, e := range next {
			if !had[e.ID] {
				ids = append(ids, e.ID)
			}
		}
		u.choose(ids...)
	case "all":
		u.setTool("select")
		for _, e := range u.doc.els {
			u.sel[e.ID] = true
		}
	case "copy", "cut":
		els := withInside(u.sel, u.doc.els, u.measure)
		if len(els) == 0 {
			return
		}
		u.clip = els
		var words []string
		for _, e := range els {
			if s := or(e.Label, e.text()); s != "" {
				words = append(words, s)
			}
		}
		text := or(strings.Join(words, "\n"), tr("Sketchback"))
		go writeClipboard(text) // so that pasting takes this and not an older screenshot
		if c == "cut" {
			u.command("delete")
		}
	case "paste":
		u.paste()
	case "escape":
		u.choose()
		u.setTool("select")
	}
}

func (u *ui) setStyle(prop string, value any) {
	_, fixed := base[prop]
	sel := u.selected()
	if !fixed || len(sel) == 0 {
		u.style[prop] = value
	}
	if len(sel) > 0 {
		var now []*element
		for _, e := range sel {
			set := map[string]any{prop: value}
			if fixed && value == base[prop] {
				set[prop] = nil
			}
			if prop == "elbow" {
				set["via"], set["bend"] = nil, nil
				if ps := e.data()["points"]; ps != nil { // from elbow to straight: drop the points between
					list := ps.([]any)
					set["points"], set["curve"] = []any{list[0], list[len(list)-1]}, nil
				}
			}
			now = append(now, e.with(set, u.measure))
		}
		u.commit(replaced(u.doc.els, now...))
	}
	u.touch()
}

func (u *ui) nudge(name key.Name, step float64) {
	d := map[key.Name]pt{key.NameLeftArrow: {-step, 0}, key.NameRightArrow: {step, 0}, key.NameUpArrow: {0, -step}, key.NameDownArrow: {0, step}}[name]
	var now []*element
	for _, e := range withInside(u.sel, u.doc.els, u.measure) {
		now = append(now, e.at(e.X+d[0], e.Y+d[1]))
	}
	if len(now) > 0 {
		u.commit(replaced(u.doc.els, now...))
	}
}

// ---------- events ----------

func (u *ui) filters() []event.Filter {
	all := pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20}
	fs := []event.Filter{pointer.Filter{Target: u, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel | pointer.Move | pointer.Leave | pointer.Scroll, ScrollX: all, ScrollY: all}}
	if u.typing != nil || u.turning != nil || u.keysTaken {
		return fs
	}
	on := func(required, optional key.Modifiers, names ...key.Name) {
		for _, n := range names {
			fs = append(fs, key.Filter{Name: n, Required: required, Optional: optional})
		}
	}
	on(key.ModShortcut, key.ModShift, "Z", "Y", "A", "D", "C", "X", "V", "B", "0", "=", "+", "-")
	if len(u.ghosts) > 0 {
		on(0, 0, key.NameTab)
	}
	if u.play != nil {
		on(0, 0, key.NamePageUp, key.NamePageDown)
	}
	on(0, key.ModShift, "1", "!", key.NameLeftArrow, key.NameRightArrow, key.NameUpArrow, key.NameDownArrow, key.NameSpace)
	on(0, 0, key.NameDeleteForward, key.NameDeleteBackward, key.NameEscape, key.NameReturn, key.NameEnter)
	for _, t := range tools {
		if on(0, 0, key.Name(t.key)); t.num != "" && t.num != "1" {
			on(0, 0, key.Name(t.num))
		}
	}
	return fs
}

func (u *ui) keyDown(ev key.Event) {
	if u.tourKey(ev) {
		return
	}
	if ev.Name == key.NameSpace {
		u.space = ev.State == key.Press
		return
	}
	if ev.State != key.Press || u.doc == nil {
		return
	}
	if ev.Name == key.NameEscape && u.escapeCard() || u.dev != nil && !(ev.Name == "B" && ev.Modifiers.Contain(key.ModShortcut)) || u.ghostKey(ev) || u.area != nil && u.areaKey(ev) {
		return
	}
	shift := ev.Modifiers.Contain(key.ModShift)
	if ev.Modifiers.Contain(key.ModShortcut) {
		c := map[key.Name]string{"Z": "undo", "Y": "redo", "A": "all", "D": "duplicate", "C": "copy", "X": "cut", "V": "paste", "B": "side", "0": "zoomReset", "=": "zoomIn", "+": "zoomIn", "-": "zoomOut"}[ev.Name]
		if c == "undo" && shift {
			c = "redo"
		}
		u.command(c)
		return
	}
	if u.readOnly() && ev.Name != "1" && ev.Name != "!" {
		return
	}
	switch ev.Name {
	case "1", "!":
		if shift || ev.Name == "!" {
			u.fit()
		} else {
			u.setTool("select")
		}
		return
	case key.NameLeftArrow, key.NameRightArrow, key.NameUpArrow, key.NameDownArrow:
		step := 1.0
		if shift {
			step = 10
		}
		u.nudge(ev.Name, step)
		return
	case key.NameDeleteForward, key.NameDeleteBackward:
		if len(u.sel) > 0 {
			u.command("delete")
		}
		return
	case key.NameEscape:
		u.command("escape")
		return
	case key.NameReturn, key.NameEnter:
		u.decide(true, nil)
		return
	}
	for _, t := range tools {
		if string(ev.Name) == t.key || string(ev.Name) == t.num {
			u.setTool(t.id)
			return
		}
	}
}

// input takes the events of the board; it lies below everything else in the window.
func (u *ui) input(gtx layout.Context) {
	area := clip.Rect(image.Rectangle{Max: gtx.Constraints.Max}).Push(gtx.Ops)
	event.Op(gtx.Ops, u)
	u.cursor().Add(gtx.Ops)
	area.Pop()
	u.now = gtx.Now
	for {
		ev, ok := gtx.Event(u.filters()...)
		if !ok {
			break
		}
		switch ev := ev.(type) {
		case pointer.Event:
			u.mouse, u.over = ev.Position, ev.Kind != pointer.Leave && ev.Kind != pointer.Cancel
			switch ev.Kind {
			case pointer.Press:
				gtx.Execute(key.FocusCmd{}) // a button clicked before must not take the space key
				if u.act == nil {
					u.press(ev)
				}
			case pointer.Drag:
				u.drag(ev)
			case pointer.Release, pointer.Cancel:
				if u.act != nil && u.act.kind != "pan" && ev.Kind == pointer.Release {
					u.drag(ev)
				}
				if a := u.act; u.brainOn && a != nil && a.kind == "pan" && ev.Kind == pointer.Release && dist32(ev.Position, a.screen) < float32(4*u.scale) {
					u.endAction()
					u.clickBrain(ev.Position)
				}
				u.endAction()
			case pointer.Scroll:
				if ev.Modifiers.Contain(key.ModShortcut) {
					u.zoomAt(float64(ev.Position.X), float64(ev.Position.Y), math.Exp(-float64(ev.Scroll.Y)*0.0015))
				} else {
					u.view.x -= float64(ev.Scroll.X)
					u.view.y -= float64(ev.Scroll.Y)
				}
			}
		case key.Event:
			u.keyDown(ev)
		}
	}
	u.rested()
	if a := u.act; a != nil && a.kind == "pen" {
		if due := a.still.Add(holdStill); !u.now.Before(due) {
			a.still = u.now.Add(time.Hour) // asked once per rest
			u.snapPen()
		} else if due.Sub(u.now) < time.Second {
			gtx.Execute(op.InvalidateCmd{At: due})
		}
	}
}

func (u *ui) cursor() pointer.Cursor {
	if u.act != nil && u.act.kind == "pan" {
		return pointer.CursorGrabbing
	}
	if u.brainOn && u.over && u.brainAt(u.mouse) != nil {
		return pointer.CursorPointer
	}
	if u.space || u.tool == "hand" || u.readOnly() {
		return pointer.CursorGrab
	}
	switch u.tool {
	case "text":
		return pointer.CursorText
	case "select":
		if !u.over || u.doc == nil || u.act != nil && u.act.kind == "marquee" {
			return pointer.CursorDefault
		}
		p := u.toBoard(u.mouse)
		if h := u.handleAt(p); h != nil {
			switch {
			case h.kind == "point":
				return pointer.CursorPointer
			case h.kind == "offset":
				return pointer.CursorAllScroll
			case h.c == "nw" || h.c == "se":
				return pointer.CursorNorthWestSouthEastResize
			}
			return pointer.CursorNorthEastSouthWestResize
		}
		if u.foldAt(p) != nil || u.codeMarkAt(p) != nil {
			return pointer.CursorPointer
		}
		if u.top(p) != nil {
			return pointer.CursorAllScroll
		}
		if u.paleAt(p) != nil || u.ghostAt(p) >= 0 {
			return pointer.CursorPointer
		}
		return pointer.CursorDefault
	}
	return pointer.CursorCrosshair
}

// overlay draws the selection, its handles and the marquee over the board.
func (u *ui) overlay(gtx layout.Context) {
	at := func(x, y float64) image.Point {
		return image.Pt(int(math.Round(x*u.view.z+u.view.x)), int(math.Round(y*u.view.z+u.view.y)))
	}
	accent := hex("#5b5bd6")
	line := max(1, gtx.Dp(1))
	frame := func(r image.Rectangle) {
		r = r.Canon()
		for _, s := range []image.Rectangle{{r.Min, image.Pt(r.Max.X, r.Min.Y+line)}, {image.Pt(r.Min.X, r.Max.Y-line), r.Max},
			{r.Min, image.Pt(r.Min.X+line, r.Max.Y)}, {image.Pt(r.Max.X-line, r.Min.Y), r.Max}} {
			paint.FillShape(gtx.Ops, accent, clip.Rect(s).Op())
		}
	}
	if u.typing == nil {
		pad := gtx.Dp(4)
		for _, e := range u.selected() {
			b := e.bounds(u.measure)
			frame(image.Rectangle{Min: at(b[0], b[1]), Max: at(b[2], b[3])}.Inset(-pad))
		}
		for _, e := range u.pale() {
			if u.sel[e.ID] {
				frame(u.onScreen(e.bounds(u.measure)).Inset(-pad))
			}
		}
	}
	u.pencilMarks(gtx)
	for _, e := range append(slices.Clone(u.doc.els), u.pale()...) {
		if u.lit[e.ID] {
			r := u.onScreen(e.bounds(u.measure)).Inset(-gtx.Dp(8))
			soft := purple
			soft.A = 30
			fill(gtx, r, 8, soft)
			outlined(gtx, r, 8, 2, purple)
		}
	}
	for _, h := range u.handles() {
		c, s := at(h.p[0], h.p[1]), gtx.Dp(4)
		r := image.Rect(c.X-s, c.Y-s, c.X+s, c.Y+s)
		paint.FillShape(gtx.Ops, hex("#ffffff"), clip.Rect(r).Op())
		frame(r)
	}
	if a := u.act; a != nil && a.kind == "marquee" {
		r := image.Rectangle{Min: at(a.start[0], a.start[1]), Max: at(a.cur[0], a.cur[1])}.Canon()
		c := accent
		c.A = 20
		paint.FillShape(gtx.Ops, c, clip.Rect(r).Op())
		frame(r)
	}
}
