package main

// pencil.go: Claude's suggestions lie on the board in pencil until the user takes or drops them (pencil.go of the server);
// taking one is an ordinary edit, so Ctrl+Z brings it back as a suggestion.

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"maps"
	"math"
	"slices"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
)

// suggestion is one item of the pencil layer: a new element, changed fields or a removal.
type suggestion struct {
	Op      string         `json:"op"` // put | update | remove
	ID      string         `json:"id"`
	Element *element       `json:"element"`
	Before  string         `json:"before"`
	Props   map[string]any `json:"props"`

	raw map[string]any // as it came: it goes back like this when a decision is undone
}

func (s *suggestion) UnmarshalJSON(b []byte) error {
	type plain suggestion
	if err := json.Unmarshal(b, (*plain)(s)); err != nil {
		return err
	}
	if s.Element != nil {
		s.ID = s.Element.ID
	}
	return json.Unmarshal(b, &s.raw)
}

// minus is a without the suggestions about the same elements as those in b.
func minus(a, b []*suggestion) (out []*suggestion) {
	for _, s := range a {
		if !slices.ContainsFunc(b, func(o *suggestion) bool { return o.ID == s.ID }) {
			out = append(out, s)
		}
	}
	return
}

func suggestedIDs(items []*suggestion) []string {
	ids := []string{}
	for _, s := range items {
		ids = append(ids, s.ID)
	}
	return ids
}

// inked is the board with these suggestions taken.
func inked(els []*element, items []*suggestion, m measure) []*element {
	out := slices.Clone(els)
	for _, s := range items {
		at := indexOf(out, s.ID)
		switch {
		case s.Op == "put" && s.Element != nil:
			if at >= 0 {
				out[at] = s.Element
			} else if before := indexOf(out, s.Before); s.Before != "" && before >= 0 {
				out = slices.Insert(out, before, s.Element)
			} else {
				out = append(out, s.Element)
			}
		case at < 0:
		case s.Op == "remove":
			out = slices.Delete(out, at, at+1)
		case s.Op == "update":
			out[at] = out[at].with(s.Props, m)
		}
	}
	return out
}

// sketched is what to draw in pencil, and the elements that fade because a suggestion takes their place. A red line
// goes over what would be removed.
func sketched(els []*element, items []*suggestion, m measure) (pale []*element, faint map[string]bool) {
	if len(items) == 0 {
		return nil, nil
	}
	ids, gone := map[string]bool{}, map[string]bool{}
	for _, s := range items {
		ids[s.ID], gone[s.ID] = true, s.Op == "remove"
	}
	old, kept := map[*element]bool{}, map[*element]bool{}
	for _, e := range els {
		old[e] = true
	}
	touched := func(e *element) bool { return ids[e.ID] || ids[e.From] || ids[e.To] }
	for _, e := range routeArrows(inked(els, items, m)) {
		if kept[e] = true; touched(e) && !old[e] {
			pale = append(pale, e)
		}
	}
	faint = map[string]bool{}
	for _, e := range els {
		if !touched(e) || kept[e] {
			continue
		}
		if faint[e.ID] = true; gone[e.ID] {
			b := e.bounds(m)
			pale = append(pale, newElement(map[string]any{"id": e.ID, "type": "line", "x": b[0], "y": b[1], "points": []any{[]any{0, 0}, []any{b[2] - b[0], b[3] - b[1]}},
				"stroke": "#e03131", "strokeWidth": 3, "seed": 1}, m))
		}
	}
	return pale, faint
}

// faded is the element as it is drawn with less ink.
func (e *element) faded(opacity float64) *element {
	c := *e
	c.Opacity, c.prims = &opacity, nil
	return &c
}

// pencilLayer keeps the drawing of the suggestions until the board or the suggestions change.
type pencilLayer struct {
	els      []*element
	items    []*suggestion
	pale     []*element
	drawn    []*element // pale, with half the ink
	faint    map[string]bool
	inkFaint map[*element]*element
}

func sameList[T any](a, b []T) bool { return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0]) }

// pencil is the layer of the open board; nil without suggestions.
func (u *ui) pencil() *pencilLayer {
	if u.doc == nil || len(u.doc.pencil) == 0 {
		u.layer = nil
		return nil
	}
	if l := u.layer; l != nil && sameList(l.els, u.doc.els) && sameList(l.items, u.doc.pencil) {
		return l
	}
	l := &pencilLayer{els: u.doc.els, items: u.doc.pencil, inkFaint: map[*element]*element{}}
	l.pale, l.faint = sketched(l.els, l.items, u.measure)
	for _, e := range l.pale {
		l.drawn = append(l.drawn, e.faded(val(e.Opacity, 1)*0.5))
	}
	if u.layer != nil {
		l.inkFaint = u.layer.inkFaint
	}
	u.layer = l
	return l
}

func (u *ui) pale() []*element {
	if l := u.pencil(); l != nil {
		return l.pale
	}
	return nil
}

func (l *pencilLayer) fade(e *element) *element {
	f := l.inkFaint[e]
	if f == nil {
		f = e.faded(0.15)
		l.inkFaint[e] = f
	}
	return f
}

// paleAt is the suggestion under the point.
func (u *ui) paleAt(p pt) *element {
	ps := u.pale()
	for i := len(ps) - 1; i >= 0; i-- {
		if ps[i].hit(p[0], p[1], u.px(6), true, u.measure) {
			return ps[i]
		}
	}
	return nil
}

// picked are the suggestions the user selected on the board.
func (u *ui) picked() (out []*suggestion) {
	if u.doc == nil || len(u.sel) == 0 {
		return nil
	}
	ps := u.pale()
	chosen := map[string]bool{}
	for _, e := range ps {
		if u.sel[e.ID] {
			chosen[e.ID] = true
		}
	}
	if len(chosen) == 0 {
		return nil
	}
	ids := map[string]bool{}
	for _, e := range withInside(chosen, ps, u.measure) {
		ids[e.ID] = true
	}
	for _, s := range u.doc.pencil {
		if ids[s.ID] {
			out = append(out, s)
		}
	}
	return
}

// decide takes or drops these suggestions; without any: the picked ones, else all.
func (u *ui) decide(accept bool, items []*suggestion) {
	if u.doc == nil || u.act != nil {
		return
	}
	u.finishTyping()
	if len(items) == 0 {
		if items = u.picked(); len(items) == 0 {
			items = u.doc.pencil
		}
	}
	if len(items) == 0 {
		return
	}
	// an arrow that is taken brings the new shape it is tied to; a new shape that is dropped takes its arrows along
	items = slices.Clone(items)
	for i := 0; i < len(items); i++ {
		for _, b := range u.doc.pencil {
			arrow, shape := items[i], b
			if !accept {
				arrow, shape = b, items[i]
			}
			from, to := arrow.Props["from"], arrow.Props["to"]
			if arrow.Element != nil {
				from, to = arrow.Element.From, arrow.Element.To
			}
			if shape.Op == "put" && (from == shape.ID || to == shape.ID) && !slices.Contains(items, b) {
				items = append(items, b)
			}
		}
	}
	u.doc.decide(accept, items)
	u.sel = map[string]bool{}
	u.changed(nil)
	u.poke()
}

// ---------- the list of suggestions and the bar below the board ----------

var kindNames = map[string]string{"rect": "box", "ellipse": "ellipse", "diamond": "diamond", "arrow": "arrow", "line": "line", "text": "text", "comment": "note", "pen": "pen line", "dim": "dimension"}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

func (u *ui) suggestionName(s *suggestion) (mark, name string) {
	what := func(e *element) string {
		if e == nil {
			return tr("part")
		}
		return or(cut(strings.TrimSpace(strings.SplitN(or(e.Label, e.text()), "\n", 2)[0]), 34), tr(or(kindNames[e.Type], "part")))
	}
	now := u.doc.find(s.ID)
	if s.Op == "remove" {
		return "−", tr("delete: ") + what(now)
	}
	p := now
	if i := indexOf(u.pale(), s.ID); i >= 0 {
		p = u.pale()[i]
	}
	if now != nil {
		return "✎", tr("change: ") + what(p)
	}
	return "+", what(p)
}

const pencilInk = workspaceAccent

func (u *ui) pencilBar(gtx layout.Context) {
	was := u.pencilAt
	defer func() { u.again = u.again || u.pencilAt != was }() // the card of the first start makes room for it
	if u.pencilAt = (image.Rectangle{}); len(u.doc.pencil) == 0 {
		return
	}
	text := fmt.Sprintf(tr("✎ %d suggestions from Claude · show"), len(u.doc.pencil))
	if n := len(u.picked()); n > 0 {
		text = fmt.Sprintf(tr("✎ %d suggestions you picked"), n)
	}
	u.pencilAt = u.island(gtx, &u.tags[4], func(s image.Point) image.Point {
		x := u.middle() - s.X/2
		if beside := u.startAt.Max.X + gtx.Dp(8); !u.startAt.Empty() && u.besideStart(gtx, s.X) {
			x = max(x, beside)
		}
		return image.Pt(x, u.size.Y-u.rise-s.Y-gtx.Dp(76))
	}, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Constraints{Max: image.Pt(max(gtx.Dp(120), min(gtx.Dp(560), u.room())), gtx.Dp(110))}
		hit, d := u.pills(gtx, []pill{{id: "pencil:look", text: text, hint: tr("Show the suggestions. Click one on the board to pick it (Shift: several)"), ink: pencilInk, plain: true},
			{id: "pencil:yes", text: tr("✓ Accept"), hint: "Enter", back: green}, {id: "pencil:no", text: tr("✕ Throw away"), hint: tr("Ctrl+Z brings it back")},
			{id: "pencil:list", text: "☰", hint: tr("See the suggestions one by one in a list")}})
		switch hit {
		case 0:
			u.fitTo(u.pale())
		case 1:
			u.decide(true, nil)
		case 2:
			u.decide(false, nil)
		case 3:
			u.listClosed = !u.listClosed
		}
		return d
	})
	outlined(gtx, u.pencilAt, 10, 1, hex(pencilInk))
}

// suggestions lists every suggestion by name.
func (u *ui) suggestions(gtx layout.Context) {
	items := u.doc.pencil
	if len(items) == 0 || u.listClosed || u.mapShown() || u.room() < gtx.Dp(320) {
		return
	}
	r := u.island(gtx, &u.tags[5], func(s image.Point) image.Point {
		return image.Pt(u.size.X-int(u.right())-s.X-gtx.Dp(12), max(u.bars+gtx.Dp(58), u.topEnd+gtx.Dp(8)))
	}, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(image.Pt(gtx.Dp(300), 0))
		gtx.Constraints.Max.Y = max(gtx.Dp(120), u.size.Y-max(u.bars+gtx.Dp(58), u.topEnd+gtx.Dp(8))-u.rise-gtx.Dp(188))
		return u.scrolled(gtx, "suggestions", func(c *column) {
			if c.head(fmt.Sprintf(tr("✎ Claude's suggestions · %d"), len(items)), pencilInk, "suggest:close") {
				u.listClosed = true
			}
			for i, s := range items {
				mark, name := u.suggestionName(s)
				id := fmt.Sprint("suggest:", s.ID)
				row := u.clickable(id)
				if row.Hovered() {
					u.light(s.ID)
				}
				hit := -1
				c.item(func(gtx layout.Context) layout.Dimensions {
					h, w := gtx.Dp(28), gtx.Constraints.Max.X
					gtx.Constraints = layout.Exact(image.Pt(w, h))
					row.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						if row.Hovered() {
							fill(gtx, image.Rect(0, 0, w, h), 6, hex("#f8f0fc"))
						}
						in := gtx
						in.Constraints = layout.Constraints{Max: image.Pt(w-gtx.Dp(110), h)}
						at(gtx, gtx.Dp(6), gtx.Dp(5), func() { u.label(in, mark, 13, font.Bold, pencilInk) })
						at(gtx, gtx.Dp(24), gtx.Dp(5), func() { u.label(in, name, 13, font.Normal, "#1e1e1e") })
						return layout.Dimensions{Size: image.Pt(w, h)}
					})
					for k, b := range []struct{ text, hint string }{{"◎", tr("Show on the board")}, {"✓", tr("Accept")}, {"✕", tr("Throw away")}} {
						at(gtx, w-gtx.Dp(28)*(3-k), 0, func() {
							ink := "#495057"
							if k == 1 {
								ink = "#2f9e44"
							}
							on, _ := u.button(gtx, fmt.Sprint(id, k), b.hint, image.Pt(gtx.Dp(26), gtx.Dp(26)), color.NRGBA{}, hover, func(gtx layout.Context) layout.Dimensions {
								return centered(gtx, func(gtx layout.Context) layout.Dimensions { return u.label(gtx, b.text, 13, font.Normal, ink) })
							})
							if u.clickable(fmt.Sprint(id, k)).Hovered() {
								u.light(s.ID)
							}
							if on {
								hit = k
							}
						})
					}
					return layout.Dimensions{Size: image.Pt(w, h)}
				})
				switch hit {
				case 0:
					if e := indexOf(u.pale(), s.ID); e >= 0 {
						u.fitTo(u.pale()[e : e+1])
					}
					u.choose(s.ID)
				case 1, 2:
					u.decide(hit == 1, items[i:i+1])
				}
			}
			c.gap(4)
			switch c.pills(pill{id: "suggest:all", text: tr("✓ Accept all"), back: green}, pill{id: "suggest:none", text: tr("✕ Throw all away")}) {
			case 0:
				u.decide(true, items)
			case 1:
				u.decide(false, items)
			}
		})
	})
	u.cardsLeft = r.Min.X
}

// pencilMarks frames the suggestions on the board, so that they are easy to find.
func (u *ui) pencilMarks(gtx layout.Context) {
	ps := u.pale()
	if len(ps) == 0 {
		return
	}
	shapes := slices.ContainsFunc(ps, func(e *element) bool { return e.Type != "arrow" && e.Type != "line" })
	x0, y0 := math.Inf(1), math.Inf(1)
	for _, e := range ps {
		b := e.bounds(u.measure)
		r := u.onScreen(b).Inset(-gtx.Dp(8))
		if arrow := e.Type == "arrow" || e.Type == "line"; !arrow || !shapes { // an arrow starts at a shape that is there already: the words would lie on it
			x0, y0 = math.Min(x0, float64(r.Min.X)), math.Min(y0, float64(r.Min.Y))
		}
		u.dashedFrame(gtx, r, pencilInk)
	}
	defer op.Offset(image.Pt(int(x0), int(y0)-gtx.Dp(22))).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Constraints{Max: image.Pt(gtx.Dp(400), gtx.Dp(30))}
	u.label(gtx, tr("✎ Claude's suggestion: accept it or throw it away"), 12, font.SemiBold, pencilInk)
}

// ---------- in the document ----------

// decide moves the suggestions out of the pencil layer, onto the board or away; one undo step.
func (d *doc) decide(accept bool, items []*suggestion) {
	next := d.els
	if accept {
		next = routeArrows(inked(d.els, items, d.m))
	}
	d.undo = append(d.undo, step{d.els, items})
	d.redo = nil
	d.els, d.pencil = next, minus(d.pencil, items)
}

func rawOf(items []*suggestion) []map[string]any {
	out := []map[string]any{}
	for _, s := range items {
		out = append(out, maps.Clone(s.raw))
	}
	return out
}
