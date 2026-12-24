package main

// rough.go: the hand-drawn look, a port of the parts of rough.js the board uses. The same
// seed must give the same wobble as the original, so every random number is drawn in the same order (recorded_test.go
// compares with its recorded answers). rough.js is MIT, Copyright (c) 2019 Preet Shihn: see THIRD_PARTY.md.

import (
	"math"
	"slices"
	"sort"
)

type pt = [2]float64

// rop is one path operation: 'M' move, 'L' line, 'C' cubic curve.
type rop struct {
	kind byte
	d    [6]float64
}

type setKind int

const (
	setPath   setKind = iota // stroked outline
	setFill                  // filled area
	setSketch                // hachure lines
)

type opset struct {
	kind setKind
	ops  []rop
}

type rng struct{ seed int32 }

func (r *rng) next() float64 {
	r.seed *= 48271
	return float64(r.seed&math.MaxInt32) / (1 << 31)
}

const maxOffset = 2.0 // rough's maxRandomnessOffset

type roughOpts struct {
	seed         int64
	rand         *rng // shared by copies, as in rough.js
	roughness    float64
	single       bool // disableMultiStroke
	fill         bool
	fillStyle    string // solid | hachure | cross-hatch
	hachureAngle float64
	hachureGap   float64
}

func (o roughOpts) again() roughOpts { // rough's cloneOptionsAlterSeed
	if o.seed != 0 {
		o.seed++
	}
	o.rand = &rng{int32(o.seed)}
	return o
}

func (o *roughOpts) between(a, b, gain float64) float64 {
	return o.roughness * gain * (o.rand.next()*(b-a) + a)
}
func (o *roughOpts) offset(x, gain float64) float64 { return o.between(-x, x, gain) }

func move(x, y float64) rop { return rop{'M', [6]float64{x, y}} }
func line(x, y float64) rop { return rop{'L', [6]float64{x, y}} }

// stroke1 is one wobbly pass of a line; the ends stay exact (preserveVertices).
func (o *roughOpts) stroke1(x1, y1, x2, y2 float64, overlay bool) []rop {
	sq := (x1-x2)*(x1-x2) + (y1-y2)*(y1-y2)
	length := math.Sqrt(sq)
	gain := 1.0
	switch {
	case length < 200:
	case length > 500:
		gain = 0.4
	default:
		gain = -0.0016668*length + 1.233334
	}
	off := maxOffset
	if off*off*100 > sq {
		off = length / 10
	}
	at := 0.2 + 0.2*o.rand.next()
	mx := maxOffset * (y2 - y1) / 200
	my := maxOffset * (x1 - x2) / 200
	mx = o.offset(mx, gain)
	my = o.offset(my, gain)
	r := off
	if overlay {
		r = off / 2
	}
	c := rop{kind: 'C'}
	c.d[0] = mx + x1 + (x2-x1)*at + o.offset(r, gain)
	c.d[1] = my + y1 + (y2-y1)*at + o.offset(r, gain)
	c.d[2] = mx + x1 + 2*(x2-x1)*at + o.offset(r, gain)
	c.d[3] = my + y1 + 2*(y2-y1)*at + o.offset(r, gain)
	c.d[4], c.d[5] = x2, y2
	return []rop{move(x1, y1), c}
}

func (o *roughOpts) line(x1, y1, x2, y2 float64, filling bool) []rop {
	out := o.stroke1(x1, y1, x2, y2, false)
	if o.single && !filling {
		return out
	}
	return append(out, o.stroke1(x1, y1, x2, y2, true)...)
}

func (o *roughOpts) polyline(ps []pt, closed bool) opset {
	var out []rop
	n := len(ps)
	if n == 2 {
		return opset{setPath, o.line(ps[0][0], ps[0][1], ps[1][0], ps[1][1], false)}
	}
	if n < 2 {
		return opset{}
	}
	for i := range n - 1 {
		out = append(out, o.line(ps[i][0], ps[i][1], ps[i+1][0], ps[i+1][1], false)...)
	}
	if closed {
		out = append(out, o.line(ps[n-1][0], ps[n-1][1], ps[0][0], ps[0][1], false)...)
	}
	return opset{setPath, out}
}

func (o *roughOpts) solid(polys [][]pt) opset {
	var out []rop
	for _, p := range polys {
		if len(p) < 3 {
			continue
		}
		for i, q := range p {
			x := q[0] + o.offset(maxOffset, 1)
			y := q[1] + o.offset(maxOffset, 1)
			if i == 0 {
				out = append(out, move(x, y))
			} else {
				out = append(out, line(x, y))
			}
		}
	}
	return opset{setFill, out}
}

func (o *roughOpts) fillPolygons(polys [][]pt) opset {
	if o.fillStyle == "solid" {
		return o.solid(polys)
	}
	out := o.hachure(polys, o.hachureAngle)
	if o.fillStyle == "cross-hatch" {
		out = append(out, o.hachure(polys, o.hachureAngle+90)...)
	}
	return opset{setSketch, out}
}

func rotate(p, c pt, rad float64) pt {
	s, k := math.Sincos(rad)
	dx, dy := p[0]-c[0], p[1]-c[1]
	return pt{dx*k - dy*s + c[0], dx*s + dy*k + c[1]}
}

func jsRound(v float64) float64 { return math.Floor(v + 0.5) }

func (o *roughOpts) hachure(polys [][]pt, angle float64) []rop {
	gap := jsRound(math.Max(o.hachureGap, 0.1))
	step := 1.0
	if o.roughness >= 1 && o.rand.next() > 0.7 {
		step = gap
	}
	if step == 0 {
		step = 1
	}
	rad := math.Pi / 180 * (angle + 90)
	turned := make([][]pt, len(polys))
	for i, p := range polys {
		for _, q := range p {
			turned[i] = append(turned[i], rotate(q, pt{}, rad))
		}
	}
	var out []rop
	for _, l := range scanLines(turned, math.Max(gap, 0.1), step) {
		a, b := rotate(l[0], pt{}, -rad), rotate(l[1], pt{}, -rad)
		out = append(out, o.line(a[0], a[1], b[0], b[1], true)...)
	}
	return out
}

type scanEdge struct{ ymin, ymax, x, slope float64 }

func scanLines(polys [][]pt, gap, step float64) [][2]pt {
	var edges []*scanEdge
	for _, p := range polys {
		if len(p) == 0 {
			continue
		}
		if p[0] != p[len(p)-1] {
			p = append(slices.Clone(p), p[0])
		}
		if len(p) <= 2 {
			continue
		}
		for i := range len(p) - 1 {
			a, b := p[i], p[i+1]
			if a[1] == b[1] {
				continue
			}
			x := b[0]
			if a[1] < b[1] {
				x = a[0]
			}
			edges = append(edges, &scanEdge{math.Min(a[1], b[1]), math.Max(a[1], b[1]), x, (b[0] - a[0]) / (b[1] - a[1])})
		}
	}
	sort.SliceStable(edges, func(i, j int) bool {
		a, b := edges[i], edges[j]
		if a.ymin != b.ymin {
			return a.ymin < b.ymin
		}
		if a.x != b.x {
			return a.x < b.x
		}
		return a.ymax < b.ymax
	})
	if len(edges) == 0 {
		return nil
	}
	var out [][2]pt
	var active []*scanEdge
	y := edges[0].ymin
	for n := 0; len(active) > 0 || len(edges) > 0; n++ {
		k := 0
		for k < len(edges) && edges[k].ymin <= y {
			k++
		}
		active = append(active, edges[:k]...)
		edges = edges[k:]
		active = slices.DeleteFunc(active, func(e *scanEdge) bool { return e.ymax <= y })
		sort.SliceStable(active, func(i, j int) bool { return active[i].x < active[j].x })
		if step != 1 || math.Mod(float64(n), gap) == 0 {
			for i := 0; i+1 < len(active); i += 2 {
				out = append(out, [2]pt{{jsRound(active[i].x), y}, {jsRound(active[i+1].x), y}})
			}
		}
		y += step
		for _, e := range active {
			e.x += step * e.slope
		}
	}
	return out
}

// spline is a smooth curve through the points (first and last are only guides).
func (o *roughOpts) spline(p []pt) []rop {
	n := len(p)
	switch {
	case n > 3:
		out := []rop{move(p[1][0], p[1][1])}
		for i := 1; i+2 < n; i++ {
			out = append(out, rop{'C', [6]float64{
				p[i][0] + (p[i+1][0]-p[i-1][0])/6, p[i][1] + (p[i+1][1]-p[i-1][1])/6,
				p[i+1][0] + (p[i][0]-p[i+2][0])/6, p[i+1][1] + (p[i][1]-p[i+2][1])/6,
				p[i+1][0], p[i+1][1]}})
		}
		return out
	case n == 3:
		return []rop{move(p[1][0], p[1][1]), {'C', [6]float64{p[1][0], p[1][1], p[2][0], p[2][1], p[2][0], p[2][1]}}}
	case n == 2:
		return o.stroke1(p[0][0], p[0][1], p[1][0], p[1][1], true)
	}
	return nil
}

func (o *roughOpts) curvePass(ps []pt, off float64) []rop {
	near := func(p pt) pt {
		x := p[0] + o.offset(off, 1)
		return pt{x, p[1] + o.offset(off, 1)}
	}
	guide := []pt{near(ps[0]), near(ps[0])}
	for i := 1; i < len(ps); i++ {
		guide = append(guide, near(ps[i]))
		if i == len(ps)-1 {
			guide = append(guide, near(ps[i]))
		}
	}
	return o.spline(guide)
}

func (o *roughOpts) curveLine(ps []pt) []rop {
	out := o.curvePass(ps, 1+0.2*o.roughness)
	if !o.single {
		b := o.again()
		out = append(out, b.curvePass(ps, 1.5*(1+0.22*o.roughness))...)
	}
	return out
}

func (o *roughOpts) ring(cx, cy, rx, ry, inc, off, overlap float64) (all, core []pt) {
	if o.roughness == 0 {
		inc /= 4
		at := func(a float64) pt { return pt{cx + rx*math.Cos(a), cy + ry*math.Sin(a)} }
		all = append(all, at(-inc))
		for a := 0.0; a <= 2*math.Pi; a += inc {
			core = append(core, at(a))
			all = append(all, at(a))
		}
		return append(all, at(0), at(inc)), core
	}
	at := func(a, k float64) pt {
		x := o.offset(off, 1) + cx + k*rx*math.Cos(a)
		return pt{x, o.offset(off, 1) + cy + k*ry*math.Sin(a)}
	}
	start := o.offset(0.5, 1) - math.Pi/2
	all = append(all, at(start-inc, 0.9))
	for a := start; a < 2*math.Pi+start-0.01; a += inc {
		p := at(a, 1)
		core = append(core, p)
		all = append(all, p)
	}
	return append(all, at(start+2*math.Pi+0.5*overlap, 1), at(start+overlap, 0.98), at(start+0.5*overlap, 0.9)), core
}

// ---------- shapes ----------

func newRough(o roughOpts) *roughOpts {
	o.rand = &rng{int32(o.seed)}
	return &o
}

func (o *roughOpts) polygon(ps []pt) []opset {
	edge := o.polyline(ps, true)
	if !o.fill {
		return []opset{edge}
	}
	return []opset{o.fillPolygons([][]pt{ps}), edge}
}

func (o *roughOpts) rectangle(x, y, w, h float64) []opset {
	return o.polygon([]pt{{x, y}, {x + w, y}, {x + w, y + h}, {x, y + h}})
}

func (o *roughOpts) ellipse(cx, cy, w, h float64) []opset {
	size := math.Sqrt(2 * math.Pi * math.Sqrt((w/2*w/2+h/2*h/2)/2))
	inc := 2 * math.Pi / math.Ceil(math.Max(9, 9/math.Sqrt(200)*size))
	rx, ry := math.Abs(w/2), math.Abs(h/2)
	rx += o.offset(rx*0.05, 1)
	ry += o.offset(ry*0.05, 1)
	draw := func() ([]rop, []pt) {
		inner := o.between(0.4, 1, 1)
		all, core := o.ring(cx, cy, rx, ry, inc, 1, inc*o.between(0.1, inner, 1))
		out := o.spline(all)
		if !o.single && o.roughness != 0 {
			all, _ = o.ring(cx, cy, rx, ry, inc, 1.5, 0)
			out = append(out, o.spline(all)...)
		}
		return out, core
	}
	edge, core := draw()
	var out []opset
	if o.fill && o.fillStyle == "solid" {
		area, _ := draw()
		out = append(out, opset{setFill, area})
	} else if o.fill {
		out = append(out, o.fillPolygons([][]pt{core}))
	}
	return append(out, opset{setPath, edge})
}

func (o *roughOpts) curve(ps []pt) []opset {
	edge := opset{setPath, o.curveLine(ps)}
	if !o.fill {
		return []opset{edge}
	}
	if o.fillStyle == "solid" {
		return []opset{{setFill, oneContour(o.loose().curveLine(ps))}, edge}
	}
	var area []pt
	switch {
	case len(ps) < 3:
		area = ps
	case len(ps) == 3:
		area = flattenCubics(throughPoints([]pt{ps[0], ps[0], ps[1], ps[2]}), 10, (1+o.roughness)/2)
	default:
		area = flattenCubics(throughPoints(ps), 10, (1+o.roughness)/2)
	}
	return []opset{o.fillPolygons([][]pt{area}), edge}
}

// loose are the options a solid area is drawn with: one pass, a little rougher than the outline.
func (o *roughOpts) loose() *roughOpts {
	c := *o
	c.single = true
	if c.roughness != 0 {
		c.roughness += 0.8
	}
	return &c
}

func oneContour(ops []rop) []rop {
	out := ops[:0:0]
	for i, r := range ops {
		if i == 0 || r.kind != 'M' {
			out = append(out, r)
		}
	}
	return out
}

// path draws an SVG-like path of M, L, C, Q and Z operations.
func (o *roughOpts) path(p []rop) []opset {
	p = cubic(p)
	areas := pointsOnPath(p, (1+o.roughness)/2)
	edge := opset{setPath, o.pathLine(p)}
	if !o.fill {
		return []opset{edge}
	}
	if o.fillStyle == "solid" && len(areas) == 1 {
		return []opset{{setFill, oneContour(o.loose().pathLine(p))}, edge}
	}
	return []opset{o.fillPolygons(areas), edge}
}

func (o *roughOpts) pathLine(p []rop) []rop {
	var out []rop
	var first, cur pt
	for _, r := range p {
		switch r.kind {
		case 'M':
			cur = pt{r.d[0], r.d[1]}
			first = cur
		case 'L':
			out = append(out, o.line(cur[0], cur[1], r.d[0], r.d[1], false)...)
			cur = pt{r.d[0], r.d[1]}
		case 'C':
			n := 2
			if o.single {
				n = 1
			}
			for i := range n {
				off := maxOffset + 0.3*float64(i)
				c := rop{kind: 'C'}
				for k := range 4 {
					c.d[k] = r.d[k] + o.offset(off, 1)
				}
				c.d[4], c.d[5] = r.d[4], r.d[5]
				out = append(out, move(cur[0], cur[1]), c)
			}
			cur = pt{r.d[4], r.d[5]}
		case 'Z':
			out = append(out, o.line(cur[0], cur[1], first[0], first[1], false)...)
			cur = first
		}
	}
	return out
}

// cubic turns the quadratic curves into cubic ones.
func cubic(p []rop) []rop {
	out := make([]rop, 0, len(p))
	var cur, first pt
	for _, r := range p {
		switch r.kind {
		case 'Q':
			cx, cy, x, y := r.d[0], r.d[1], r.d[2], r.d[3]
			r = rop{'C', [6]float64{cur[0] + 2*(cx-cur[0])/3, cur[1] + 2*(cy-cur[1])/3, x + 2*(cx-x)/3, y + 2*(cy-y)/3, x, y}}
			cur = pt{x, y}
		case 'C':
			cur = pt{r.d[4], r.d[5]}
		case 'Z':
			cur = first
		default:
			cur = pt{r.d[0], r.d[1]}
			if r.kind == 'M' {
				first = cur
			}
		}
		out = append(out, r)
	}
	return out
}

func pointsOnPath(p []rop, distance float64) [][]pt {
	var out [][]pt
	var cur, bez []pt
	var first pt
	endCurve := func() {
		if len(bez) >= 4 {
			cur = append(cur, flattenCubics(bez, 1, 0)...)
		}
		bez = nil
	}
	endArea := func() {
		endCurve()
		if len(cur) > 0 {
			out = append(out, simplify(cur, distance, nil))
			cur = nil
		}
	}
	for _, r := range p {
		switch r.kind {
		case 'M':
			endArea()
			first = pt{r.d[0], r.d[1]}
			cur = append(cur, first)
		case 'L':
			endCurve()
			cur = append(cur, pt{r.d[0], r.d[1]})
		case 'C':
			if len(bez) == 0 {
				from := first
				if len(cur) > 0 {
					from = cur[len(cur)-1]
				}
				bez = append(bez, from)
			}
			bez = append(bez, pt{r.d[0], r.d[1]}, pt{r.d[2], r.d[3]}, pt{r.d[4], r.d[5]})
		case 'Z':
			endCurve()
			cur = append(cur, first)
		}
	}
	endArea()
	return out
}

// throughPoints are the bezier control points of a smooth curve through ps.
func throughPoints(ps []pt) []pt {
	p := []pt{ps[0], ps[0]}
	p = append(p, ps[1:]...)
	p = append(p, ps[len(ps)-1])
	out := []pt{p[0]}
	for i := 1; i+2 < len(p); i++ {
		out = append(out,
			pt{p[i][0] + (p[i+1][0]-p[i-1][0])/6, p[i][1] + (p[i+1][1]-p[i-1][1])/6},
			pt{p[i+1][0] + (p[i][0]-p[i+2][0])/6, p[i+1][1] + (p[i][1]-p[i+2][1])/6},
			p[i+1])
	}
	return out
}

func flattenCubics(p []pt, tolerance, distance float64) []pt {
	var out []pt
	for i := 0; i+3 < len(p); i += 3 {
		out = splitCubic([4]pt(p[i:i+4]), tolerance, out)
	}
	if distance > 0 {
		return simplify(out, distance, nil)
	}
	return out
}

func splitCubic(p [4]pt, tolerance float64, out []pt) []pt {
	flat := 0.0
	for k := range 2 {
		u := 3*p[1][k] - 2*p[0][k] - p[3][k]
		v := 3*p[2][k] - 2*p[3][k] - p[0][k]
		flat += math.Max(u*u, v*v)
	}
	if flat < tolerance {
		if len(out) == 0 || math.Sqrt(dist2(out[len(out)-1], p[0])) > 1 {
			out = append(out, p[0])
		}
		return append(out, p[3])
	}
	mid := func(a, b pt) pt { return pt{a[0] + (b[0]-a[0])*0.5, a[1] + (b[1]-a[1])*0.5} }
	a, b, c := mid(p[0], p[1]), mid(p[1], p[2]), mid(p[2], p[3])
	d, e := mid(a, b), mid(b, c)
	m := mid(d, e)
	out = splitCubic([4]pt{p[0], a, d, m}, tolerance, out)
	return splitCubic([4]pt{m, e, c, p[3]}, tolerance, out)
}

func dist2(a, b pt) float64 { return (a[0]-b[0])*(a[0]-b[0]) + (a[1]-b[1])*(a[1]-b[1]) }

func simplify(p []pt, eps float64, out []pt) []pt {
	if len(p) == 0 {
		return out
	}
	a, b := p[0], p[len(p)-1]
	far, at := 0.0, 1
	for i := 1; i < len(p)-1; i++ {
		d := dist2(p[i], a)
		if l := dist2(a, b); l != 0 {
			t := math.Max(0, math.Min(1, ((p[i][0]-a[0])*(b[0]-a[0])+(p[i][1]-a[1])*(b[1]-a[1]))/l))
			d = dist2(p[i], pt{a[0] + (b[0]-a[0])*t, a[1] + (b[1]-a[1])*t})
		}
		if d > far {
			far, at = d, i
		}
	}
	if math.Sqrt(far) > eps {
		out = simplify(p[:at+1], eps, out)
		return simplify(p[at:], eps, out)
	}
	if len(out) == 0 {
		out = append(out, a)
	}
	return append(out, b)
}
