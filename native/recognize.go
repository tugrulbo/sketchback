package main

// recognize.go: turns a pen line into a shape. A closed line becomes a rectangle,
// ellipse, diamond or triangle; a straight one a line; one with a tip, or one that joins two shapes, an arrow.

import (
	"math"
	"slices"
)

func length(ps []pt) (l float64) {
	for i := 1; i < len(ps); i++ {
		l += math.Sqrt(dist2(ps[i], ps[i-1]))
	}
	return
}

// off is the distance of p to the line through a and b.
func off(p, a, b pt) float64 {
	l := math.Sqrt(dist2(a, b))
	if l == 0 {
		return math.Sqrt(dist2(p, a))
	}
	return math.Abs((b[0]-a[0])*(a[1]-p[1])-(a[0]-p[0])*(b[1]-a[1])) / l
}

// corners keeps the corners and drops the points on straight parts (Ramer-Douglas-Peucker).
func corners(ps []pt, eps float64) []pt {
	last := ps[len(ps)-1]
	k, m := 0, 0.0
	for i := 1; i < len(ps)-1; i++ {
		if d := off(ps[i], ps[0], last); d > m {
			m, k = d, i
		}
	}
	if m <= eps {
		return []pt{ps[0], last}
	}
	left := corners(ps[:k+1], eps)
	return append(left[:len(left)-1:len(left)-1], corners(ps[k:], eps)...)
}

// resample gives n evenly spaced points, so that slowly drawn corners do not weigh more.
func resample(ps []pt, n int) []pt {
	step, out, acc := length(ps)/float64(n-1), []pt{ps[0]}, 0.0
	for i := 1; i < len(ps); i++ {
		p, q := ps[i-1], ps[i]
		d := math.Sqrt(dist2(p, q))
		for d > 0 && acc+d >= step && len(out) < n {
			p = lerp(p, q, (step-acc)/d)
			out = append(out, p)
			d, acc = math.Sqrt(dist2(p, q)), 0
		}
		acc += d
	}
	for len(out) < n {
		out = append(out, ps[len(ps)-1])
	}
	return out
}

// shapeNear is the shape near an arrow's end: a hand-drawn arrow mostly stops a little before the edge.
func shapeNear(els []*element, p pt) *element {
	const r = 18
	for i := len(els) - 1; i >= 0; i-- {
		if a, ok := areaOf(els[i]); ok && p[0] > a.x-r && p[1] > a.y-r && p[0] < a.x+a.w+r && p[1] < a.y+a.h+r {
			return els[i]
		}
	}
	return nil
}

func absolute(e *element) []pt {
	ps := e.points()
	for i, p := range ps {
		ps[i] = pt{e.X + p[0], e.Y + p[1]}
	}
	return ps
}

func boxOf(ps []pt) (x, y, w, h float64) {
	x, y, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, p := range ps {
		x, y, x1, y1 = math.Min(x, p[0]), math.Min(y, p[1]), math.Max(x1, p[0]), math.Max(y1, p[1])
	}
	return x, y, x1 - x, y1 - y
}

// recognize returns the fields of the shape the pen line stands for; nil: it stays a pen line.
func recognize(e *element, els []*element) map[string]any {
	if e.Type != "pen" || len(e.Points) < 3 {
		return nil
	}
	ps := absolute(e)
	x, y, w, h := boxOf(ps)
	size := math.Max(w, h)
	if size < 16 {
		return nil
	}
	if math.Sqrt(dist2(ps[0], ps[len(ps)-1])) < math.Max(0.25*size, 12) && length(ps) > 1.6*size {
		return closedShape(ps, x, y, w, h)
	}
	return openShape(ps, els)
}

func boxed(kind string, x, y, w, h float64) map[string]any {
	return map[string]any{"type": kind, "x": x, "y": y, "w": w, "h": h}
}

func closedShape(raw []pt, x, y, w, h float64) map[string]any {
	if math.Min(w, h) < 8 {
		return nil
	}
	ps, cx, cy := resample(raw, 64), x+w/2, y+h/2
	area, mean, sd := 0.0, 0.0, 0.0
	rs := make([]float64, len(ps))
	for i, p := range ps {
		q := ps[(i+1)%len(ps)]
		area += p[0]*q[1] - q[0]*p[1]
		rs[i] = math.Hypot((p[0]-cx)/(w/2), (p[1]-cy)/(h/2))
		mean += rs[i]
	}
	mean /= float64(len(rs))
	for _, r := range rs {
		sd += (r - mean) * (r - mean)
	}
	sd = math.Sqrt(sd / float64(len(rs)))
	fill := math.Abs(area) / 2 / (w * h)
	if sd < 0.1 && mean > 0.92 && mean < 1.08 { // a diamond's mean is about 0.85, a rectangle's 1.15
		return boxed("ellipse", x, y, w, h)
	}
	eps := 0.08 * math.Hypot(w, h)
	v := corners(append(slices.Clone(ps), ps[0]), eps)
	v = v[:len(v)-1]
	var c []pt // the line may have started in the middle of a side: drop corners that are straight
	for i, p := range v {
		if off(p, v[(i+len(v)-1)%len(v)], v[(i+1)%len(v)]) > eps {
			c = append(c, p)
		}
	}
	if len(c) == 4 {
		to := func(qs ...pt) (s float64) {
			for _, p := range c {
				m := math.Inf(1)
				for _, q := range qs {
					m = math.Min(m, math.Sqrt(dist2(p, q)))
				}
				s += m
			}
			return
		}
		if to(pt{x, y}, pt{x + w, y}, pt{x, y + h}, pt{x + w, y + h}) < to(pt{cx, y}, pt{cx, y + h}, pt{x, cy}, pt{x + w, cy}) {
			return boxed("rect", x, y, w, h)
		}
		return boxed("diamond", x, y, w, h)
	}
	if fill > 0.85 {
		return boxed("rect", x, y, w, h)
	}
	if len(c) == 3 && fill > 0.3 && fill < 0.72 {
		var ps []any
		for _, p := range append(c, c[0]) {
			ps = append(ps, []any{p[0] - c[0][0], p[1] - c[0][1]})
		}
		return map[string]any{"type": "line", "x": c[0][0], "y": c[0][1], "points": ps, "closed": true}
	}
	return nil
}

func openShape(ps []pt, els []*element) map[string]any {
	a, b := ps[0], ps[len(ps)-1]
	dist := func(a, b pt) float64 { return math.Sqrt(dist2(a, b)) }
	straight := func(to int) bool {
		d, part := dist(a, ps[to]), ps[:to+1]
		if length(part) >= 1.12*d {
			return false
		}
		return !slices.ContainsFunc(part, func(p pt) bool { return off(p, a, ps[to]) >= math.Max(0.06*d, 6) })
	}
	// a tip in the same line: straight to the farthest point, then a short "V" next to it
	far := 0.0
	for _, p := range ps {
		far = math.Max(far, dist(p, a))
	}
	k := slices.IndexFunc(ps, func(p pt) bool { return dist(p, a) >= far-math.Max(4, 0.03*far) })
	tip, rest := ps[k], ps[k:]
	main := dist(a, tip)
	if k < len(ps)-1 && main > 24 && straight(k) && !slices.ContainsFunc(rest, func(p pt) bool { return dist(p, tip) >= 0.4*main }) &&
		length(rest) > 14 && slices.ContainsFunc(rest, func(p pt) bool { return dist(p, tip) > 7 }) {
		return arrowShape(a, tip, els, "arrow")
	}
	if straight(len(ps)-1) && dist(a, b) > 16 {
		return arrowShape(a, b, els, "line")
	}
	if s, t := shapeNear(els, a), shapeNear(els, b); s != nil && t != nil && s != t { // bent, but it joins two shapes
		return arrowShape(a, b, els, "arrow")
	}
	return nil
}

func arrowShape(a, b pt, els []*element, kind string) map[string]any {
	dx, dy := b[0]-a[0], b[1]-a[1]
	if deg := math.Atan2(math.Abs(dy), math.Abs(dx)) * 180 / math.Pi; deg < 6 {
		dy = 0
	} else if deg > 84 {
		dx = 0
	}
	s, t := shapeNear(els, a), shapeNear(els, b)
	if kind == "line" && s != nil && t != nil && s != t {
		kind = "arrow"
	}
	out := map[string]any{"type": kind, "x": a[0], "y": a[1], "points": []any{[]any{0.0, 0.0}, []any{dx, dy}}}
	if kind == "arrow" {
		if s != nil {
			out["from"] = s.ID
		}
		if t != nil && t != s {
			out["to"] = t.ID
		}
	}
	return out
}

// convert turns the chosen pen lines into shapes: closed ones first, so that arrows find them; a small "V" drawn apart
// becomes the tip of the line next to it, a text inside a shape its label. nil: nothing was recognized.
func convert(els []*element, chosen map[string]bool, make func(pen *element, shape map[string]any) *element, m measure) []*element {
	out, gone := map[string]*element{}, map[string]bool{}
	var pens []*element
	for _, e := range els {
		if chosen[e.ID] && e.Type == "pen" {
			pens = append(pens, e)
		}
	}
	for _, p := range pens {
		if r := recognize(p, nil); r != nil && r["type"] != "arrow" && !(r["type"] == "line" && r["closed"] == nil) {
			out[p.ID] = make(p, r)
		}
	}
	now := func() []*element {
		list := slices.Clone(els)
		for i, e := range list {
			if n := out[e.ID]; n != nil {
				list[i] = n
			}
		}
		return list
	}
	var lines []string
	for _, p := range pens {
		if out[p.ID] != nil {
			continue
		}
		if r := recognize(p, now()); r != nil {
			out[p.ID] = make(p, r)
			if r["closed"] == nil {
				lines = append(lines, p.ID)
			}
		}
	}
	for _, p := range pens {
		if out[p.ID] != nil {
			continue
		}
		x, y, w, h := boxOf(absolute(p))
		mid := pt{x + w/2, y + h/2}
		for n, id := range lines {
			l := out[id]
			ends := absolute(l)
			long := math.Sqrt(dist2(ends[0], ends[1]))
			i := slices.IndexFunc(ends, func(q pt) bool { return math.Sqrt(dist2(q, mid)) < 0.2*long+16 })
			if i < 0 || math.Max(w, h) > math.Min(0.5*long, 90) {
				continue
			}
			r := arrowShape(ends[1-i], ends[i], now(), "arrow")
			out[id] = l.with(r, m)
			gone[p.ID] = true
			lines = slices.Delete(lines, n, n+1)
			break
		}
	}
	for _, t := range els {
		if !chosen[t.ID] || t.Type != "text" {
			continue
		}
		mid := pt{t.X + t.W/2, t.Y + t.H/2}
		for _, p := range pens {
			if e := out[p.ID]; e != nil && e.box() && e.Label == "" && mid[0] > e.X && mid[1] > e.Y && mid[0] < e.X+e.W && mid[1] < e.Y+e.H {
				out[p.ID] = e.with(map[string]any{"label": t.text(), "fontSize": t.FontSize}, m)
				gone[t.ID] = true
				break
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return slices.DeleteFunc(now(), func(e *element) bool { return gone[e.ID] })
}
