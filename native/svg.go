package main

// svg.go: draws SVG pictures: the ones Claude writes and the usual exports. Shapes, paths, text, groups, transforms,
// gradients, markers, <use> and simple <style> rules. Not drawn: filters, masks, clipping and pictures inside the SVG.

import (
	"encoding/xml"
	"image/color"
	"math"
	"strconv"
	"strings"

	"golang.org/x/image/colornames"
)

type svgNode struct {
	name string
	attr map[string]string
	kids []*svgNode
	text string // of a text node (name "")
}

type matrix [6]float64 // a b c d e f, as in SVG

func (m matrix) mul(n matrix) matrix {
	return matrix{m[0]*n[0] + m[2]*n[1], m[1]*n[0] + m[3]*n[1], m[0]*n[2] + m[2]*n[3], m[1]*n[2] + m[3]*n[3],
		m[0]*n[4] + m[2]*n[5] + m[4], m[1]*n[4] + m[3]*n[5] + m[5]}
}

func (m matrix) on(x, y float64) pt { return pt{m[0]*x + m[2]*y + m[4], m[1]*x + m[3]*y + m[5]} }
func (m matrix) scale() float64     { return math.Sqrt(math.Abs(m[0]*m[3] - m[1]*m[2])) }

func (m matrix) inverse() matrix {
	d := m[0]*m[3] - m[1]*m[2]
	if d == 0 {
		return matrix{}
	}
	return matrix{m[3] / d, -m[1] / d, -m[2] / d, m[0] / d, (m[2]*m[5] - m[3]*m[4]) / d, (m[1]*m[4] - m[0]*m[5]) / d}
}

func (m matrix) path(ops []rop) []rop {
	out := make([]rop, len(ops))
	for i, o := range ops {
		out[i].kind = o.kind
		for k := 0; k < argCount(o.kind); k += 2 {
			p := m.on(o.d[k], o.d[k+1])
			out[i].d[k], out[i].d[k+1] = p[0], p[1]
		}
	}
	return out
}

var identity = matrix{1, 0, 0, 1, 0, 0}

type svgStyle struct {
	fill, stroke, color, family, anchor, cap string
	width, size, opacity, fillO, strokeO     float64
	dash                                     []float64
	even, bold, hidden                       bool
	marks                                    [3]string // start, mid, end
}

type svgDoc struct {
	p     *painter
	o     *list
	ids   map[string]*svgNode
	rules []cssRule
	depth int
}

type cssRule struct {
	sel   string
	props map[string]string
}

func parseSVG(src string) *svgNode {
	d := xml.NewDecoder(strings.NewReader(src))
	d.Strict = false
	d.Entity = xml.HTMLEntity
	top := &svgNode{name: "top"}
	stack := []*svgNode{top}
	for {
		t, err := d.Token()
		if err != nil {
			break
		}
		cur := stack[len(stack)-1]
		switch t := t.(type) {
		case xml.StartElement:
			n := &svgNode{name: t.Name.Local, attr: map[string]string{}}
			for _, a := range t.Attr {
				n.attr[a.Name.Local] = strings.TrimSpace(a.Value)
			}
			cur.kids = append(cur.kids, n)
			stack = append(stack, n)
		case xml.EndElement:
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			cur.kids = append(cur.kids, &svgNode{text: string(t)})
		}
	}
	for _, k := range top.kids {
		if k.name == "svg" {
			return k
		}
	}
	return nil
}

// svg draws the picture into a w × h box.
func (p *painter) svg(o *list, src string, w, h float64) bool {
	root := parseSVG(src)
	if root == nil {
		return false
	}
	d := &svgDoc{p: p, o: o, ids: map[string]*svgNode{}}
	d.index(root)
	vb := numbers(root.attr["viewBox"])
	if len(vb) < 4 || vb[2] <= 0 || vb[3] <= 0 {
		vb = []float64{0, 0, or(px(root.attr["width"], 0, 16), w), or(px(root.attr["height"], 0, 16), h)}
	}
	k := math.Min(w/vb[2], h/vb[3])
	m := matrix{k, 0, 0, k, (w-vb[2]*k)/2 - vb[0]*k, (h-vb[3]*k)/2 - vb[1]*k}
	st := d.style(root, svgStyle{fill: "black", stroke: "none", color: "black", width: 1, size: 16, opacity: 1, fillO: 1, strokeO: 1, anchor: "start"})
	for _, n := range root.kids {
		d.node(n, st, m)
	}
	return true
}

func (d *svgDoc) index(n *svgNode) {
	if id := n.attr["id"]; id != "" {
		d.ids[id] = n
	}
	for _, k := range n.kids {
		if n.name == "style" {
			d.css(k.text)
		}
		d.index(k)
	}
}

func (d *svgDoc) css(s string) {
	for _, r := range strings.Split(s, "}") {
		sel, body, ok := strings.Cut(r, "{")
		if !ok {
			continue
		}
		for _, one := range strings.Split(sel, ",") {
			d.rules = append(d.rules, cssRule{strings.TrimSpace(one), declarations(body)})
		}
	}
}

func declarations(s string) map[string]string {
	out := map[string]string{}
	for _, p := range strings.Split(s, ";") {
		if k, v, ok := strings.Cut(p, ":"); ok {
			out[strings.TrimSpace(k)] = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(v), "!important"))
		}
	}
	return out
}

func (d *svgDoc) style(n *svgNode, s svgStyle) svgStyle {
	set := func(get func(string) string) {
		str := func(k string, to *string) {
			if v := get(k); v != "" && v != "inherit" {
				*to = v
			}
		}
		num := func(k string, to *float64, full float64) {
			if v := get(k); v != "" && v != "inherit" {
				*to = px(v, full, s.size)
			}
		}
		num("font-size", &s.size, s.size)
		str("color", &s.color)
		str("fill", &s.fill)
		str("stroke", &s.stroke)
		str("font-family", &s.family)
		str("text-anchor", &s.anchor)
		str("stroke-linecap", &s.cap)
		num("stroke-width", &s.width, 100)
		num("fill-opacity", &s.fillO, 1)
		num("stroke-opacity", &s.strokeO, 1)
		str("marker-start", &s.marks[0])
		str("marker-mid", &s.marks[1])
		str("marker-end", &s.marks[2])
		if v := get("marker"); v != "" {
			s.marks = [3]string{v, v, v}
		}
		if v := get("stroke-dasharray"); v != "" {
			s.dash = numbers(v)
		}
		if v := get("fill-rule"); v != "" {
			s.even = v == "evenodd"
		}
		if v := get("font-weight"); v != "" {
			w, _ := strconv.Atoi(v)
			s.bold = v == "bold" || v == "bolder" || w >= 600
		}
		if v := get("visibility"); v != "" {
			s.hidden = v != "visible"
		}
	}
	opacity := 1.0
	shown := true
	each := func(get func(string) string) {
		set(get)
		if v := get("opacity"); v != "" {
			opacity = px(v, 1, 1)
		}
		if v := get("display"); v != "" {
			shown = v != "none"
		}
	}
	each(func(k string) string { return n.attr[k] })
	classes := strings.Fields(n.attr["class"])
	for _, r := range d.rules {
		hit := r.sel == n.name || r.sel == "*" || r.sel == "#"+n.attr["id"]
		for _, c := range classes {
			hit = hit || r.sel == "."+c || r.sel == n.name+"."+c
		}
		if hit {
			each(func(k string) string { return r.props[k] })
		}
	}
	if v := n.attr["style"]; v != "" {
		props := declarations(v)
		each(func(k string) string { return props[k] })
	}
	s.opacity *= opacity // of a group: mixed into each part, which differs only where parts overlap
	s.hidden = s.hidden || !shown
	return s
}

func (d *svgDoc) node(n *svgNode, s svgStyle, m matrix) {
	if n.name == "" || d.depth > 40 {
		return
	}
	d.depth++
	defer func() { d.depth-- }()
	if t := n.attr["transform"]; t != "" {
		m = m.mul(transform(t))
	}
	s = d.style(n, s)
	if s.hidden && n.name != "g" {
		return
	}
	a := func(k string) float64 { return px(n.attr[k], 0, s.size) }
	switch n.name {
	case "g", "a", "svg", "switch":
		if n.name == "svg" {
			m = m.mul(matrix{1, 0, 0, 1, a("x"), a("y")})
		}
		for _, k := range n.kids {
			d.node(k, s, m)
		}
	case "use":
		to := d.ids[strings.TrimPrefix(n.attr["href"], "#")]
		if to == nil {
			return
		}
		m = m.mul(matrix{1, 0, 0, 1, a("x"), a("y")})
		if to.name == "symbol" {
			if vb := numbers(to.attr["viewBox"]); len(vb) == 4 && a("width") > 0 && vb[2] > 0 {
				k := a("width") / vb[2]
				m = m.mul(matrix{k, 0, 0, k, -vb[0] * k, -vb[1] * k})
			}
			s = d.style(to, s)
			for _, k := range to.kids {
				d.node(k, s, m)
			}
			return
		}
		d.node(to, s, m)
	case "text":
		d.words(n, s, m)
	case "path":
		d.shape(svgPath(n.attr["d"]), s, m)
	case "rect":
		w, h, rx, ry := a("width"), a("height"), a("rx"), a("ry")
		if rx == 0 {
			rx = ry
		}
		if ry == 0 {
			ry = rx
		}
		rx, ry = math.Min(rx, w/2), math.Min(ry, h/2)
		x, y := a("x"), a("y")
		if w <= 0 || h <= 0 {
			return
		}
		if rx <= 0 {
			d.shape([]rop{move(x, y), line(x+w, y), line(x+w, y+h), line(x, y+h), shut()}, s, m)
			return
		}
		const c = 1 - 0.5523
		d.shape([]rop{move(x+rx, y), line(x+w-rx, y), bez(x+w-rx*c, y, x+w, y+ry*c, x+w, y+ry), line(x+w, y+h-ry), bez(x+w, y+h-ry*c, x+w-rx*c, y+h, x+w-rx, y+h),
			line(x+rx, y+h), bez(x+rx*c, y+h, x, y+h-ry*c, x, y+h-ry), line(x, y+ry), bez(x, y+ry*c, x+rx*c, y, x+rx, y), shut()}, s, m)
	case "circle", "ellipse":
		rx, ry := a("rx"), a("ry")
		if n.name == "circle" {
			rx, ry = a("r"), a("r")
		}
		if rx > 0 && ry > 0 {
			d.shape(oval(a("cx"), a("cy"), rx, ry), s, m)
		}
	case "line":
		d.shape([]rop{move(a("x1"), a("y1")), line(a("x2"), a("y2"))}, s, m)
	case "polyline", "polygon":
		ps := numbers(n.attr["points"])
		var ops []rop
		for i := 0; i+1 < len(ps); i += 2 {
			ops = append(ops, line(ps[i], ps[i+1]))
		}
		if len(ops) == 0 {
			return
		}
		ops[0].kind = 'M'
		if n.name == "polygon" {
			ops = append(ops, shut())
		}
		d.shape(ops, s, m)
	}
}

func oval(cx, cy, rx, ry float64) []rop {
	const k = 0.5523
	return []rop{move(cx+rx, cy), bez(cx+rx, cy+k*ry, cx+k*rx, cy+ry, cx, cy+ry), bez(cx-k*rx, cy+ry, cx-rx, cy+k*ry, cx-rx, cy),
		bez(cx-rx, cy-k*ry, cx-k*rx, cy-ry, cx, cy-ry), bez(cx+k*rx, cy-ry, cx+rx, cy-k*ry, cx+rx, cy), shut()}
}

func (d *svgDoc) shape(ops []rop, s svgStyle, m matrix) {
	if len(ops) == 0 {
		return
	}
	out := m.path(ops)
	if c, g, ok := d.paint(s.fill, s, s.fillO, ops, m); ok {
		d.o.add(prim{kind: 'F', ops: out, c: c, grad: g, even: s.even})
	}
	if c, g, ok := d.paint(s.stroke, s, s.strokeO, ops, m); ok && s.width > 0 {
		k := m.scale()
		sum := 0.0
		for _, v := range s.dash {
			sum += v
		}
		if sum > 0 {
			dash := make([]float64, 0, 2*len(s.dash))
			for range 1 + len(s.dash)%2 { // an odd list is used twice
				for _, v := range s.dash {
					dash = append(dash, v*k)
				}
			}
			out = dashed(out, dash)
		}
		d.o.add(prim{kind: 'S', ops: out, width: s.width * k, c: c, grad: g, round: s.cap == "round"})
	}
	if s.marks != [3]string{} {
		d.markers(ops, s, m)
	}
}

// paint reads a colour or a gradient.
func (d *svgDoc) paint(v string, s svgStyle, alpha float64, ops []rop, m matrix) (color.NRGBA, *gradient, bool) {
	if id, ok := strings.CutPrefix(v, "url("); ok {
		id, rest, _ := strings.Cut(id, ")")
		n := d.ids[strings.Trim(id, `#"' `)]
		if n != nil && (n.name == "linearGradient" || n.name == "radialGradient") {
			if g := d.gradient(n, s, ops, m); g != nil {
				return color.NRGBA{A: uint8(255 * math.Max(0, math.Min(1, alpha*s.opacity)))}, g, true
			}
		}
		v = or(strings.TrimSpace(rest), "none")
	}
	if v == "currentColor" {
		v = s.color
	}
	c, ok := cssColor(v)
	c.A = uint8(math.Round(float64(c.A) * math.Max(0, math.Min(1, alpha*s.opacity))))
	return c, nil, ok && c.A > 0
}

func cssColor(v string) (color.NRGBA, bool) {
	v = strings.ToLower(strings.TrimSpace(v))
	switch v {
	case "", "none", "transparent":
		return color.NRGBA{}, false
	}
	if h, ok := strings.CutPrefix(v, "#"); ok {
		if len(h) == 3 || len(h) == 4 {
			long := ""
			for _, c := range h {
				long += string(c) + string(c)
			}
			h = long
		}
		if len(h) == 8 {
			c := hex(h[:6])
			a, _ := strconv.ParseUint(h[6:], 16, 8)
			c.A = uint8(a)
			return c, true
		}
		return hex(h), true
	}
	if i := strings.IndexByte(v, '('); i > 0 && strings.HasPrefix(v, "rgb") {
		var n [4]float64
		n[3] = 1
		for k, f := range strings.FieldsFunc(strings.TrimSuffix(v[i+1:], ")"), func(r rune) bool { return strings.ContainsRune(" ,/", r) }) {
			if k < 3 {
				n[k] = px(f, 255, 1)
			} else if k == 3 {
				n[3] = px(f, 1, 1)
			}
		}
		b := func(v float64) uint8 { return uint8(math.Max(0, math.Min(255, math.Round(v)))) }
		return color.NRGBA{b(n[0]), b(n[1]), b(n[2]), b(n[3] * 255)}, true
	}
	if c, ok := colornames.Map[v]; ok {
		return color.NRGBA{c.R, c.G, c.B, c.A}, true
	}
	return color.NRGBA{A: 255}, true
}

func (d *svgDoc) markers(ops []rop, s svgStyle, m matrix) {
	type stop struct {
		p       pt
		in, out pt // directions
	}
	var at []stop
	var cur, first pt
	add := func(to, a, b pt) { // a: leaving direction of cur, b: arriving direction at to
		if n := len(at); n > 0 {
			at[n-1].out = a
		}
		at = append(at, stop{to, b, b})
		cur = to
	}
	dir := func(a, b pt) pt { return pt{b[0] - a[0], b[1] - a[1]} }
	for _, o := range ops {
		switch o.kind {
		case 'M':
			cur = pt{o.d[0], o.d[1]}
			first = cur
			at = append(at, stop{p: cur})
		case 'L':
			to := pt{o.d[0], o.d[1]}
			add(to, dir(cur, to), dir(cur, to))
		case 'Q':
			c, to := pt{o.d[0], o.d[1]}, pt{o.d[2], o.d[3]}
			add(to, dir(cur, c), dir(c, to))
		case 'C':
			c, e, to := pt{o.d[0], o.d[1]}, pt{o.d[2], o.d[3]}, pt{o.d[4], o.d[5]}
			add(to, dir(cur, c), dir(e, to))
		case 'Z':
			add(first, dir(cur, first), dir(cur, first))
		}
	}
	for i, q := range at {
		which, v := 1, q.in
		if i == 0 {
			which, v = 0, q.out
		} else if i == len(at)-1 {
			which = 2
		}
		id := strings.Trim(strings.TrimSuffix(strings.TrimPrefix(s.marks[which], "url("), ")"), `#"' `)
		n := d.ids[id]
		if n == nil || n.name != "marker" {
			continue
		}
		angle := px(n.attr["orient"], 0, 1) * math.Pi / 180
		if o := n.attr["orient"]; strings.HasPrefix(o, "auto") {
			angle = math.Atan2(v[1], v[0])
			if which == 0 && o == "auto-start-reverse" {
				angle += math.Pi
			}
		}
		w, h, k := or(px(n.attr["markerWidth"], 0, 1), 3), or(px(n.attr["markerHeight"], 0, 1), 3), 1.0
		if n.attr["markerUnits"] != "userSpaceOnUse" {
			k = s.width
		}
		sin, cos := math.Sincos(angle)
		mm := m.mul(matrix{cos * k, sin * k, -sin * k, cos * k, q.p[0], q.p[1]})
		if vb := numbers(n.attr["viewBox"]); len(vb) == 4 && vb[2] > 0 && vb[3] > 0 {
			f := math.Min(w/vb[2], h/vb[3])
			mm = mm.mul(matrix{f, 0, 0, f, 0, 0})
		}
		mm = mm.mul(matrix{1, 0, 0, 1, -px(n.attr["refX"], 0, 1), -px(n.attr["refY"], 0, 1)})
		st := d.style(n, svgStyle{fill: "black", stroke: "none", color: s.color, width: 1, size: 16, opacity: s.opacity, fillO: 1, strokeO: 1, anchor: "start"})
		for _, c := range n.kids {
			d.node(c, st, mm)
		}
	}
}

// ---------- text ----------

func (d *svgDoc) words(n *svgNode, s svgStyle, m matrix) {
	type run struct {
		s     string
		style svgStyle
		w     float64
		dx    float64
		y     float64
	}
	var runs []run
	x, y := px(first(n.attr["x"]), 0, s.size), px(first(n.attr["y"]), 0, s.size)+px(first(n.attr["dy"]), 0, s.size)
	x += px(first(n.attr["dx"]), 0, s.size)
	k, angle := m.scale(), math.Atan2(m[1], m[0])
	flush := func() {
		total := 0.0
		for i, r := range runs {
			if i == len(runs)-1 {
				trimmed := strings.TrimRight(r.s, " ")
				_, w := d.p.text.lineIn(r.style.family, trimmed, r.style.bold)
				runs[i].s, runs[i].w = trimmed, w*r.style.size
			}
			total += runs[i].w + r.dx
		}
		at := x
		if len(runs) > 0 {
			switch runs[0].style.anchor {
			case "middle":
				at -= total / 2
			case "end":
				at -= total
			}
		}
		for _, r := range runs {
			at += r.dx
			gs, _ := d.p.text.lineIn(r.style.family, r.s, r.style.bold)
			if c, _, ok := d.paint(r.style.fill, r.style, r.style.fillO, nil, m); ok && len(gs) > 0 {
				if c.A > 0 {
					q := m.on(at, r.y)
					d.o.add(prim{kind: 'T', text: gs, x: q[0], y: q[1], size: r.style.size * k, turn: angle, c: c})
				}
			}
			at += r.w
		}
		x, runs = at, nil
	}
	var walk func(n *svgNode, s svgStyle)
	dx := 0.0
	walk = func(n *svgNode, s svgStyle) {
		for _, c := range n.kids {
			if c.name == "" {
				t := strings.Join(strings.FieldsFunc(c.text, func(r rune) bool { return r == ' ' || r == '\n' || r == '\t' || r == '\r' }), " ")
				if t != "" && strings.ContainsAny(c.text[:1], " \n\t") && len(runs) > 0 && !strings.HasSuffix(runs[len(runs)-1].s, " ") {
					t = " " + t
				}
				if t != "" && strings.ContainsAny(c.text[len(c.text)-1:], " \n\t") {
					t += " "
				}
				if t != "" && !s.hidden {
					_, w := d.p.text.lineIn(s.family, t, s.bold)
					runs = append(runs, run{t, s, w * s.size, dx, y})
					dx = 0
				}
				continue
			}
			if c.name != "tspan" && c.name != "a" {
				continue
			}
			cs := d.style(c, s)
			if v, ok := c.attr["x"]; ok {
				flush()
				x = px(first(v), 0, cs.size)
			}
			if v, ok := c.attr["y"]; ok {
				y = px(first(v), 0, cs.size)
			}
			y += px(first(c.attr["dy"]), 0, cs.size)
			dx += px(first(c.attr["dx"]), 0, cs.size)
			walk(c, cs)
		}
	}
	walk(n, s)
	flush()
}

func first(s string) string {
	if i := strings.IndexAny(s, " ,"); i >= 0 {
		return s[:i]
	}
	return s
}

// ---------- gradients ----------

type gradient struct {
	m      matrix // from the element's coordinates to the gradient's own
	radial bool
	x1, y1 float64
	x2, y2 float64 // radial: x1, y1 the centre, x2 the radius
	at     []float64
	c      []color.NRGBA
	spread string
}

func (d *svgDoc) gradient(n *svgNode, s svgStyle, ops []rop, m matrix) *gradient {
	attr := func(k string) string {
		for x, i := n, 0; x != nil && i < 8; i++ {
			if v, ok := x.attr[k]; ok {
				return v
			}
			x = d.ids[strings.TrimPrefix(x.attr["href"], "#")]
		}
		return ""
	}
	g := &gradient{radial: n.name == "radialGradient", spread: attr("spreadMethod")}
	box := attr("gradientUnits") != "userSpaceOnUse"
	num := func(k, none string) float64 { return px(or(attr(k), none), 1, 1) }
	if g.radial {
		g.x1, g.y1, g.x2 = num("cx", "50%"), num("cy", "50%"), num("r", "50%")
	} else {
		g.x1, g.y1, g.x2, g.y2 = num("x1", "0"), num("y1", "0"), num("x2", "100%"), num("y2", "0")
	}
	own := identity
	if box {
		x0, y0, x1, y1 := extent(ops, func(x, y float64) pt { return pt{x, y} })
		if !(x1 > x0 && y1 > y0) {
			return nil
		}
		own = matrix{x1 - x0, 0, 0, y1 - y0, x0, y0}
	}
	if t := attr("gradientTransform"); t != "" {
		own = own.mul(transform(t))
	}
	g.m = m.mul(own).inverse()
	for x, i := n, 0; x != nil && len(g.c) == 0 && i < 8; i++ {
		for _, k := range x.kids {
			if k.name != "stop" {
				continue
			}
			props := declarations(k.attr["style"])
			get := func(p, none string) string { return or(or(props[p], k.attr[p]), none) }
			v := get("stop-color", "black")
			if v == "currentColor" {
				v = s.color
			}
			c, _ := cssColor(v)
			c.A = uint8(float64(c.A) * px(get("stop-opacity", "1"), 1, 1))
			at := px(k.attr["offset"], 1, 1)
			if l := len(g.at); l > 0 {
				at = math.Max(at, g.at[l-1])
			}
			g.at, g.c = append(g.at, at), append(g.c, c)
		}
		x = d.ids[strings.TrimPrefix(x.attr["href"], "#")]
	}
	if len(g.c) == 0 {
		return nil
	}
	return g
}

// colorAt is the colour at a point of the element.
func (g *gradient) colorAt(x, y float64) color.NRGBA {
	p := g.m.on(x, y)
	var t float64
	if g.radial {
		t = math.Hypot(p[0]-g.x1, p[1]-g.y1) / or(g.x2, 1e-9)
	} else {
		v := pt{g.x2 - g.x1, g.y2 - g.y1}
		t = ((p[0]-g.x1)*v[0] + (p[1]-g.y1)*v[1]) / or(dot(v, v), 1e-9)
	}
	switch g.spread {
	case "repeat":
		t -= math.Floor(t)
	case "reflect":
		if t = math.Mod(math.Abs(t), 2); t > 1 {
			t = 2 - t
		}
	}
	if t <= g.at[0] {
		return g.c[0]
	}
	for i := 1; i < len(g.at); i++ {
		if t < g.at[i] {
			k := (t - g.at[i-1]) / (g.at[i] - g.at[i-1])
			a, b := g.c[i-1], g.c[i]
			mix := func(a, b uint8) uint8 { return uint8(float64(a) + (float64(b)-float64(a))*k + 0.5) }
			return color.NRGBA{mix(a.R, b.R), mix(a.G, b.G), mix(a.B, b.B), mix(a.A, b.A)}
		}
	}
	return g.c[len(g.c)-1]
}

// ---------- numbers, transforms, paths ----------

// px reads a length; full is what 100 % means, em the font size.
func px(s string, full, em float64) float64 {
	s = strings.TrimSpace(s)
	i := len(s)
	for i > 0 && !(s[i-1] >= '0' && s[i-1] <= '9' || s[i-1] == '.') {
		i--
	}
	v, _ := strconv.ParseFloat(s[:i], 64)
	switch strings.TrimSpace(s[i:]) {
	case "%":
		return v / 100 * full
	case "em", "rem":
		return v * em
	case "pt":
		return v * 4 / 3
	case "mm":
		return v * 96 / 25.4
	case "cm":
		return v * 96 / 2.54
	case "in":
		return v * 96
	}
	return v
}

type scanner struct {
	s string
	i int
}

func (c *scanner) skip() {
	for c.i < len(c.s) && strings.IndexByte(" ,\t\r\n", c.s[c.i]) >= 0 {
		c.i++
	}
}

func (c *scanner) number() (float64, bool) {
	c.skip()
	start, dot, exp := c.i, false, false
	for ; c.i < len(c.s); c.i++ {
		b := c.s[c.i]
		switch {
		case b >= '0' && b <= '9':
		case (b == '-' || b == '+') && (c.i == start || c.s[c.i-1] == 'e' || c.s[c.i-1] == 'E'):
		case b == '.' && !dot && !exp:
			dot = true
		case (b == 'e' || b == 'E') && !exp && c.i > start:
			exp = true
		default:
			v, err := strconv.ParseFloat(c.s[start:c.i], 64)
			return v, err == nil
		}
	}
	v, err := strconv.ParseFloat(c.s[start:c.i], 64)
	return v, err == nil
}

// flag reads the 0 or 1 of an arc: they may stand without a space.
func (c *scanner) flag() (bool, bool) {
	c.skip()
	if c.i < len(c.s) && (c.s[c.i] == '0' || c.s[c.i] == '1') {
		c.i++
		return c.s[c.i-1] == '1', true
	}
	return false, false
}

func numbers(s string) (out []float64) {
	c := scanner{s: s}
	for {
		v, ok := c.number()
		if !ok {
			return out
		}
		out = append(out, v)
		if c.i < len(s) && (s[c.i] == '%' || s[c.i] == 'p') { // "10%", "4px"
			for c.i < len(s) && strings.IndexByte(" ,", s[c.i]) < 0 {
				c.i++
			}
		}
	}
}

func transform(s string) matrix {
	m := identity
	for {
		name, rest, ok := strings.Cut(s, "(")
		if !ok {
			return m
		}
		args, after, _ := strings.Cut(rest, ")")
		s = after
		v := numbers(args)
		n := len(v)
		v = append(v, 0, 0, 0, 0, 0, 0)
		switch strings.Trim(name, " ,\t\r\n") {
		case "translate":
			m = m.mul(matrix{1, 0, 0, 1, v[0], v[1]})
		case "scale":
			if n < 2 {
				v[1] = v[0]
			}
			m = m.mul(matrix{v[0], 0, 0, v[1], 0, 0})
		case "rotate":
			sin, cos := math.Sincos(v[0] * math.Pi / 180)
			m = m.mul(matrix{1, 0, 0, 1, v[1], v[2]}).mul(matrix{cos, sin, -sin, cos, 0, 0}).mul(matrix{1, 0, 0, 1, -v[1], -v[2]})
		case "skewX":
			m = m.mul(matrix{1, 0, math.Tan(v[0] * math.Pi / 180), 1, 0, 0})
		case "skewY":
			m = m.mul(matrix{1, math.Tan(v[0] * math.Pi / 180), 0, 1, 0, 0})
		case "matrix":
			m = m.mul(matrix{v[0], v[1], v[2], v[3], v[4], v[5]})
		}
	}
}

func svgPath(s string) (out []rop) {
	c := scanner{s: s}
	var cur, start, ctrl pt
	var cmd, last byte
	for {
		c.skip()
		if c.i >= len(s) {
			return
		}
		if b := s[c.i]; b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z' {
			cmd = b
			c.i++
		} else if cmd == 'M' {
			cmd = 'L'
		} else if cmd == 'm' {
			cmd = 'l'
		} else if cmd == 0 || cmd == 'z' || cmd == 'Z' {
			return
		}
		rel := cmd >= 'a'
		up := cmd &^ 0x20
		ok := true
		num := func() float64 {
			v, good := c.number()
			ok = ok && good
			return v
		}
		point := func() pt {
			p := pt{num(), num()}
			if rel {
				p = pt{p[0] + cur[0], p[1] + cur[1]}
			}
			return p
		}
		var next rop
		to, k := cur, cur
		switch up {
		case 'M':
			to = point()
			start = to
			next = move(to[0], to[1])
		case 'L':
			to = point()
			next = line(to[0], to[1])
		case 'H', 'V':
			i, v := 0, num()
			if up == 'V' {
				i = 1
			}
			if rel {
				v += cur[i]
			}
			to[i] = v
			next = line(to[0], to[1])
		case 'C', 'S':
			a := cur
			if up == 'C' {
				a = point()
			} else if last == 'C' || last == 'S' {
				a = pt{2*cur[0] - ctrl[0], 2*cur[1] - ctrl[1]}
			}
			k = point()
			to = point()
			next = bez(a[0], a[1], k[0], k[1], to[0], to[1])
		case 'Q', 'T':
			if up == 'Q' {
				k = point()
			} else if last == 'Q' || last == 'T' {
				k = pt{2*cur[0] - ctrl[0], 2*cur[1] - ctrl[1]}
			}
			to = point()
			next = quad(k[0], k[1], to[0], to[1])
		case 'A':
			rx, ry, turn := num(), num(), num()
			large, g1 := c.flag()
			sweep, g2 := c.flag()
			ok = ok && g1 && g2
			if to = point(); ok {
				out = append(out, arc(cur, to, rx, ry, turn*math.Pi/180, large, sweep)...)
			}
		case 'Z':
			to = start
			next = shut()
		default:
			return
		}
		if !ok {
			return
		}
		if up != 'A' {
			out = append(out, next)
		}
		cur, ctrl, last = to, k, up
	}
}

// arc turns an SVG arc into curves (the conversion of the SVG specification, appendix F.6).
func arc(a, b pt, rx, ry, turn float64, large, sweep bool) []rop {
	rx, ry = math.Abs(rx), math.Abs(ry)
	if rx == 0 || ry == 0 || a == b {
		return []rop{line(b[0], b[1])}
	}
	sin, cos := math.Sincos(turn)
	dx, dy := (a[0]-b[0])/2, (a[1]-b[1])/2
	x, y := cos*dx+sin*dy, -sin*dx+cos*dy
	if l := x*x/(rx*rx) + y*y/(ry*ry); l > 1 {
		rx, ry = rx*math.Sqrt(l), ry*math.Sqrt(l)
	}
	k := math.Sqrt(math.Max(0, (rx*rx*ry*ry-rx*rx*y*y-ry*ry*x*x)/(rx*rx*y*y+ry*ry*x*x)))
	if large == sweep {
		k = -k
	}
	cx, cy := k*rx*y/ry, -k*ry*x/rx
	t := math.Atan2((y-cy)/ry, (x-cx)/rx)
	d := math.Atan2((-y-cy)/ry, (-x-cx)/rx) - t
	if sweep && d < 0 {
		d += 2 * math.Pi
	} else if !sweep && d > 0 {
		d -= 2 * math.Pi
	}
	m := matrix{cos * rx, sin * rx, -sin * ry, cos * ry, cos*cx - sin*cy + (a[0]+b[0])/2, sin*cx + cos*cy + (a[1]+b[1])/2}
	n := int(math.Ceil(math.Abs(d) / (math.Pi / 2)))
	h := 4.0 / 3 * math.Tan(d/float64(n)/4)
	var out []rop
	for i := range n {
		s0, c0 := math.Sincos(t + d*float64(i)/float64(n))
		s1, c1 := math.Sincos(t + d*float64(i+1)/float64(n))
		p, q, r := m.on(c0-h*s0, s0+h*c0), m.on(c1+h*s1, s1-h*c1), m.on(c1, s1)
		out = append(out, bez(p[0], p[1], q[0], q[1], r[0], r[1]))
	}
	return out
}
