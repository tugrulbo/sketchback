package main

// shapes.go: a board element and the outlines of its shapes.

import (
	"encoding/json"
	"errors"
	"maps"
	"math"
	"math/rand/v2"
	"regexp"
	"strings"
)

type element struct {
	ID          string      `json:"id"`
	Type        string      `json:"type"`
	Shape       string      `json:"shape"`
	X           float64     `json:"x"`
	Y           float64     `json:"y"`
	W           float64     `json:"w"`
	H           float64     `json:"h"`
	Points      [][]float64 `json:"points"`
	Label       string      `json:"label"`
	Text        *string     `json:"text"`
	Stroke      string      `json:"stroke"`
	Fill        string      `json:"fill"`
	FillStyle   string      `json:"fillStyle"`
	StrokeStyle string      `json:"strokeStyle"`
	LabelColor  string      `json:"labelColor"`
	StrokeWidth *float64    `json:"strokeWidth"`
	Roughness   *float64    `json:"roughness"`
	Opacity     *float64    `json:"opacity"`
	FontSize    float64     `json:"fontSize"`
	Seed        int64       `json:"seed"`
	Round       bool        `json:"round"`
	Closed      bool        `json:"closed"`
	Curve       bool        `json:"curve"`
	Elbow       any         `json:"elbow"`
	Above       bool        `json:"above"`
	Folded      bool        `json:"folded"`
	Align       string      `json:"align"`
	Head        string      `json:"head"`
	Tail        string      `json:"tail"`
	HatchGap    float64     `json:"hatchGap"`
	HatchAngle  *float64    `json:"hatchAngle"`
	Bars        [][]float64 `json:"bars"`
	Src         string      `json:"src"`
	SVG         string      `json:"svg"`
	Author      string      `json:"author"`
	Status      string      `json:"status"`
	Cite        string      `json:"cite"`
	CiteColor   string      `json:"citeColor"`
	Code        *struct {
		File  string `json:"file"`
		Lines []int  `json:"lines"`
	} `json:"code"`
	Axis   string   `json:"axis"`
	Offset *float64 `json:"offset"`
	Scale  float64  `json:"scale"`
	Prefix string   `json:"prefix"`
	Suffix string   `json:"suffix"`

	From    string    `json:"from"`
	To      string    `json:"to"`
	FromRow string    `json:"fromRow"`
	ToRow   string    `json:"toRow"`
	Via     []float64 `json:"via"`
	Bend    *float64  `json:"bend"`
	Target  string    `json:"target"` // a note about this element
	View    []float64 `json:"view"`   // 3D model: yaw, pitch
	Size    []float64 `json:"size"`   // 3D model: mm
	Tris    int       `json:"tris"`

	raw   map[string]any // everything the file says, also what this window does not know
	prims []prim         // the finished drawing; nil: draw it
	waits bool           // drawn without its picture, which is not loaded yet
}

// Elements never change: an edit makes a new one. So the undo list and the background workers can keep the old ones.

// UnmarshalJSON keeps the whole object next to the fields used here, so that saving loses nothing.
func (e *element) UnmarshalJSON(b []byte) error {
	type plain element
	var odd *json.UnmarshalTypeError
	if err := json.Unmarshal(b, (*plain)(e)); err != nil && !errors.As(err, &odd) { // a field of a wrong type is left out
		return err
	}
	return json.Unmarshal(b, &e.raw)
}

// data is the element as it is saved: the place and size from the fields, the rest as it came.
func (e *element) data() map[string]any {
	m := maps.Clone(e.raw)
	if m == nil {
		m = map[string]any{}
	}
	m["id"], m["type"], m["x"], m["y"] = e.ID, e.Type, r1(e.X), r1(e.Y)
	if len(e.Points) > 0 {
		ps := make([]any, len(e.Points))
		for i, p := range e.Points {
			q := make([]any, len(p))
			for k, v := range p {
				q[k] = r1(v)
			}
			ps[i] = q
		}
		m["points"] = ps
	} else {
		m["w"], m["h"] = r1(e.W), r1(e.H)
	}
	return m
}

// with returns the element with these fields changed; nil removes a field.
func (e *element) with(props map[string]any, m measure) *element {
	d := e.data()
	for k, v := range props {
		if v == nil {
			delete(d, k)
		} else {
			d[k] = v
		}
	}
	return newElement(d, m)
}

func newElement(d map[string]any, m measure) *element {
	b, _ := json.Marshal(d)
	e := new(element)
	_ = json.Unmarshal(b, e) // our own JSON
	e.normalize(m)
	return e
}

// at returns the element in another place; its drawing stays the same.
func (e *element) at(x, y float64) *element {
	c := *e
	c.X, c.Y = x, y
	return &c
}

// sized returns the element with another place and size.
func (e *element) sized(x, y, w, h float64) *element {
	c := *e
	c.X, c.Y, c.W, c.H, c.prims = x, y, w, h, nil
	return &c
}

// along returns the line through other points.
func (e *element) along(x, y float64, ps [][]float64) *element {
	c := *e
	c.X, c.Y, c.Points, c.prims = x, y, ps, nil
	return &c
}

type measure func(text string, size float64) float64

func r1(v float64) float64 { return jsRound(v*10)/10 + 0 }

func newID() string {
	b := make([]byte, 8)
	for i := range b {
		b[i] = "0123456789abcdefghijklmnopqrstuvwxyz"[rand.IntN(36)]
	}
	return string(b)
}

func newSeed() int64 { return rand.Int64N(1 << 31) }

const (
	lineHeight  = 1.35
	commentPad  = 10.0
	commentHead = 18.0
	frameTitle  = 30.0
	caption     = 6.0
)

func or[T comparable](v, none T) T {
	var zero T
	if v == zero {
		return none
	}
	return v
}

func val(p *float64, none float64) float64 {
	if p == nil {
		return none
	}
	return *p
}

func (e *element) box() bool   { return e.Type == "rect" || e.Type == "ellipse" || e.Type == "diamond" }
func (e *element) chart() bool { return strings.HasSuffix(e.Shape, "-chart") }
func (e *element) frame() bool {
	return e.Shape == "phone" || e.Shape == "browser" || e.Shape == "frame"
}
func (e *element) table() bool { return e.Shape == "table" }
func (e *element) life() bool  { return e.Shape == "lifeline" }
func (e *element) phase() bool { return e.Shape == "frame" }
func (e *element) picture() bool {
	return e.Shape == "image" && (e.Src != "" || e.SVG != "") || e.Shape == "model" && e.Src != ""
}
func (e *element) width() float64 {
	if e.Type == "dim" {
		return val(e.StrokeWidth, 1)
	}
	return val(e.StrokeWidth, 2)
}

func (e *element) text() string {
	if e.Text == nil {
		return ""
	}
	return *e.Text
}

func (e *element) points() []pt {
	out := make([]pt, 0, len(e.Points))
	for _, p := range e.Points {
		if len(p) > 1 {
			out = append(out, pt{p[0], p[1]})
		}
	}
	if len(out) == 0 {
		out = []pt{{}}
	}
	return out
}

func lineCount(s string) int { return strings.Count(s, "\n") + 1 }

// normalize fills in what the file leaves out (scene.js normalize); m measures text.
func (e *element) normalize(m measure) {
	e.Type = or(e.Type, "rect")
	e.Stroke = or(e.Stroke, "#1e1e1e")
	e.FillStyle = or(e.FillStyle, "hachure")
	e.StrokeStyle = or(e.StrokeStyle, "solid")
	e.Seed = or(e.Seed, 1)
	size := map[string]float64{"text": 24, "comment": 16, "arrow": 16, "line": 16, "dim": 14}[e.Type]
	switch {
	case e.Shape == "table":
		size = 16
	case e.chart():
		size = 14
	}
	e.FontSize = or(e.FontSize, or(size, 20))
	if e.W < 0 {
		e.X, e.W = e.X+e.W, -e.W
	}
	if e.H < 0 {
		e.Y, e.H = e.Y+e.H, -e.H
	}
	if e.Shape == "table" && e.Label == "" {
		e.Label = tr("table\nid int PK")
	}
	if e.chart() && e.Label == "" {
		e.Label = tr("Chart\nA | 4\nB | 7\nC | 5")
	}
	if e.table() || e.chart() {
		e.raw["label"] = e.Label
	}
	switch {
	case e.Shape == "table":
		_, _, w := tableFit(e, m)
		e.W = math.Max(e.W, w)
		e.H = r1(float64(lineCount(e.Label)) * e.rowH())
	case e.Type == "text":
		e.W, e.H = blockWidth(e.text(), e.FontSize, m), textHeight(e.text(), e.FontSize)
	case e.Type == "comment":
		e.W = math.Max(blockWidth(e.text(), e.FontSize, m), 80) + 2*commentPad
		e.H = textHeight(e.text(), e.FontSize) + commentHead + 2*commentPad
	}
}

func blockWidth(s string, size float64, m measure) float64 {
	w := 0.0
	for _, l := range strings.Split(s, "\n") {
		w = math.Max(w, m(l, size))
	}
	return math.Ceil(w)
}

// covers is the area the element is drawn on, with room for captions and marks (bounds in geometry.go: what the mouse sees).
func (e *element) covers() (x0, y0, x1, y1 float64) {
	x0, y0, x1, y1 = e.X, e.Y, e.X+e.W, e.Y+e.H
	if len(e.Points) > 0 {
		x0, y0, x1, y1 = math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
		for _, p := range e.points() {
			x0, y0 = math.Min(x0, e.X+p[0]), math.Min(y0, e.Y+p[1])
			x1, y1 = math.Max(x1, e.X+p[0]), math.Max(y1, e.Y+p[1])
		}
		if e.Type == "dim" {
			pad := math.Abs(val(e.Offset, 30)) + 60
			return x0 - pad, y0 - pad, x1 + pad, y1 + pad
		}
	}
	if e.frame() {
		y0 -= frameTitle
	}
	if e.picture() && e.Label != "" {
		y1 += caption + textHeight(e.Label, e.FontSize)
	}
	return
}

// ---------- tables ----------

func (e *element) rowH() float64 { return e.FontSize * 1.6 }

var tableKey = regexp.MustCompile(`(?i)^(pk|fk|uk),?$`)

// tableRows: [name, type, keys] of every line of the label; the first is the table's name.
func tableRows(e *element) [][3]string {
	var out [][3]string
	for i, l := range strings.Split(e.Label, "\n") {
		if i == 0 {
			out = append(out, [3]string{strings.TrimSpace(l)})
			continue
		}
		var rest, keys []string
		for _, f := range strings.Fields(l) {
			if tableKey.MatchString(f) {
				keys = append(keys, strings.ToUpper(f[:2]))
			} else {
				rest = append(rest, f)
			}
		}
		r := [3]string{2: strings.Join(keys, " ")}
		if len(rest) > 0 {
			r[0], r[1] = rest[0], strings.Join(rest[1:], " ")
		}
		out = append(out, r)
	}
	return out
}

func tableFit(e *element, m measure) (rows [][3]string, keyW, w float64) {
	rows = tableRows(e)
	fs := e.FontSize
	for _, r := range rows {
		if r[2] != "" {
			keyW = math.Max(keyW, math.Ceil(m(r[2], fs*0.7))+fs*0.5)
		}
	}
	for i, r := range rows {
		x := math.Ceil(m(r[0], fs)) + fs
		if i > 0 {
			x += keyW
		}
		if r[1] != "" {
			x += fs + math.Ceil(m(r[1], fs))
		}
		w = math.Max(w, x)
	}
	return rows, keyW, math.Ceil(w)
}

// ---------- outlines ----------

func skew(w, h float64) float64 { return math.Min(w*0.2, math.Min(h/2, 24)) }
func dip(h float64) float64     { return math.Min(h*0.16, 14) }

func quad(cx, cy, x, y float64) rop    { return rop{'Q', [6]float64{cx, cy, x, y}} }
func bez(a, b, c, d, x, y float64) rop { return rop{'C', [6]float64{a, b, c, d, x, y}} }
func shut() rop                        { return rop{kind: 'Z'} }
func roundRect(w, h, r float64) []rop {
	return []rop{move(r, 0), line(w-r, 0), quad(w, 0, w, r), line(w, h-r), quad(w, h, w-r, h), line(r, h), quad(0, h, 0, h-r), line(0, r), quad(0, 0, r, 0)}
}

// outline: the outer line of a shape and its inner detail (render.js outline).
func outline(shape string, w, h, top float64) (outer, inner []rop) {
	k, c := skew(w, h), dip(h)
	z := c * 4 / 3
	box := []rop{move(0, 0), line(w, 0), line(w, h), line(0, h), shut()}
	switch shape {
	case "pill":
		return roundRect(w, h, math.Min(w, h)/2), nil
	case "data":
		return []rop{move(k, 0), line(w, 0), line(w-k, h), line(0, h), shut()}, nil
	case "hexagon":
		return []rop{move(k, 0), line(w-k, 0), line(w, h/2), line(w-k, h), line(k, h), line(0, h/2), shut()}, nil
	case "cylinder":
		return []rop{move(0, c), bez(0, c-z, w, c-z, w, c), line(w, h-c), bez(w, h-c+z, 0, h-c+z, 0, h-c), shut()},
			[]rop{move(w, c), bez(w, c+z, 0, c+z, 0, c)}
	case "document":
		return []rop{move(0, 0), line(w, 0), line(w, h-c), bez(w*0.67, h-4.5*c, w*0.33, h+2.5*c, 0, h-c), shut()}, nil
	case "lifeline":
		return []rop{move(0, 0), line(w, 0), line(w, top), line(0, top), shut()}, []rop{move(w/2, top), line(w/2, h)}
	case "subroutine":
		return box, []rop{move(10, 0), line(10, h), move(w-10, 0), line(w-10, h)}
	case "cloud":
		p := []float64{0.22, 0.88, -0.07, 0.9, -0.07, 0.45, 0.17, 0.42, 0.15, 0.02, 0.5, -0.07, 0.61, 0.2, 0.78, 0.02, 0.97, 0.2, 0.87, 0.43, 1.07, 0.5, 1.04, 0.9, 0.78, 0.88}
		out := []rop{move(p[0]*w, p[1]*h)}
		for i := 2; i+5 < len(p); i += 6 {
			out = append(out, bez(p[i]*w, p[i+1]*h, p[i+2]*w, p[i+3]*h, p[i+4]*w, p[i+5]*h))
		}
		return append(out, shut()), nil
	case "image", "model":
		return box, []rop{move(0, 0), line(w, h), move(w, 0), line(0, h)}
	case "dropdown":
		return box, []rop{move(w-24, h/2-3), line(w-17, h/2+4), line(w-10, h/2-3)}
	case "frame":
		return roundRect(w, h, math.Min(14, math.Min(w/4, h/4))), nil
	case "phone":
		return roundRect(w, h, math.Min(26, w*0.15)), []rop{move(w*0.36, h-top/20), line(w*0.64, h-top/20)}
	case "browser":
		y := math.Min(32, h*0.3)
		d := y / 3
		in := []rop{move(0, y), line(w, y)}
		for _, i := range []float64{1, 2.2, 3.4} {
			in = append(in, move(d*i, y/2), line(d*i+d/2, y/2))
		}
		return box, in
	}
	return box, nil
}

// midpoint is where a line's label goes: half its length; on an elbow arrow the middle of its longest part.
func midpoint(p []pt, elbow bool) pt {
	seg := func(i int) float64 { return math.Sqrt(dist2(p[i], p[i-1])) }
	total, best := 0.0, 1
	for i := 1; i < len(p); i++ {
		total += seg(i)
		if seg(i) > seg(best) {
			best = i
		}
	}
	if elbow && len(p) > 1 {
		t := 0.7
		if len(p) > 2 {
			t = 0.5
		}
		return lerp(p[best-1], p[best], t)
	}
	left := total / 2
	for i := 1; i < len(p); i++ {
		if l := seg(i); l >= left && l > 0 {
			return lerp(p[i-1], p[i], left/l)
		} else {
			left -= l
		}
	}
	return p[0]
}
