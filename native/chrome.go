package main

// chrome.go: what surrounds the board: the list of boards, the toolbar, the style panel, the zoom bar and messages.

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
)

// say shows a message for a few seconds.
func (u *ui) say(s string) {
	u.toast, u.toastEnd = s, time.Now().Add(4*time.Second)
	u.refresh()
}

func (u *ui) label(gtx layout.Context, s string, size unit.Sp, w font.Weight, c string) layout.Dimensions {
	m := op.Record(gtx.Ops)
	paint.ColorOp{Color: hex(c)}.Add(gtx.Ops)
	return widget.Label{MaxLines: 1}.Layout(gtx, u.labels, font.Font{Typeface: "Segoe UI", Weight: w}, size, s, m.Stop())
}

func (u *ui) clickable(id string) *widget.Clickable {
	c := u.clicks[id]
	if c == nil {
		c = new(widget.Clickable)
		u.clicks[id] = c
	}
	return c
}

// button lays out w on a rounded background; true when it was clicked. hint appears while the mouse is over it.
func (u *ui) button(gtx layout.Context, id, hint string, size image.Point, back, over color.NRGBA, w layout.Widget) (bool, layout.Dimensions) {
	c := u.clickable(id)
	hit := c.Clicked(gtx)
	if hit {
		gtx.Execute(key.FocusCmd{}) // so that the space key moves the board and does not press the button again
	}
	gtx.Constraints = layout.Exact(size)
	d := c.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		if c.Hovered() {
			if u.hint = hint; back.A == 0 {
				back = over
			}
		}
		paint.FillShape(gtx.Ops, back, clip.UniformRRect(image.Rectangle{Max: size}, gtx.Dp(6)).Op(gtx.Ops))
		pointer.CursorPointer.Add(gtx.Ops)
		semantic.LabelOp(id).Add(gtx.Ops) // tests find it by this name
		w(gtx)
		return layout.Dimensions{Size: size}
	})
	return hit, d
}

var (
	quiet  = hex("#f6f6f9")
	hover  = hex("#ececf1")
	chosen = hex("#eee9fc")
)

func outlined(gtx layout.Context, r image.Rectangle, radius, width unit.Dp, c color.NRGBA) {
	rr := clip.UniformRRect(r, gtx.Dp(radius))
	paint.FillShape(gtx.Ops, c, clip.Stroke{Path: rr.Path(gtx.Ops), Width: float32(gtx.Dp(width))}.Op())
}

// island is a white card with a thin border at x, y; the board below it gets no clicks.
func (u *ui) island(gtx layout.Context, tag event.Tag, at func(size image.Point) image.Point, w layout.Widget) image.Rectangle {
	m := op.Record(gtx.Ops)
	in := gtx
	in.Constraints.Min = image.Point{}
	pad := gtx.Dp(4)
	o := op.Offset(image.Pt(pad, pad)).Push(gtx.Ops)
	d := w(in)
	o.Pop()
	body := m.Stop()
	size := d.Size.Add(image.Pt(2*pad, 2*pad))
	p := at(size)
	defer op.Offset(p).Push(gtx.Ops).Pop()
	r := image.Rectangle{Max: size}
	soft := color.NRGBA{A: 10}
	paint.FillShape(gtx.Ops, soft, clip.UniformRRect(r.Inset(-gtx.Dp(2)).Add(image.Pt(0, gtx.Dp(2))), gtx.Dp(12)).Op(gtx.Ops))
	area := clip.UniformRRect(r, gtx.Dp(10)).Push(gtx.Ops)
	paint.Fill(gtx.Ops, hex("#ffffff"))
	event.Op(gtx.Ops, tag)
	pointer.CursorDefault.Add(gtx.Ops)
	area.Pop()
	outlined(gtx, r, 10, 1, hex("#e3e3ea"))
	body.Add(gtx.Ops)
	return r.Add(p)
}

// ---------- icons ----------

var toolIcons = map[string]string{
	"select":  "M6 3l12 9-5.5 1L15 19l-2.5 1-2.5-6L6 17z",
	"hand":    "M8 13V6a1.5 1.5 0 013 0v5m0-6a1.5 1.5 0 013 0v6m0-5a1.5 1.5 0 013 0v7a6 6 0 01-6 6h-1a6 6 0 01-5-3l-2.5-4a1.5 1.5 0 012.5-1.6L8 14",
	"rect":    "M6.5 5h11a2.5 2.5 0 012.5 2.5v9a2.5 2.5 0 01-2.5 2.5h-11a2.5 2.5 0 01-2.5-2.5v-9a2.5 2.5 0 012.5-2.5z",
	"diamond": "M12 3l9 9-9 9-9-9z", "ellipse": "M3 12a9 7.5 0 0118 0a9 7.5 0 01-18 0z",
	"arrow": "M5 19L19 5M10 5h9v9", "line": "M5 19L19 5", "pen": "M4 20l4-1 11-11-3-3L5 16zM14 7l3 3", "text": "M6 6h12M12 6v13M9 19h6",
	"image": "M4 5h16v14H4zM4 16l5-5 4 4 2-2 5 5M15 9h.01", "eraser": "M8 20h12M5 15l9-9 5 5-8 8H8z",
	"comment": "M5 5h14a1 1 0 011 1v9a1 1 0 01-1 1h-8l-4 3v-3H5a1 1 0 01-1-1V6a1 1 0 011-1zM8 9h8M8 12h5",
	"undo":    "M9 7L4 12l5 5M4 12h11a5 5 0 010 8", "redo": "M15 7l5 5-5 5M20 12H9a5 5 0 000 8",
	"menu": "M4 7h16M4 12h16M4 17h16", "export": "M12 4v11M8 11l4 4 4-4M5 20h14",
	"minus": "M6 12h12", "plus": "M6 12h12M12 6v12", "fit": "M4 9V4h5M15 4h5v5M20 15v5h-5M9 20H4v-5",
}

// icon draws line art once per size and colour; box is the area it was drawn for.
func (u *ui) icon(gtx layout.Context, name string, ops func() []rop, box rect4, size image.Point, width float64, c string) {
	id := fmt.Sprint(name, size, c)
	img, ok := u.icons[id]
	if !ok {
		pic := image.NewRGBA(image.Rectangle{Max: size})
		z := math.Min(float64(size.X)/(box[2]-box[0]), float64(size.Y)/(box[3]-box[1]))
		s := scene{items: []item{{prims: []prim{{kind: 'S', ops: ops(), width: width, c: hex(c), round: true}}, x1: 1e6, y1: 1e6}}}
		s.draw(pic, z, -box[0]*z, -box[1]*z)
		img = paint.NewImageOp(pic)
		u.icons[id] = img
	}
	defer clip.Rect(image.Rectangle{Max: size}).Push(gtx.Ops).Pop()
	img.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}

func (u *ui) toolIcon(gtx layout.Context, name string, dp unit.Dp, c string) {
	n := gtx.Dp(dp)
	u.icon(gtx, name, func() []rop { return svgPath(toolIcons[name]) }, rect4{0, 0, 24, 24}, image.Pt(n, n), 1.7, c)
}

// centered lays out w in the middle of the given size.
func centered(gtx layout.Context, w layout.Widget) layout.Dimensions {
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min = image.Point{}
		return w(gtx)
	})
}

// ---------- toolbar and zoom bar ----------

func (u *ui) toolbar(gtx layout.Context) {
	n := gtx.Dp(38)
	step := n + gtx.Dp(2)
	fits := max(3, min(len(tools), (u.size.X-int(u.side()+u.right())-gtx.Dp(24))/step)) // in one row
	bottom := fits == len(tools) && u.room() >= gtx.Dp(800)
	r := u.island(gtx, &u.tags[0], func(s image.Point) image.Point {
		y := u.ceiling() + gtx.Dp(12)
		x := u.middle() - s.X/2
		if bottom {
			y = u.size.Y - s.Y - gtx.Dp(12)
			// Keep the drawing tools clear of the zoom/export controls.
			x = min(u.size.X-int(u.right())-s.X-gtx.Dp(12), max(x, int(u.side())+gtx.Dp(294)))
		}
		return image.Pt(x, y)
	}, func(gtx layout.Context) layout.Dimensions {
		for i, t := range tools {
			o := op.Offset(image.Pt(i%fits*step, i/fits*step)).Push(gtx.Ops)
			back, c := color.NRGBA{}, "#1e1e1e"
			if u.tool == t.id {
				back, c = chosen, workspaceAccent
			}
			hint := tr(t.label) + " — " + t.key
			if t.num != "" {
				hint += tr(" or ") + t.num
			}
			hit, _ := u.button(gtx, "tool:"+t.id, hint, image.Pt(n, n), back, hover, func(gtx layout.Context) layout.Dimensions {
				at := op.Offset(image.Pt(gtx.Dp(9), gtx.Dp(9))).Push(gtx.Ops)
				u.toolIcon(gtx, t.id, 20, c)
				at.Pop()
				defer op.Offset(image.Pt(gtx.Dp(29), gtx.Dp(24))).Push(gtx.Ops).Pop()
				gtx.Constraints = layout.Constraints{Max: image.Pt(n, n)}
				return u.label(gtx, t.num, 9, font.Normal, "#868e96")
			})
			o.Pop()
			if hit {
				u.setTool(t.id)
			}
		}
		return layout.Dimensions{Size: image.Pt(fits*step-gtx.Dp(2), (len(tools)+fits-1)/fits*step-gtx.Dp(2))}
	})
	u.hintAt, u.toolsEnd = image.Pt((r.Min.X+r.Max.X)/2, r.Max.Y+gtx.Dp(8)), r.Max.X
	if bottom {
		u.toolsEnd = 0
		u.hintAt.Y = r.Min.Y - gtx.Dp(8)
	} else {
		u.bars = r.Max.Y
	}
}

func (u *ui) zoombar(gtx layout.Context) {
	n := gtx.Dp(30)
	u.island(gtx, &u.tags[1], func(s image.Point) image.Point {
		return image.Pt(int(u.side())+gtx.Dp(12), u.size.Y-s.Y-gtx.Dp(12))
	}, func(gtx layout.Context) layout.Dimensions {
		x := 0
		for _, b := range [][3]string{{"side", "menu", tr("List of boards (Ctrl+B)")}, {"undo", "undo", tr("Undo (Ctrl+Z)")}, {"redo", "redo", tr("Redo (Ctrl+Y)")}, {"zoomOut", "minus", tr("Zoom out (Ctrl+-)")},
			{"zoomReset", "", tr("Back to 100% (Ctrl+0)")}, {"zoomIn", "plus", tr("Zoom in (Ctrl++)")}, {"fit", "fit", tr("Show everything (Shift+1)")},
			{"export", "export", tr("Export: PNG, SVG, page to share, Mermaid")}} {
			if u.readOnly() && (b[0] == "undo" || b[0] == "redo" || b[0] == "export") {
				continue
			}
			if b[0] == "export" && u.exporting {
				b[2] = "" // it would cover the menu
			}
			w, c := n, "#1e1e1e"
			if b[1] == "" {
				w = gtx.Dp(48)
			}
			if u.doc == nil || b[0] == "undo" && len(u.doc.undo) == 0 || b[0] == "redo" && len(u.doc.redo) == 0 {
				c = "#ced4da"
			}
			o := op.Offset(image.Pt(x, 0)).Push(gtx.Ops)
			hit, _ := u.button(gtx, "cmd:"+b[0], b[2], image.Pt(w, n), color.NRGBA{}, hover, func(gtx layout.Context) layout.Dimensions {
				return centered(gtx, func(gtx layout.Context) layout.Dimensions {
					if b[1] == "" {
						return u.label(gtx, percentage(fmt.Sprint(int(math.Round(u.view.z/u.scale*100)))), 12, font.Normal, c)
					}
					u.toolIcon(gtx, b[1], 16, c)
					return layout.Dimensions{Size: image.Pt(gtx.Dp(16), gtx.Dp(16))}
				})
			})
			o.Pop()
			if hit {
				u.command(b[0])
			}
			x += w
		}
		return layout.Dimensions{Size: image.Pt(x, n)}
	})
}

// ---------- style panel ----------

type option struct {
	value any
	text  string
	hint  string
}

type section struct {
	prop, label string
	opts        []option
	types       string // for which elements, "|" around each
}

func opts(v ...any) (out []option) {
	for i := 0; i < len(v); i += 3 {
		out = append(out, option{v[i], v[i+1].(string), v[i+2].(string)})
	}
	return
}

const (
	forBoxes = "|rect|ellipse|diamond|"
	forDrawn = forBoxes + "line|arrow|"
)

var ends = opts("none", "—", "No head", "arrow", "→", "Arrow", "one", "||", "Exactly one", "zero-one", "o|", "Zero or one",
	"many", "|<", "One or more", "zero-many", "o<", "Zero or more", "triangle", "▷", "Inheritance", "diamond", "◆", "Part of")

var sections = []section{
	{"shape", "Shape", opts("", "", "Box", "table", "", "Database table", "cylinder", "", "Database", "pill", "", "Start / end", "data", "", "Input / output",
		"document", "", "Document", "subroutine", "", "Sub-process", "hexagon", "", "Preparation", "cloud", "", "Outside system", "lifeline", "", "Participant (sequence diagram)",
		"frame", "", "Frame (phase): its contents move with it, ▾ folds"), "|rect|"},
	{"shape", "Screen and chart", opts("phone", "", "Phone screen", "browser", "", "Browser window", "image", "", "Place for a picture", "dropdown", "", "Drop-down list"), "|rect|"},
	{"elbow", "Arrow path", opts(false, "Straight", "", true, "Corners", ""), "|arrow|"},
	{"tail", "Tail", ends, "|arrow|"},
	{"head", "Head", ends, "|arrow|"},
	{"stroke", "Line colour", opts("#1e1e1e", "", "", "#e03131", "", "", "#2f9e44", "", "", "#1971c2", "", "", "#f08c00", "", "", "#9c36b5", "", ""), forDrawn + "pen|text|dim|"},
	{"fill", "Fill", opts("transparent", "", "No fill", "#ffc9c9", "", "", "#b2f2bb", "", "", "#a5d8ff", "", "", "#ffec99", "", "", "#eebefa", "", ""), forBoxes},
	{"fillStyle", "Fill style", opts("hachure", "Hatched", "", "cross-hatch", "Crossed", "", "solid", "Plain", ""), forBoxes},
	{"strokeWidth", "Thickness", opts(1.0, "Thin", "", 2.0, "Medium", "", 4.0, "Thick", ""), forDrawn + "pen|"},
	{"strokeStyle", "Line style", opts("solid", "Solid", "", "dashed", "Dashed", "", "dotted", "Dotted", ""), forDrawn},
	{"roughness", "Hand-drawn", opts(0.0, "Clean", "", 1.0, "Light", "", 2.0, "Strong", ""), forDrawn},
	{"round", "Edges", opts(false, "Sharp", "", true, "Round", ""), "|rect|"},
	{"fontSize", "Text size", opts(16.0, "S", "", 24.0, "M", "", 32.0, "L", "", 48.0, "XL", ""), forBoxes + "text|dim|"},
}

// often: what the short panel shows; the rest is under More. For a pen the thickness is the main thing.
func (s section) often(types map[string]bool) bool {
	return s.prop == "stroke" || s.prop == "fill" || s.prop == "fontSize" || s.prop == "strokeWidth" && types["pen"]
}

// current is the value the panel marks: of the first selected element, else of the next drawing.
func (u *ui) current(sel []*element, prop string) any {
	if len(sel) == 0 {
		if v, ok := u.style[prop]; ok {
			return v
		}
		return base[prop]
	}
	e := sel[0]
	switch prop {
	case "elbow":
		return e.elbow()
	case "strokeWidth":
		return e.width()
	case "roughness":
		return val(e.Roughness, 1)
	case "fontSize":
		return e.FontSize
	case "stroke":
		return e.Stroke
	case "fill":
		return or(e.Fill, "transparent")
	case "fillStyle":
		return e.FillStyle
	case "strokeStyle":
		return e.StrokeStyle
	case "round":
		return e.Round
	}
	if v := e.raw[prop]; v != nil {
		return v
	}
	return base[prop]
}

// wrap places items of any width one after another in as many lines as they need.
func wrap(gtx layout.Context, gap, n int, item func(gtx layout.Context, i int) layout.Dimensions) layout.Dimensions {
	x, y, row, width := 0, 0, 0, gtx.Constraints.Max.X
	for i := range n {
		m := op.Record(gtx.Ops)
		d := item(gtx, i)
		c := m.Stop()
		if x > 0 && x+d.Size.X > width {
			x, y, row = 0, y+row+gap, 0
		}
		o := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
		c.Add(gtx.Ops)
		o.Pop()
		x, row = x+d.Size.X+gap, max(row, d.Size.Y)
	}
	return layout.Dimensions{Size: image.Pt(width, y+row)}
}

func (u *ui) panelShown() bool {
	sel := u.selected()
	if u.doc == nil || u.typing != nil || u.card != "" && u.card != "ask" || u.act != nil && u.act.kind != "erase" && len(sel) == 0 {
		return false
	}
	return len(sel) > 0 || !strings.Contains("|select|hand|eraser|comment|", "|"+u.tool+"|")
}

func (u *ui) panel(gtx layout.Context) {
	if !u.panelShown() {
		return
	}
	sel := u.selected()
	types := map[string]bool{}
	pens := false
	for _, e := range sel {
		t := e.Type
		if e.picture() {
			t = "image"
		}
		types[t] = true
		pens = pens || t == "pen"
	}
	if len(sel) == 0 {
		types[u.tool] = true
	}
	var show, rest []section
	for _, s := range sections {
		for t := range types {
			if strings.Contains(s.types, "|"+t+"|") {
				if s.often(types) {
					show = append(show, s)
				} else {
					rest = append(rest, s)
				}
				break
			}
		}
	}
	var rows []layout.Widget
	add := func(list []section) {
		for _, s := range list {
			rows = append(rows, func(gtx layout.Context) layout.Dimensions { return u.section(gtx, s, sel) })
		}
	}
	add(show)
	var names []string
	for _, s := range rest {
		names = append(names, tr(s.label))
	}
	if len(sel) > 0 {
		names = append(names, tr("Order"))
		rows = append(rows, func(gtx layout.Context) layout.Dimensions { return u.actions(gtx, pens) })
	}
	if len(names) > 0 {
		rows = append(rows, func(gtx layout.Context) layout.Dimensions { return u.moreStyle(gtx, strings.Join(names, ", ")) })
		if u.look.MoreStyle {
			add(rest)
			if len(sel) > 0 {
				rows = append(rows, u.order)
			}
		}
	}
	if len(rows) == 0 {
		return
	}
	u.island(gtx, &u.tags[2], func(image.Point) image.Point { return image.Pt(int(u.side())+gtx.Dp(12), u.bars+gtx.Dp(12)) }, func(gtx layout.Context) layout.Dimensions {
		width := gtx.Dp(196)
		gtx.Constraints = layout.Constraints{Min: image.Pt(width, 0), Max: image.Pt(width, max(gtx.Dp(120), u.size.Y-u.bars-gtx.Dp(92)))}
		return u.panelList.Layout(gtx, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
			return layout.Inset{Left: 6, Right: 6, Top: 4, Bottom: 6}.Layout(gtx, rows[i])
		})
	})
}

// moreStyle opens and closes the rest of the panel; names: what is in it.
func (u *ui) moreStyle(gtx layout.Context, names string) layout.Dimensions {
	s := "▾ " + tr("Less")
	if !u.look.MoreStyle {
		s = "▸ " + fmt.Sprintf(tr("More: %s"), names)
	}
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(24))
	hit, d := u.button(gtx, "style:more", "", size, color0, quiet, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min = image.Point{}
		l := op.Record(gtx.Ops)
		d := u.label(gtx, s, 12, font.Normal, "#5b5bd6")
		body := l.Stop()
		at(gtx, 0, (size.Y-d.Size.Y)/2, func() { body.Add(gtx.Ops) })
		return layout.Dimensions{Size: size}
	})
	if hit {
		u.look.MoreStyle = !u.look.MoreStyle
		u.keepLook()
		u.again = true
	}
	return d
}

func (u *ui) section(gtx layout.Context, s section, sel []*element) layout.Dimensions {
	now := u.current(sel, s.prop)
	head := u.label(gtx, tr(s.label), 11, font.SemiBold, "#868e96").Size.Y + gtx.Dp(4)
	defer op.Offset(image.Pt(0, head)).Push(gtx.Ops).Pop()
	d := wrap(gtx, gtx.Dp(4), len(s.opts), func(gtx layout.Context, i int) layout.Dimensions {
		o := s.opts[i]
		on := o.value == now
		id := fmt.Sprint("style:", s.prop, ":", s.label, ":", o.value)
		var hit bool
		var d layout.Dimensions
		switch {
		case s.prop == "stroke" || s.prop == "fill":
			size := image.Pt(gtx.Dp(24), gtx.Dp(24))
			back := color.NRGBA{255, 255, 255, 255}
			if o.value != "transparent" {
				back = hex(o.value.(string))
			}
			hit, d = u.button(gtx, id, tr(o.hint), size, back, back, func(gtx layout.Context) layout.Dimensions {
				r := image.Rectangle{Max: size}
				if o.value == "transparent" {
					u.icon(gtx, "none", func() []rop { return []rop{move(5, 19), line(19, 5)} }, rect4{0, 0, 24, 24}, size, 1.5, "#e03131")
				}
				if on {
					outlined(gtx, r.Inset(gtx.Dp(1)), 5, 2, hex("#5b5bd6"))
					outlined(gtx, r.Inset(gtx.Dp(3)), 3, 1, hex("#ffffff"))
				} else {
					outlined(gtx, r, 6, 1, color.NRGBA{A: 40})
				}
				return layout.Dimensions{Size: size}
			})
		default:
			back, c := quiet, "#1e1e1e"
			if on {
				back, c = chosen, "#5b5bd6"
			}
			size := image.Pt(gtx.Dp(28), gtx.Dp(28))
			if s.prop != "shape" {
				m := op.Record(gtx.Ops)
				free := gtx
				free.Constraints.Min = image.Point{}
				size.X = max(size.X, u.label(free, tr(o.text), 12, font.Normal, c).Size.X+gtx.Dp(14))
				m.Stop()
			}
			hit, d = u.button(gtx, id, tr(o.hint), size, back, back, func(gtx layout.Context) layout.Dimensions {
				return centered(gtx, func(gtx layout.Context) layout.Dimensions {
					if s.prop != "shape" {
						return u.label(gtx, tr(o.text), 12, font.Normal, c)
					}
					pic := image.Pt(gtx.Dp(22), gtx.Dp(17))
					shape := o.value.(string)
					u.icon(gtx, "shape:"+shape, func() []rop {
						outer, inner := outline(shape, 22, 16, 16/2.5)
						if shape == "table" {
							inner = append(inner, move(0, 5), line(22, 5), move(0, 10.5), line(22, 10.5))
						}
						return append(outer, inner...)
					}, rect4{-1, -1, 23, 17}, pic, 1.3, c)
					return layout.Dimensions{Size: pic}
				})
			})
		}
		if hit {
			u.setStyle(s.prop, o.value)
		}
		return d
	})
	d.Size.Y += head
	return d
}

func (u *ui) actions(gtx layout.Context, pens bool) layout.Dimensions {
	list := [][3]string{{"ask", tr("? Ask"), tr("What is this, and why: evidence and Claude")}, {"duplicate", tr("Duplicate"), "Ctrl+D"}, {"delete", tr("Delete"), "Delete"}}
	if pens {
		list = append(list, [3]string{"shape", tr("Make a shape"), tr("Turns pen lines into a rectangle, an ellipse or an arrow")})
	}
	if sel := u.selected(); len(sel) == 1 && sel[0].Code != nil && sel[0].Code.File != "" && u.area == nil {
		list = append(list, [3]string{"code", tr("‹› Show code"), tr("The lines this box is linked to")})
	}
	return u.acts(gtx, list, 3)
}

// order: which of the drawings that overlap is seen.
func (u *ui) order(gtx layout.Context) layout.Dimensions {
	return u.acts(gtx, [][3]string{{"front", tr("To front"), ""}, {"back", tr("To back"), ""}}, 2)
}

// acts are buttons, so many in the first row; those after it take a whole row.
func (u *ui) acts(gtx layout.Context, list [][3]string, first int) layout.Dimensions {
	return wrap(gtx, gtx.Dp(4), len(list), func(gtx layout.Context, i int) layout.Dimensions {
		b := list[i]
		size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(28))
		if i < first {
			size.X = (size.X - (first-1)*gtx.Dp(4)) / first
		}
		hit, d := u.button(gtx, "act:"+b[0], b[2], size, quiet, quiet, func(gtx layout.Context) layout.Dimensions {
			return centered(gtx, func(gtx layout.Context) layout.Dimensions { return u.label(gtx, b[1], 12, font.Normal, "#1e1e1e") })
		})
		if hit {
			u.command(b[0])
		}
		return d
	})
}

// ---------- messages ----------

func (u *ui) bubble(gtx layout.Context, s string, at func(size image.Point) image.Point, back, ink string) {
	if s == "" {
		return
	}
	m := op.Record(gtx.Ops)
	gtx.Constraints = layout.Constraints{Max: image.Pt(max(100, u.size.X-int(u.side())-gtx.Dp(40)), gtx.Dp(60))}
	d := layout.Inset{Left: 12, Right: 12, Top: 6, Bottom: 7}.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return u.label(gtx, s, 13, font.Normal, ink) })
	body := m.Stop()
	defer op.Offset(at(d.Size)).Push(gtx.Ops).Pop()
	paint.FillShape(gtx.Ops, hex(back), clip.UniformRRect(image.Rectangle{Max: d.Size}, gtx.Dp(8)).Op(gtx.Ops))
	body.Add(gtx.Ops)
}

func (u *ui) messages(gtx layout.Context) {
	middle := u.middle()
	if u.toast != "" {
		if left := u.toastEnd.Sub(gtx.Now); left > 0 {
			gtx.Execute(op.InvalidateCmd{At: u.toastEnd})
			low := gtx.Dp(28)
			if u.play != nil {
				low += u.play.high
			}
			u.bubble(gtx, u.toast, func(s image.Point) image.Point { return image.Pt(middle-s.X/2, u.size.Y-s.Y-low) }, "#1e1e1e", "#ffffff")
		} else {
			u.toast = ""
		}
	}
	u.bubble(gtx, u.trouble, func(s image.Point) image.Point {
		return image.Pt(u.size.X-int(u.right())-s.X-gtx.Dp(12), u.size.Y-s.Y-gtx.Dp(12))
	}, "#ffe3e3", "#c92a2a")
	u.trackMouse(gtx)
	u.bubble(gtx, u.hint, func(s image.Point) image.Point {
		p := image.Pt(u.mouseAt.X-s.X/2, u.mouseAt.Y+gtx.Dp(20))
		if half := u.toolsEnd - u.hintAt.X; u.mouseAt.Y < u.hintAt.Y && u.mouseAt.X > u.hintAt.X-half && u.mouseAt.X < u.toolsEnd {
			p = image.Pt(u.hintAt.X-s.X/2, u.hintAt.Y) // below the toolbar
		} else if p.Y+s.Y > u.size.Y {
			p.Y = u.mouseAt.Y - s.Y - gtx.Dp(12)
		}
		p.X = max(gtx.Dp(8), min(p.X, u.size.X-s.X-gtx.Dp(8)))
		return p
	}, "#343a40", "#ffffff")
	u.hint = ""
}

// trackMouse keeps where the mouse is, for the hints. It lies above everything and lets everything through.
func (u *ui) trackMouse(gtx layout.Context) {
	tag := &u.tags[11]
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: tag, Kinds: pointer.Move | pointer.Enter})
		if !ok {
			break
		}
		if e, yes := ev.(pointer.Event); yes {
			u.mouseAt = e.Position.Round()
		}
	}
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	defer clip.Rect{Max: u.size}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, tag)
}
