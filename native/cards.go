package main

// cards.go: the parts that the chat panel and the cards are made of: columns of text, buttons, boxes and text fields.

import (
	"image"
	"image/color"
	"math"
	"strings"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
)

const chatWidth = 360

var (
	green  = hex(workspaceConfirmed)
	purple = hex(workspaceAccent)
	blue   = hex("#1971c2")
)

const muted = "#868e96"

var color0 color.NRGBA

// right is the width of the panels at the right, in pixels; middle the centre of what is left for the board.
func (u *ui) right() float64 {
	if u.brainOn {
		return u.brainInspectorWidth()
	}
	return u.paneWidth() + u.timeWidth()
}

// room is the width that is left for the board, less a margin.
func (u *ui) room() int { return u.size.X - int(u.side()+u.right()+24*u.scale) }

func (u *ui) middle() int { return int(u.side()+float64(u.size.X)-u.right()) / 2 }

// fitTo shows these elements between the panels.
func (u *ui) fitTo(els []*element) {
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, e := range els {
		b := e.bounds(u.measure)
		x0, y0, x1, y1 = math.Min(x0, b[0]), math.Min(y0, b[1]), math.Max(x1, b[2]), math.Max(y1, b[3])
	}
	if x1 >= x0 {
		u.fitArea(x0-40, y0-40, x1+40, y1+40, 60*u.scale, 80*u.scale)
	}
}

func (u *ui) fitArea(x0, y0, x1, y1, top, bottom float64) {
	top += float64(u.ceiling())
	w, h := math.Max(50, float64(u.size.X)-u.side()-u.right()), math.Max(50, float64(u.size.Y)-top-bottom)
	z := math.Min(u.scale, math.Min(w/(x1-x0), h/(y1-y0)))
	u.view = view{u.side() + (w-(x1-x0)*z)/2 - x0*z, top + (h-(y1-y0)*z)/2 - y0*z, z}
	u.again = true
}

// reveal brings elements that are out of sight into view, without zooming.
func (u *ui) reveal(ids []string) {
	r := image.Rectangle{}
	for _, e := range u.doc.els {
		for _, id := range ids {
			if e.ID == id {
				r = r.Union(u.onScreen(e.bounds(u.measure)))
			}
		}
	}
	cards := 380 * u.scale
	if u.area != nil {
		cards = 20 * u.scale
	}
	space := image.Rect(int(u.side()+20*u.scale), u.ceiling()+int(60*u.scale), u.size.X-int(u.right()+cards), u.size.Y-int(60*u.scale))
	if r.Empty() || r.In(space) {
		return
	}
	u.view.x += float64(space.Min.X+space.Max.X-r.Min.X-r.Max.X) / 2
	u.view.y += float64(space.Min.Y+space.Max.Y-r.Min.Y-r.Max.Y) / 2
	u.again = true
}

func (u *ui) onScreen(b rect4) image.Rectangle {
	at := func(x, y float64) image.Point {
		return image.Pt(int(math.Round(x*u.view.z+u.view.x)), int(math.Round(y*u.view.z+u.view.y)))
	}
	return image.Rectangle{Min: at(b[0], b[1]), Max: at(b[2], b[3])}
}

// light marks elements on the board while the mouse is over what a card says about them.
func (u *ui) light(ids ...string) {
	for _, id := range ids {
		u.litNext[id] = true
	}
}

func fill(gtx layout.Context, r image.Rectangle, radius unit.Dp, c color.NRGBA) {
	paint.FillShape(gtx.Ops, c, clip.UniformRRect(r, gtx.Dp(radius)).Op(gtx.Ops))
}

func at(gtx layout.Context, x, y int, f func()) {
	defer op.Offset(image.Pt(x, y)).Push(gtx.Ops).Pop()
	f()
}

// dashedFrame draws the part of the frame that is in the window.
func (u *ui) dashedFrame(gtx layout.Context, r image.Rectangle, c string) {
	win := image.Rectangle{Max: u.size}
	if !r.Overlaps(win) {
		return
	}
	var p clip.Path
	p.Begin(gtx.Ops)
	t, dash, gap := float32(gtx.Dp(1)), float32(gtx.Dp(6)), float32(gtx.Dp(4))
	bar := func(x, y, w, h float32) {
		p.MoveTo(f32.Pt(x, y))
		p.LineTo(f32.Pt(x+w, y))
		p.LineTo(f32.Pt(x+w, y+h))
		p.LineTo(f32.Pt(x, y+h))
		p.Close()
	}
	x0, x1, y0, y1 := float32(r.Min.X), float32(r.Max.X), float32(r.Min.Y), float32(r.Max.Y)
	for x := max(x0, 0); x < min(x1, float32(win.Max.X)); x += dash + gap {
		w := min(dash, x1-x)
		bar(x, y0, w, t)
		bar(x, y1-t, w, t)
	}
	for y := max(y0, 0); y < min(y1, float32(win.Max.Y)); y += dash + gap {
		h := min(dash, y1-y)
		bar(x0, y, t, h)
		bar(x1-t, y, t, h)
	}
	paint.FillShape(gtx.Ops, hex(c), clip.Outline{Path: p.End()}.Op())
}

// ---------- text ----------

func (u *ui) write(gtx layout.Context, s string, size unit.Sp, f font.Font, c string, lines int) layout.Dimensions {
	m := op.Record(gtx.Ops)
	paint.ColorOp{Color: hex(c)}.Add(gtx.Ops)
	return widget.Label{MaxLines: lines}.Layout(gtx, u.labels, f, size, s, m.Stop())
}

// para is text over as many lines as it needs.
func (u *ui) para(gtx layout.Context, s string, size unit.Sp, w font.Weight, c string) layout.Dimensions {
	return u.write(gtx, s, size, font.Font{Typeface: "Segoe UI", Weight: w}, c, 0)
}

type span struct {
	s          string
	bold, code bool
}

// spans splits **bold** and `code`; both stay within a line.
func spans(s string) (out []span) {
	for s != "" {
		best, end, mark := len(s), 0, ""
		for _, m := range []string{"**", "`"} {
			if i := strings.Index(s, m); i >= 0 && i < best {
				if k := strings.Index(s[i+len(m):], m); k > 0 && !strings.Contains(s[i+len(m):i+len(m)+k], "\n") {
					best, end, mark = i, i+len(m)+k, m
				}
			}
		}
		if best > 0 {
			out = append(out, span{s: s[:best]})
		}
		if mark == "" {
			return
		}
		out = append(out, span{s: s[best+len(mark) : end], bold: mark == "**", code: mark == "`"})
		s = s[end+len(mark):]
	}
	return
}

// rich is para with **bold** and `code`.
func (u *ui) rich(gtx layout.Context, s string, size unit.Sp, c string) layout.Dimensions {
	parts := spans(s)
	if len(parts) == 0 || len(parts) == 1 && !parts[0].bold && !parts[0].code {
		return u.para(gtx, s, size, font.Normal, c)
	}
	gtx.Constraints.Min = image.Point{}
	width := gtx.Constraints.Max.X
	space := gtx.Sp(size) / 4
	x, y, row, widest := 0, 0, gtx.Sp(size)*4/3, 0
	m := op.Record(gtx.Ops)
	d := u.write(gtx, "x", size, font.Font{Typeface: "Segoe UI"}, c, 1)
	m.Stop()
	above := d.Size.Y - d.Baseline // code stands on the same line as the words
	for _, p := range parts {
		for i, l := range strings.Split(p.s, "\n") {
			if i > 0 {
				x, y = 0, y+row
			}
			for k, w := range strings.Split(l, " ") {
				if k > 0 {
					x += space
				}
				if w == "" {
					continue
				}
				f, sz := font.Font{Typeface: "Segoe UI"}, size
				if p.bold {
					f.Weight = font.SemiBold
				}
				if p.code {
					f.Typeface, sz = "Consolas", size-1
				}
				m := op.Record(gtx.Ops)
				d := u.write(gtx, w, sz, f, c, 0)
				body := m.Stop()
				if x > 0 && x+d.Size.X > width {
					x, y = 0, y+row
				}
				at(gtx, x, y+above-(d.Size.Y-d.Baseline), func() {
					if p.code {
						fill(gtx, image.Rect(-gtx.Dp(1), 0, d.Size.X+gtx.Dp(1), d.Size.Y), 3, hex("#f1f1f5"))
					}
					body.Add(gtx.Ops)
				})
				if d.Size.Y > row*3/2 { // a word longer than the line
					y += d.Size.Y - row
				}
				x += d.Size.X
				widest = max(widest, x)
			}
		}
	}
	return layout.Dimensions{Size: image.Pt(min(widest, width), y+row)}
}

// ---------- buttons ----------

type pill struct {
	id, text, hint string
	back           color.NRGBA // none: a quiet button
	ink            string
	plain          bool // no border
	off            bool
	on             bool // chosen
}

// pills lays out buttons one after another, on more lines if needed; it tells which one was clicked, or -1.
func (u *ui) pills(gtx layout.Context, ps []pill) (int, layout.Dimensions) {
	hit, gap, h := -1, gtx.Dp(6), gtx.Dp(28)
	x, y, widest, width := 0, 0, 0, gtx.Constraints.Max.X
	for i, p := range ps {
		ink := or(p.ink, "#1e1e1e")
		over := hover
		if p.back.A > 0 {
			ink, over = or(p.ink, "#ffffff"), p.back
		}
		back := p.back
		if p.on {
			back, ink = chosen, workspaceAccent
		}
		if p.off {
			ink = "#ced4da"
		}
		free := gtx
		free.Constraints = layout.Constraints{Max: image.Pt(width-gtx.Dp(12), h)}
		m := op.Record(gtx.Ops)
		d := u.write(free, p.text, 12.5, font.Font{Typeface: "Segoe UI", Weight: font.SemiBold}, ink, 1)
		body := m.Stop()
		size := image.Pt(max(h, d.Size.X+gtx.Dp(20)), h)
		if size.X > width {
			size.X = width
		}
		if x > 0 && x+size.X > width {
			x, y = 0, y+h+gap
		}
		at(gtx, x, y, func() {
			on, _ := u.button(gtx, p.id, p.hint, size, back, over, func(gtx layout.Context) layout.Dimensions {
				if back.A == 0 && !p.plain {
					outlined(gtx, image.Rectangle{Max: size}, 6, 1, hex("#dee2e6"))
				}
				at(gtx, (size.X-d.Size.X)/2, (size.Y-d.Size.Y)/2, func() { body.Add(gtx.Ops) })
				return layout.Dimensions{Size: size}
			})
			if on && !p.off {
				hit = i
			}
		})
		x += size.X + gap
		widest = max(widest, x-gap)
	}
	return hit, layout.Dimensions{Size: image.Pt(widest, y+h)}
}

// ---------- columns ----------

// column places one thing below the other.
type column struct {
	u    *ui
	gtx  layout.Context
	w, y int
}

func (c *column) gap(d unit.Dp) { c.y += c.gtx.Dp(d) }

func (c *column) item(w layout.Widget) {
	gtx := c.gtx
	gtx.Constraints = layout.Constraints{Max: image.Pt(c.w, 1<<20)}
	at(gtx, 0, c.y, func() { c.y += w(gtx).Size.Y })
}

func (c *column) text(s string, size unit.Sp, w font.Weight, ink string) {
	c.item(func(gtx layout.Context) layout.Dimensions { return c.u.para(gtx, s, size, w, ink) })
	c.gap(4)
}

func (c *column) title(s, ink string) {
	c.gap(6)
	c.item(func(gtx layout.Context) layout.Dimensions { return c.u.para(gtx, s, 11.5, font.SemiBold, ink) })
	c.gap(3)
}

func (c *column) rich(s string, size unit.Sp, ink string) {
	c.item(func(gtx layout.Context) layout.Dimensions { return c.u.rich(gtx, s, size, ink) })
	c.gap(4)
}

func (c *column) pills(ps ...pill) (hit int) {
	c.item(func(gtx layout.Context) (d layout.Dimensions) {
		hit, d = c.u.pills(gtx, ps)
		return d
	})
	c.gap(4)
	return hit
}

// box puts a coloured background behind a part of the column.
func (c *column) box(back color.NRGBA, border string, pad unit.Dp, f func(*column)) {
	c.item(func(gtx layout.Context) layout.Dimensions {
		p := gtx.Dp(pad)
		m := op.Record(gtx.Ops)
		in := &column{u: c.u, gtx: gtx, w: c.w - 2*p, y: p}
		o := op.Offset(image.Pt(p, 0)).Push(gtx.Ops)
		f(in)
		o.Pop()
		body := m.Stop()
		size := image.Pt(c.w, in.y+p)
		if fill(gtx, image.Rectangle{Max: size}, 8, back); border != "" {
			outlined(gtx, image.Rectangle{Max: size}, 8, 1, hex(border))
		}
		body.Add(gtx.Ops)
		return layout.Dimensions{Size: size}
	})
	c.gap(6)
}

// head is the title of a card with × at its end.
func (c *column) head(s, ink, id string) (closed bool) {
	n := c.gtx.Dp(26)
	c.item(func(gtx layout.Context) layout.Dimensions {
		in := gtx
		in.Constraints.Max.X = c.w - n
		at(gtx, 0, gtx.Dp(3), func() { c.u.label(in, s, 14, font.SemiBold, ink) })
		at(gtx, c.w-n, 0, func() { closed = c.u.symbol(gtx, id, "×", tr("Close"), n) })
		return layout.Dimensions{Size: image.Pt(c.w, n)}
	})
	c.gap(4)
	return
}

// symbol is a small square button with one letter.
func (u *ui) symbol(gtx layout.Context, id, s, hint string, n int) bool {
	hit, _ := u.button(gtx, id, hint, image.Pt(n, n), color.NRGBA{}, hover, func(gtx layout.Context) layout.Dimensions {
		return centered(gtx, func(gtx layout.Context) layout.Dimensions { return u.label(gtx, s, 14, font.Normal, "#495057") })
	})
	return hit
}

func (u *ui) listOf(id string) *widget.List {
	l := u.scrolls[id]
	if l == nil {
		l = &widget.List{List: layout.List{Axis: layout.Vertical}}
		u.scrolls[id] = l
	}
	return l
}

// scrolled is a column that scrolls when it is higher than its place.
func (u *ui) scrolled(gtx layout.Context, id string, f func(*column)) layout.Dimensions {
	l := u.listOf(id)
	pad := gtx.Dp(8)
	return l.Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
		c := &column{u: u, gtx: gtx, w: gtx.Constraints.Max.X - 2*pad, y: gtx.Dp(4)}
		at(gtx, pad, 0, func() { f(c) })
		return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, c.y+gtx.Dp(4))}
	})
}

// ---------- text fields ----------

func (u *ui) editor(id string) *widget.Editor {
	e := u.editors[id]
	if e == nil {
		e = &widget.Editor{Submit: true}
		u.editors[id] = e
	}
	return e
}

// writing tells whether a text field of a panel has the keys.
func (u *ui) writing(gtx layout.Context) bool {
	for _, e := range u.editors {
		if gtx.Focused(e) {
			return true
		}
	}
	if u.area != nil {
		for _, t := range u.area.tabs {
			if t.sheet != nil && gtx.Focused(t.sheet) || t.draft != nil && gtx.Focused(t.draft) {
				return true
			}
		}
	}
	return false
}

// field lays out a text field that grows with its text; true when Enter was pressed (Shift + Enter: a new line).
func (u *ui) field(gtx layout.Context, id, hint string, lines int) (sent bool, d layout.Dimensions) {
	e := u.editor(id)
	if u.focusField == id {
		if gtx.Execute(key.FocusCmd{Tag: e}); gtx.Focused(e) {
			u.focusField = ""
		} else {
			u.again = true
		}
	}
	for {
		ev, ok := e.Update(gtx)
		if !ok {
			break
		}
		if _, yes := ev.(widget.SubmitEvent); yes {
			sent = true
		}
	}
	for {
		if _, ok := gtx.Event(key.Filter{Focus: e, Name: key.NameEscape}); !ok {
			break
		}
		gtx.Execute(key.FocusCmd{})
	}
	const size = 13
	pad, w := gtx.Dp(7), gtx.Constraints.Max.X
	line := gtx.Sp(size) * 4 / 3
	in := gtx
	in.Constraints = layout.Constraints{Min: image.Pt(w-2*pad, lines*line), Max: image.Pt(w-2*pad, 9*line)}
	m := op.Record(gtx.Ops)
	if e.Len() == 0 {
		free := in
		free.Constraints.Min = image.Point{}
		u.write(free, hint, size, font.Font{Typeface: "Segoe UI"}, "#adb5bd", lines) // what does not fit is cut with …
	}
	ink := func(c string, a uint8) op.CallOp {
		m := op.Record(gtx.Ops)
		n := hex(c)
		n.A = a
		paint.ColorOp{Color: n}.Add(gtx.Ops)
		return m.Stop()
	}
	d = e.Layout(in, u.labels, font.Font{Typeface: "Segoe UI"}, size, ink("#1e1e1e", 255), ink("#5b5bd6", 60))
	body := m.Stop()
	d.Size = d.Size.Add(image.Pt(2*pad, 2*pad))
	r := image.Rectangle{Max: d.Size}
	fill(gtx, r, 7, hex("#ffffff"))
	if border := "#dee2e6"; gtx.Focused(e) {
		outlined(gtx, r, 7, 1, hex(workspaceAccent))
	} else {
		outlined(gtx, r, 7, 1, hex(border))
	}
	at(gtx, pad, pad, func() { body.Add(gtx.Ops) })
	return sent, d
}

func (c *column) field(id, hint string, lines int) (sent bool) {
	c.item(func(gtx layout.Context) (d layout.Dimensions) {
		sent, d = c.u.field(gtx, id, hint, lines)
		return d
	})
	c.gap(6)
	return
}

func unitSp(n int) unit.Sp { return unit.Sp(n) }
