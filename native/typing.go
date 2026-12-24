package main

// typing.go: writing on the board: free text, the label of a shape or arrow, and notes.

import (
	"image"
	"math"
	"slices"
	"strings"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
)

type typing struct {
	mode    string // text | comment | label
	el      *element
	at      pt
	size    float64
	color   string
	ed      widget.Editor
	focused bool
	shown   string
}

func (u *ui) startTyping(e *element, mode string, at pt) {
	u.finishTyping()
	t := &typing{mode: mode, el: e, at: at, size: u.style["fontSize"].(float64), color: u.style["stroke"].(string)}
	now := ""
	if e != nil {
		t.at, t.size, t.color = pt{e.X, e.Y}, e.FontSize, e.Stroke
		if now = e.text(); mode == "label" {
			now, t.color = e.Label, or(e.LabelColor, e.Stroke)
			if unsized(e) {
				t.size = u.style["fontSize"].(float64)
			}
		}
	}
	if mode == "comment" {
		if t.color = "#343a40"; e == nil {
			t.size = 16
		}
	}
	t.ed.SetText(now)
	t.ed.SetCaret(t.ed.Len(), 0)
	t.ed.LineHeightScale = lineHeight
	if e != nil && e.table() {
		t.ed.LineHeightScale = 1.6
	}
	if mode == "label" && !(e.table() || e.chart() || e.frame() || e.Align != "") {
		t.ed.Alignment = text.Middle
	}
	u.typing = t
	u.touch()
}

// unsized: a shape without a label takes the chosen font size with its first one.
func unsized(e *element) bool { return e.box() && e.Label == "" && e.raw["fontSize"] == nil }

// typed is how the board looks while writing: the element without the words the editor shows.
func (u *ui) typed(t *typing) *element {
	s := t.ed.Text()
	switch t.mode {
	case "label":
		if t.el.table() || t.el.chart() {
			return t.el.with(map[string]any{"label": or(s, " ")}, u.measure)
		}
		return t.el
	case "comment":
		if t.el != nil {
			return t.el.with(map[string]any{"text": s}, u.measure)
		}
		return newElement(map[string]any{"id": "typing", "type": "comment", "author": "user", "x": t.at[0], "y": t.at[1], "text": s}, u.measure)
	}
	return nil
}

func (u *ui) finishTyping() {
	t := u.typing
	if t == nil {
		return
	}
	u.typing = nil
	u.touch()
	s := strings.TrimRight(strings.ReplaceAll(t.ed.Text(), "\r", ""), " \t\n")
	if u.tool == "text" || u.tool == "comment" {
		u.tool = "select"
	}
	defer u.poke()
	if t.el != nil {
		e := u.doc.find(t.el.ID)
		switch {
		case e == nil:
		case t.mode == "label":
			if s == e.Label {
				return
			}
			set := map[string]any{"label": nil}
			if s != "" {
				set["label"] = s
				set["fontSize"] = t.size
			}
			u.commit(replaced(u.doc.els, e.with(set, u.measure)))
			if s != "" {
				u.remind(e.ID)
			}
		case s == "":
			u.commit(without(u.doc.els, map[string]bool{e.ID: true}))
		case s != e.text():
			u.commit(replaced(u.doc.els, e.with(map[string]any{"text": s}, u.measure)))
			if e.Type == "comment" && e.Author == "user" {
				u.sendNote(e.ID, s)
			}
		}
		return
	}
	if s == "" {
		return
	}
	d := map[string]any{"id": newID(), "seed": float64(newSeed()), "author": "user", "type": t.mode, "x": t.at[0], "y": t.at[1], "text": s}
	if t.mode == "text" {
		d["fontSize"], d["stroke"] = t.size, t.color
	}
	e := newElement(d, u.measure)
	u.commit(append(slices.Clone(u.doc.els), e))
	u.choose(e.ID)
	if t.mode == "comment" {
		u.sendNote(e.ID, s)
	} else {
		u.remind(e.ID)
	}
}

// layoutTyping puts the editor where the words will stand.
func (u *ui) layoutTyping(gtx layout.Context) {
	t := u.typing
	if t == nil {
		return
	}
	for {
		_, ok := gtx.Event(key.Filter{Focus: &t.ed, Name: key.NameEscape},
			key.Filter{Focus: &t.ed, Name: key.NameReturn, Required: key.ModShortcut}, key.Filter{Focus: &t.ed, Name: key.NameEnter, Required: key.ModShortcut})
		if !ok {
			break
		}
		u.finishTyping()
		return
	}
	if !t.focused {
		if gtx.Execute(key.FocusCmd{Tag: &t.ed}); gtx.Focused(&t.ed) {
			t.focused = true
		} else {
			u.again = true
		}
	} else if !gtx.Focused(&t.ed) {
		u.finishTyping()
		return
	}
	s := t.ed.Text()
	if s != t.shown {
		t.shown = s
		u.touch()
	}
	z := u.view.z
	lines := float64(lineCount(s))
	tw, th := blockWidth(s, t.size, u.measure), textHeight(s, t.size)
	x, y, w := t.at[0], t.at[1], tw+t.size
	step := lineHeight
	switch {
	case t.mode == "comment":
		x, y = x+commentPad, y+commentPad+commentHead
	case t.mode == "label":
		e := t.el
		b := e.bounds(u.measure)
		w = math.Max(b[2]-b[0], tw+20)
		x, y = (b[0]+b[2]-w)/2, (b[1]+b[3]-th)/2
		switch {
		case e.table():
			step = 1.6
			x, y, w = e.X+e.FontSize/2, e.Y, math.Max(e.W, tw+t.size)
		case e.chart():
			x, y = e.X+4, e.Y
		case e.frame():
			x, y = e.X+4, e.Y-frameTitle
		case e.picture():
			y = b[3] + caption
		case e.life():
			y = b[1] + 10
		case e.Align != "":
			x = e.X + 12
		}
		if e.Type == "arrow" || e.Type == "line" { // where the label is drawn
			q := midpoint(e.points(), e.elbow())
			x, y = e.X+q[0]-w/2, e.Y+q[1]-th/2
			if e.Above {
				y -= th/2 + 7
			}
		}
	}
	// Gio puts the first baseline one ascent below the top; on the board it depends on the line height
	const ascent = 1.079
	y += t.size * ((step-1)/2 + emAscent - ascent)
	defer op.Offset(image.Pt(int(math.Round(x*z+u.view.x)), int(math.Round(y*z+u.view.y)))).Push(gtx.Ops).Pop()
	// a little more than needed: the last letter must not wrap or scroll
	gtx.Constraints = layout.Exact(image.Pt(int(math.Ceil(w*z))+gtx.Dp(2), int(math.Ceil((lines*step+0.5)*t.size*z))))
	color := func(c string, a uint8) op.CallOp {
		m := op.Record(gtx.Ops)
		n := hex(c)
		n.A = a
		paint.ColorOp{Color: n}.Add(gtx.Ops)
		return m.Stop()
	}
	size := unit.Sp(t.size * z / float64(gtx.Metric.PxPerSp))
	t.ed.LineHeight = size
	t.ed.Layout(gtx, u.labels, font.Font{Typeface: "Segoe UI"}, size, color(t.color, 255), color("#5b5bd6", 60))
	if t.ed.Text() != t.shown {
		u.touch()
	}
}
