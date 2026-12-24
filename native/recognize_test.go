package main

import (
	"math"
	"testing"
)

// wobbly draws shapes the way a hand does: slow at the corners, never quite closed.
type wobbly struct{ seed int64 }

func (r *wobbly) next() float64 {
	r.seed = r.seed * 16807 % 2147483647
	return float64(r.seed) / 2147483647
}

func (r *wobbly) by(a float64) float64 { return (r.next() - 0.5) * 2 * a }

func (r *wobbly) trace(corners []pt, wobble float64) (out []pt) {
	for i := range corners[1:] {
		a, b, n := corners[i], corners[i+1], 6+int(r.next()*14)
		for k := range n {
			t := float64(k) / float64(n)
			p := lerp(a, b, t*t*(3-2*t))
			x := p[0] + r.by(wobble)
			out = append(out, pt{x, p[1] + r.by(wobble)})
		}
	}
	return append(out, corners[len(corners)-1])
}

// loop is a closed line that starts in the middle of a side and ends a little before or after that place.
func (r *wobbly) loop(wobble float64, vs ...pt) []pt {
	s, f := int(r.next()*float64(len(vs))), r.next()
	a, b := vs[s], vs[(s+1)%len(vs)]
	order := []pt{lerp(a, b, f)}
	for i := 1; i <= len(vs); i++ {
		order = append(order, vs[(s+i)%len(vs)])
	}
	order = append(order, lerp(a, b, f+r.by(0.15)))
	for i, p := range order {
		x := p[0] + r.by(wobble*2)
		order[i] = pt{x, p[1] + r.by(wobble*2)}
	}
	return r.trace(order, wobble)
}

func (r *wobbly) size() (w, h float64) {
	w = 60 + r.next()*240
	return w, 50 + r.next()*200
}

func penOf(id string, ps []pt) *element {
	var points []any
	for _, p := range ps {
		points = append(points, []any{p[0], p[1]})
	}
	return newElement(map[string]any{"id": id, "type": "pen", "x": 0, "y": 0, "points": points}, fakeMeasure)
}

// Lines as a hand draws them become the shape that was meant, at least 96 times in 100; writing stays a line.
func TestRecognizeShapes(t *testing.T) {
	r := &wobbly{seed: 7}
	for _, k := range []struct {
		name, want string
		draw       func() []pt
	}{
		{"rect", "rect", func() []pt { w, h := r.size(); return r.loop(3, pt{0, 0}, pt{w, 0}, pt{w, h}, pt{0, h}) }},
		{"diamond", "diamond", func() []pt {
			w, h := r.size()
			return r.loop(3, pt{w / 2, 0}, pt{w, h / 2}, pt{w / 2, h}, pt{0, h / 2})
		}},
		{"triangle", "line closed", func() []pt { w, h := r.size(); return r.loop(3, pt{w * r.next(), 0}, pt{w, h}, pt{0, h}) }},
		{"ellipse", "ellipse", func() (out []pt) {
			w, h := r.size()
			start, span := r.next()*6.28, 6.28*(0.93+r.next()*0.12)
			n, phase := 40+int(r.next()*40), r.next()*6
			for i := range n {
				a := start + span*float64(i)/float64(n-1)
				d := 1 + 0.04*math.Sin(3*a+phase) + r.by(0.015)
				out = append(out, pt{w/2 + w/2*d*math.Cos(a), h/2 + h/2*d*math.Sin(a)})
			}
			return
		}},
		{"line", "line", func() []pt {
			l, a := 60+r.next()*300, r.next()*6.28
			return r.trace([]pt{{0, 0}, {l * math.Cos(a), l * math.Sin(a)}}, 1.5)
		}},
		{"arrow", "arrow", func() []pt {
			l, a := 80+r.next()*300, r.next()*6.28
			tip, n := pt{l * math.Cos(a), l * math.Sin(a)}, 12+r.next()*14
			wing := func(d float64) pt { return pt{tip[0] - n*math.Cos(a+d), tip[1] - n*math.Sin(a+d)} }
			return r.trace([]pt{{0, 0}, tip, wing(0.5), tip, wing(-0.5)}, 1.2)
		}},
		{"scribble", "", func() (out []pt) {
			n, high, f := 30+int(r.next()*40), 15+r.next()*25, 0.3+r.next()*0.4
			for i := range n {
				out = append(out, pt{float64(i) * 6, high*math.Sin(float64(i)*f) + r.by(2)})
			}
			return
		}},
		{"zigzag", "", func() []pt {
			var out []pt
			for i := range 4 + int(r.next()*4) {
				out = append(out, pt{float64(i) * 40, float64(i%2) * 50})
			}
			return r.trace(out, 1)
		}},
	} {
		ok, wrong := 0, map[string]int{}
		for range 300 {
			got := ""
			if s := recognize(penOf("p", k.draw()), nil); s != nil {
				if got = s["type"].(string); s["closed"] != nil {
					got += " closed"
				}
			}
			if got == k.want {
				ok++
			} else {
				wrong[got]++
			}
		}
		t.Logf("%s: %d of 300", k.name, ok)
		if ok < 288 {
			t.Errorf("%s: %d of 300 are right, wrong: %v", k.name, ok, wrong)
		}
	}
}

// A line from box to box is an arrow; a "V" drawn apart is its tip, the writing in a box its label.
func TestConvertDrawing(t *testing.T) {
	r := &wobbly{seed: 7}
	box := func(id string, x, y, w, h float64) *element {
		return newElement(map[string]any{"id": id, "type": "rect", "x": x, "y": y, "w": w, "h": h}, fakeMeasure)
	}
	var curve []pt
	for i := range 30 {
		k := float64(i)
		curve = append(curve, pt{105 + k*6.5, 30 + k*6 + 30*math.Sin(k/5)})
	}
	if s := recognize(penOf("p", curve), []*element{box("a", 0, 0, 100, 60), box("b", 300, 200, 100, 60)}); s == nil || s["type"] != "arrow" || s["from"] != "a" || s["to"] != "b" {
		t.Errorf("a curve between two boxes: %v", s)
	}
	els := []*element{penOf("sq", r.loop(2, pt{0, 0}, pt{120, 0}, pt{120, 80}, pt{0, 80})), box("b2", 310, 0, 100, 80), penOf("ln", r.trace([]pt{{130, 40}, {300, 40}}, 1)),
		penOf("hd", []pt{{288, 30}, {300, 40}, {288, 50}}), newElement(map[string]any{"id": "tx", "type": "text", "x": 30, "y": 25, "w": 50, "h": 30, "text": "Giriş", "fontSize": 24}, fakeMeasure)}
	all := map[string]bool{"sq": true, "b2": true, "ln": true, "hd": true, "tx": true}
	got := convert(els, all, func(p *element, s map[string]any) *element {
		s["id"] = "new-" + p.ID
		return newElement(s, fakeMeasure)
	}, fakeMeasure)
	if len(got) != 3 || got[0].Type != "rect" || got[0].Label != "Giriş" || got[2].Type != "arrow" || got[2].Points[1][0] < 150 || got[2].From != "new-sq" || got[2].To != "b2" {
		for _, e := range got {
			t.Logf("%v", e.data())
		}
		t.Error("a box with a label and an arrow to the other box were expected")
	}
}
