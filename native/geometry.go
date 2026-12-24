package main

// geometry.go: where things are: edges, arrows bound to shapes, what the mouse hits.

import (
	"math"
	"strings"
)

type area struct {
	x, y, w, h float64
	kind       string
	e          *element
	life       bool
}

func (a area) center() pt { return pt{a.x + a.w/2, a.y + a.h/2} }

// areaOf is what an arrow can be bound to.
func areaOf(e *element) (area, bool) {
	switch {
	case e.box():
		return area{x: e.X, y: e.Y, w: e.W, h: e.H, kind: or(e.Shape, e.Type), e: e}, true
	case e.Type == "text" || e.Type == "comment":
		return area{x: e.X, y: e.Y, w: e.W, h: e.H, kind: "rect"}, true
	}
	return area{}, false
}

const arrowGap = 6.0

func edgePoint(s area, tx, ty, gap float64) pt {
	c := s.center()
	dx, dy := tx-c[0], ty-c[1]
	if dx == 0 && dy == 0 {
		return c
	}
	hw, hh := math.Max(s.w/2, 0.5), math.Max(s.h/2, 0.5)
	var t float64
	switch s.kind {
	case "ellipse":
		t = 1 / math.Hypot(dx/hw, dy/hh)
	case "diamond":
		t = 1 / (math.Abs(dx)/hw + math.Abs(dy)/hh)
	default:
		k := 0.0
		if s.kind == "data" {
			k = skew(s.w, s.h) / 2
		}
		ex, bottom := dx+(dy/hh)*k, hh
		if s.kind == "document" && dy > 0 {
			bottom -= dip(s.h)
		}
		t = math.Inf(1)
		if ex != 0 {
			t = (hw - k) / math.Abs(ex)
		}
		if dy != 0 {
			t = math.Min(t, bottom/math.Abs(dy))
		}
	}
	t += gap / math.Hypot(dx, dy)
	return pt{c[0] + dx*t, c[1] + dy*t}
}

// headGap: a crow's foot touches the shape, the other ends stay a little away.
func headGap(kind string) float64 {
	if kind != "none" && (strings.HasSuffix(kind, "one") || strings.Contains(kind, "many")) {
		return 0
	}
	return arrowGap
}

// rowY is the height of a table's row, or of the message on a lifeline.
func rowY(s area, name string) (float64, bool) {
	if s.life {
		return s.y, true
	}
	if name != "" && s.e != nil && s.e.table() {
		for i, r := range tableRows(s.e) {
			if i > 0 && r[0] == name {
				return s.y + (float64(i)+0.5)*s.e.rowH(), true
			}
		}
	}
	return 0, false
}

func (e *element) elbow() bool { return e.Elbow != nil && e.Elbow != false && e.Elbow != "" }

func elbowPoints(e *element, a, b area) []pt {
	ra, hasA := rowY(a, e.FromRow)
	rb, hasB := rowY(b, e.ToRow)
	ga, gb := headGap(e.Tail), headGap(e.Head)
	const out = 30
	ca, cb := a.center(), b.center()
	if a.kind != "" && e.From == e.To && !hasA && !hasB {
		x, y := a.x+a.w, a.y+a.h
		return []pt{{x + ga, ca[1]}, {x + out, ca[1]}, {x + out, y + out}, {ca[0], y + out}, {ca[0], y + gb}}
	}
	gx, gy := math.Max(b.x-a.x-a.w, a.x-b.x-b.w), math.Max(b.y-a.y-a.h, a.y-b.y-b.h)
	via := len(e.Via) > 2
	v := 0
	switch {
	case hasA || hasB:
	case e.Elbow == "y" && (gy >= 20 || via):
		v = 1
	case e.Elbow == "x" && (gx >= 20 || via):
	case gy > gx:
		v = 1
	}
	main := func(s area, c pt, d, gap float64) float64 {
		if s.kind == "" && !s.life {
			return c[v]
		}
		to := c
		to[v] += d * 1e6
		return edgePoint(s, to[0], to[1], gap)[v]
	}
	c1, c2 := ca[1-v], cb[1-v]
	if hasA {
		c1 = ra
	}
	if hasB {
		c2 = rb
	}
	var ps []pt
	if via {
		m1, m2, c := main(a, ca, 1, ga), main(b, cb, -1, gb), ca[1-v]+e.Via[1]
		p, q := m1+e.Via[0], m2-e.Via[2]
		ps = []pt{{m1, c1}, {p, c1}, {p, c}, {q, c}, {q, c2}, {m2, c2}}
	} else {
		loop := v == 0 && gx < 20
		d := -1.0
		if loop || cb[v] >= ca[v] {
			d = 1
		}
		back := -d
		if loop {
			back = 1
		}
		m1, m2 := main(a, ca, d, ga), main(b, cb, back, gb)
		m := m1 + (m2-m1)*val(e.Bend, 0.5)
		if loop {
			m = math.Max(m1, m2) + out
		}
		if !loop && math.Abs(c1-c2) < 1 {
			ps = []pt{{m1, c1}, {m2, c2}}
		} else {
			ps = []pt{{m1, c1}, {m, c1}, {m, c2}, {m2, c2}}
		}
	}
	if v == 1 {
		for i, p := range ps {
			ps[i] = pt{p[1], p[0]}
		}
	}
	return ps
}

func lifeHead(e *element) float64 { return textHeight(e.Label, or(e.FontSize, 20)) + 20 }

// routeArrows puts the ends of bound arrows back on the edges of their shapes; the same slice when nothing moved.
func routeArrows(els []*element) []*element {
	var areas map[string]area
	out := els
	for i, e := range els {
		if e.Type != "arrow" && e.Type != "line" || e.From == "" && e.To == "" && !e.elbow() {
			continue
		}
		if areas == nil {
			areas = make(map[string]area, len(els))
			for _, x := range els {
				if a, ok := areaOf(x); ok {
					areas[x.ID] = a
				}
			}
		}
		from, hasFrom := areas[e.From]
		to, hasTo := areas[e.To]
		isLife := func(a area) bool { return a.e != nil && a.e.life() }
		life, elbow := isLife(from) || isLife(to), e.elbow()
		if !elbow && !life && (!hasFrom && !hasTo || hasFrom && hasTo && e.From == e.To) {
			continue
		}
		var ps []pt
		for _, p := range e.points() {
			ps = append(ps, pt{e.X + p[0], e.Y + p[1]})
		}
		for len(ps) < 2 {
			ps = append(ps, pt{e.X, e.Y})
		}
		n := len(ps)
		free := func(p pt) area { return area{x: p[0], y: p[1]} }
		if life { // the message sits on the line at its own height; to itself it comes back 30 px lower
			at := func(s area, y float64) area {
				if !isLife(s) {
					return s
				}
				return area{x: s.x + s.w/2, y: math.Min(math.Max(y, s.y+lifeHead(s.e)+10), s.y+s.h), life: true}
			}
			y, self := ps[0][1], hasFrom && hasTo && e.From == e.To
			from = at(from, y)
			switch {
			case self:
				to = at(to, from.y+30)
			case from.life:
				to = at(to, from.y)
			default:
				to = at(to, ps[n-1][1])
			}
		}
		if elbow || life {
			if !hasFrom {
				from = free(ps[0])
			}
			if !hasTo {
				to = free(ps[n-1])
			}
			ps = elbowPoints(e, from, to)
		} else {
			if hasFrom {
				ref := ps[n-1]
				if n > 2 {
					ref = ps[1]
				} else if hasTo {
					ref = to.center()
				}
				ps[0] = edgePoint(from, ref[0], ref[1], headGap(e.Tail))
			}
			if hasTo {
				ref := ps[0]
				if n > 2 {
					ref = ps[n-2]
				} else if hasFrom {
					ref = from.center()
				}
				ps[n-1] = edgePoint(to, ref[0], ref[1], headGap(e.Head))
			}
		}
		ox, oy := r1(ps[0][0]), r1(ps[0][1])
		points := make([][]float64, len(ps))
		same := ox == e.X && oy == e.Y && len(ps) == len(e.Points)
		for k, p := range ps {
			points[k] = []float64{r1(p[0] - ox), r1(p[1] - oy)}
			same = same && len(e.Points[k]) > 1 && points[k][0] == e.Points[k][0] && points[k][1] == e.Points[k][1]
		}
		if same {
			continue
		}
		if &out[0] == &els[0] {
			out = append([]*element(nil), els...)
		}
		out[i] = e.along(ox, oy, points)
	}
	return out
}

// ---------- the mouse ----------

type rect4 [4]float64 // x0, y0, x1, y1

func (r rect4) holds(o rect4, slack float64) bool {
	return o[0] >= r[0]-slack && o[1] >= r[1]-slack && o[2] <= r[2]+slack && o[3] <= r[3]+slack
}

func (e *element) bounds(m measure) rect4 {
	if e.Type == "dim" {
		g := dimGeometry(e, m)
		b := rect4{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
		for _, p := range []pt{g.a, g.b, g.p1, g.p2, {g.box[0], g.box[1]}, {g.box[2], g.box[3]}} {
			b = rect4{math.Min(b[0], p[0]), math.Min(b[1], p[1]), math.Max(b[2], p[0]), math.Max(b[3], p[1])}
		}
		return rect4{e.X + b[0] - 4, e.Y + b[1] - 4, e.X + b[2] + 4, e.Y + b[3] + 4}
	}
	if len(e.Points) > 0 {
		x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
		for _, p := range e.points() {
			x0, y0, x1, y1 = math.Min(x0, p[0]), math.Min(y0, p[1]), math.Max(x1, p[0]), math.Max(y1, p[1])
		}
		pad := e.width() * 2
		if e.Type == "arrow" {
			pad += 14
		}
		return rect4{e.X + x0 - pad, e.Y + y0 - pad, e.X + x1 + pad, e.Y + y1 + pad}
	}
	return rect4{e.X, e.Y, e.X + e.W, e.Y + e.H}
}

func distToSeg(p, a, b pt) float64 {
	d := pt{b[0] - a[0], b[1] - a[1]}
	t := 0.0
	if l := dot(d, d); l > 0 {
		t = math.Max(0, math.Min(1, ((p[0]-a[0])*d[0]+(p[1]-a[1])*d[1])/l))
	}
	return math.Hypot(p[0]-(a[0]+t*d[0]), p[1]-(a[1]+t*d[1]))
}

func nearLine(ps []pt, p pt, tol float64, closed bool) bool {
	if len(ps) == 1 {
		return math.Sqrt(dist2(p, ps[0])) <= tol
	}
	n := len(ps) - 1
	if closed {
		n++
	}
	for i := range n {
		if distToSeg(p, ps[i], ps[(i+1)%len(ps)]) <= tol {
			return true
		}
	}
	return false
}

func insidePolygon(ps []pt, p pt) bool {
	in := false
	for i, j := 0, len(ps)-1; i < len(ps); j, i = i, i+1 {
		a, b := ps[i], ps[j]
		if (a[1] > p[1]) != (b[1] > p[1]) && p[0] < (b[0]-a[0])*(p[1]-a[1])/(b[1]-a[1])+a[0] {
			in = !in
		}
	}
	return in
}

func (e *element) filled() bool {
	return e.Fill != "" && e.Fill != "transparent" || e.Label != "" && !e.frame() || e.picture()
}

// hit: is the point on the element? solid: also inside an empty shape.
func (e *element) hit(x, y, tol float64, solid bool, m measure) bool {
	p := pt{x - e.X, y - e.Y}
	in := p[0] >= -tol && p[1] >= -tol && p[0] <= e.W+tol && p[1] <= e.H+tol
	full := solid || e.filled()
	switch e.Type {
	case "text", "comment":
		return in
	case "rect":
		switch {
		case !in:
			return false
		case e.life() && p[1] > lifeHead(e)+tol:
			return math.Abs(p[0]-e.W/2) < tol+6
		}
		return full || p[0] <= tol || p[1] <= tol || p[0] >= e.W-tol || p[1] >= e.H-tol
	case "ellipse":
		rx, ry := e.W/2, e.H/2
		dx, dy := p[0]-rx, p[1]-ry
		if math.Hypot(dx/(rx+tol), dy/(ry+tol)) > 1 {
			return false
		}
		return full || math.Hypot(dx/math.Max(rx-tol, 1), dy/math.Max(ry-tol, 1)) >= 1
	case "diamond":
		ps := []pt{{e.W / 2, 0}, {e.W, e.H / 2}, {e.W / 2, e.H}, {0, e.H / 2}}
		return full && insidePolygon(ps, p) || nearLine(ps, p, tol, true)
	case "dim":
		g := dimGeometry(e, m)
		if p[0] >= g.box[0]-tol && p[0] <= g.box[2]+tol && p[1] >= g.box[1]-tol && p[1] <= g.box[3]+tol || nearLine([]pt{g.p1, g.p2}, p, tol, false) {
			return true
		}
		for _, s := range g.ext {
			if nearLine(s[:], p, tol, false) {
				return true
			}
		}
		return false
	}
	ps := e.points()
	closed := e.Closed && len(ps) > 2
	if closed && (solid || e.Fill != "" && e.Fill != "transparent") && insidePolygon(ps, p) {
		return true
	}
	return nearLine(ps, p, tol+e.width()/2, closed)
}

// shapeAt is the shape an arrow end would be bound to at this point.
func shapeAt(els []*element, x, y float64, skip string) *element {
	for i := len(els) - 1; i >= 0; i-- {
		if a, ok := areaOf(els[i]); ok && els[i].ID != skip && x >= a.x-4 && y >= a.y-4 && x <= a.x+a.w+4 && y <= a.y+a.h+4 {
			return els[i]
		}
	}
	return nil
}

// rowAt is the column of a table at this height; nil on its title.
func rowAt(e *element, y float64) *[3]string {
	if e == nil || !e.table() || y <= e.Y+e.rowH() {
		return nil
	}
	rows, i := tableRows(e), int(math.Floor((y-e.Y)/e.rowH()))
	if i >= len(rows) {
		return nil
	}
	return &rows[i]
}

// ---------- dimension lines ----------

type dimGeom struct {
	a, b, p1, p2 pt
	ext          [][2]pt
	angle        float64
	label        string
	narrow       bool
	tw, th       float64
	mid          pt
	box          rect4
}

func dimArrow(e *element) float64 { return 9 + e.width()*2 }

func dimGeometry(e *element, m measure) dimGeom {
	ps := e.points()
	g := dimGeom{a: ps[0], b: ps[len(ps)-1]}
	a, b, off := g.a, g.b, val(e.Offset, 30)
	var length float64
	switch e.Axis {
	case "x":
		g.p1, g.p2, length = pt{a[0], a[1] + off}, pt{b[0], a[1] + off}, math.Abs(b[0]-a[0])
	case "y":
		g.p1, g.p2, length, g.angle = pt{a[0] + off, a[1]}, pt{a[0] + off, b[1]}, math.Abs(b[1]-a[1]), -math.Pi/2
	default:
		length = math.Sqrt(dist2(a, b))
		u := pt{1, 0}
		if length > 0 {
			u = pt{(b[0] - a[0]) / length, (b[1] - a[1]) / length}
		}
		n := pt{-u[1], u[0]}
		g.p1, g.p2 = add(a, n, off), add(b, n, off)
		g.angle = math.Atan2(u[1], u[0])
		if g.angle > math.Pi/2+1e-6 {
			g.angle -= math.Pi
		} else if g.angle <= -math.Pi/2-1e-6 {
			g.angle += math.Pi
		}
	}
	for _, q := range [][2]pt{{a, g.p1}, {b, g.p2}} {
		if d := math.Sqrt(dist2(q[0], q[1])); d > 4 {
			u := pt{(q[1][0] - q[0][0]) / d, (q[1][1] - q[0][1]) / d}
			g.ext = append(g.ext, [2]pt{add(q[0], u, 3), add(q[1], u, 5)})
		}
	}
	if g.label = e.text(); g.label == "" {
		g.label = e.Prefix + decimal(length/or(e.Scale, 1)) + e.Suffix
	}
	g.tw, g.th = math.Ceil(m(g.label, e.FontSize)), math.Ceil(e.FontSize*1.2)
	d := math.Sqrt(dist2(g.p1, g.p2))
	u := pt{1, 0}
	if d > 0 {
		u = pt{(g.p2[0] - g.p1[0]) / d, (g.p2[1] - g.p1[1]) / d}
	}
	s, c := math.Sincos(g.angle)
	if g.narrow = d < 2*dimArrow(e)+6; g.narrow {
		g.mid = add(g.p2, u, dimArrow(e)+12+g.tw/2)
	} else {
		q := lerp(g.p1, g.p2, 0.5)
		g.mid = pt{q[0] + s*(g.th/2+2), q[1] - c*(g.th/2+2)}
	}
	w, h := math.Abs(c)*g.tw+math.Abs(s)*g.th, math.Abs(s)*g.tw+math.Abs(c)*g.th
	g.box = rect4{g.mid[0] - w/2, g.mid[1] - h/2, g.mid[0] + w/2, g.mid[1] + h/2}
	return g
}

// ---------- groups ----------

// withInside adds what lies in the chosen frames: it moves, is copied and is deleted with them.
func withInside(chosen map[string]bool, all []*element, m measure) []*element {
	var frames []rect4
	for _, e := range all {
		if chosen[e.ID] && e.frame() {
			frames = append(frames, e.bounds(m))
		}
	}
	var out []*element
	for _, e := range all {
		in := chosen[e.ID]
		if !in && len(frames) > 0 {
			b := e.bounds(m)
			for _, f := range frames {
				in = in || f.holds(b, 2)
			}
		}
		if in {
			out = append(out, e)
		}
	}
	return out
}

// folded are the elements inside a folded phase frame: not drawn and not clicked.
func folded(els []*element, m measure) map[string]bool {
	var hidden map[string]bool
	for _, f := range els {
		if !f.phase() || !f.Folded {
			continue
		}
		if hidden == nil {
			hidden = map[string]bool{}
		}
		for _, e := range withInside(map[string]bool{f.ID: true}, els, m) {
			if e != f {
				hidden[e.ID] = true
			}
		}
	}
	return hidden
}
