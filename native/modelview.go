package main

// modelview.go: the window to turn a 3D model: drag to turn, wheel to come closer, ready-made angles; the chosen angle is
// kept on the board.

import (
	"image"
	"image/color"
	"math"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
)

const quickTriangles = 20000 // at most this many while turning

type turning struct {
	e       *element
	m       *mesh
	view    []float64
	zoom    float64
	from    [2]float32
	down    bool
	img     paint.ImageOp
	drawn   [5]float64 // what img shows: view, zoom, width, step
	hasDraw bool
}

func (u *ui) openModel(e *element) {
	m := u.models[e.Src]
	if m == nil {
		u.say(tr("The model is not loaded yet"))
		return
	}
	v := e.View
	if len(v) < 2 {
		v = defaultView
	}
	u.turning = &turning{e: e, m: m, view: []float64{v[0], v[1]}, zoom: 1}
	u.touch()
}

func (t *turning) event(ev pointer.Event) {
	switch ev.Kind {
	case pointer.Press:
		t.down, t.from = true, [2]float32{ev.Position.X, ev.Position.Y}
	case pointer.Drag:
		t.view[0] = math.Mod(t.view[0]-float64(ev.Position.X-t.from[0])*0.5+360, 360)
		t.view[1] = math.Max(-90, math.Min(90, t.view[1]+float64(ev.Position.Y-t.from[1])*0.5))
		t.from = [2]float32{ev.Position.X, ev.Position.Y}
	case pointer.Release, pointer.Cancel:
		t.down = false
	case pointer.Scroll:
		t.zoom = math.Max(0.3, math.Min(8, t.zoom*math.Pow(1.15, -float64(ev.Scroll.Y)/120)))
	}
}

func (u *ui) layoutModel(gtx layout.Context) {
	t := u.turning
	if t == nil {
		return
	}
	done := false
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: t, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel | pointer.Scroll, ScrollY: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20}},
			key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if p, ok := ev.(pointer.Event); ok {
			t.event(p)
		} else if k, ok := ev.(key.Event); ok && k.State == key.Press {
			done = true
		}
	}
	shade := clip.Rect(image.Rectangle{Max: u.size}).Push(gtx.Ops)
	paint.Fill(gtx.Ops, color.NRGBA{A: 90})
	event.Op(gtx.Ops, &t.down)
	pointer.CursorDefault.Add(gtx.Ops)
	shade.Pop()
	w := min(gtx.Dp(720), u.size.X-gtx.Dp(60))
	h := min(gtx.Dp(480), u.size.Y-gtx.Dp(160))
	if w < 80 || h < 80 {
		return
	}
	u.island(gtx, &u.tags[3], func(s image.Point) image.Point { return image.Pt((u.size.X-s.X)/2, (u.size.Y-s.Y)/2) }, func(gtx layout.Context) layout.Dimensions {
		top := gtx.Dp(34)
		title := t.e.Label
		if s := t.e.Size; len(s) == 3 {
			title += "  ·  " + decimal(s[0]) + " × " + decimal(s[1]) + " × " + decimal(s[2]) + " mm"
		}
		o := op.Offset(image.Pt(gtx.Dp(10), gtx.Dp(7))).Push(gtx.Ops)
		lg := gtx
		lg.Constraints = layout.Constraints{Max: image.Pt(w-gtx.Dp(60), top)}
		u.label(lg, title, 14, font.SemiBold, "#1e1e1e")
		o.Pop()
		o = op.Offset(image.Pt(w-gtx.Dp(32), gtx.Dp(2))).Push(gtx.Ops)
		if hit, _ := u.button(gtx, "model:close", "", image.Pt(gtx.Dp(28), gtx.Dp(28)), color.NRGBA{}, hover, func(gtx layout.Context) layout.Dimensions {
			return centered(gtx, func(gtx layout.Context) layout.Dimensions { return u.label(gtx, "×", 18, font.Normal, "#495057") })
		}); hit {
			done = true
		}
		o.Pop()

		o = op.Offset(image.Pt(0, top)).Push(gtx.Ops)
		step := 1
		if t.down {
			step = max(1, (len(t.m.flat)+quickTriangles-1)/quickTriangles)
		}
		if now := [5]float64{t.view[0], t.view[1], t.zoom, float64(w), float64(step)}; !t.hasDraw || now != t.drawn {
			t.img, t.drawn, t.hasDraw = paint.NewImageOp(t.m.render(t.view, w, h, step, t.zoom)), now, true
		}
		area := clip.Rect(image.Rect(0, 0, w, h)).Push(gtx.Ops)
		paint.Fill(gtx.Ops, hex("#f8f9fa"))
		t.img.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
		event.Op(gtx.Ops, t)
		pointer.CursorGrab.Add(gtx.Ops)
		area.Pop()
		o.Pop()

		x, y := gtx.Dp(6), top+h+gtx.Dp(8)
		for _, b := range []struct {
			text string
			view []float64
		}{{tr("Front"), []float64{0, 0}}, {tr("Side"), []float64{90, 0}}, {tr("Top"), []float64{0, 90}}, {tr("Isometric"), defaultView}, {tr("Put it on the board at this angle"), nil}} {
			size, back, ink := image.Pt(gtx.Dp(76), gtx.Dp(30)), quiet, "#1e1e1e"
			at := x
			if b.view == nil {
				size.X, back, ink = gtx.Dp(170), hex("#5b5bd6"), "#ffffff"
				at = w - size.X - gtx.Dp(6)
			}
			o := op.Offset(image.Pt(at, y)).Push(gtx.Ops)
			hit, _ := u.button(gtx, "model:"+b.text, "", size, back, back, func(gtx layout.Context) layout.Dimensions {
				return centered(gtx, func(gtx layout.Context) layout.Dimensions { return u.label(gtx, b.text, 13, font.Normal, ink) })
			})
			o.Pop()
			x += size.X + gtx.Dp(6)
			switch {
			case hit && b.view != nil:
				t.view, t.zoom = []float64{b.view[0], b.view[1]}, 1
				u.again = true
			case hit:
				if e := u.doc.find(t.e.ID); e != nil {
					u.commit(replaced(u.doc.els, e.with(map[string]any{"view": []any{jsRound(t.view[0]), jsRound(t.view[1])}}, u.measure)))
				}
				done = true
			}
		}
		return layout.Dimensions{Size: image.Pt(w, y+gtx.Dp(36))}
	})
	if done {
		u.turning = nil
		u.touch()
	}
}
