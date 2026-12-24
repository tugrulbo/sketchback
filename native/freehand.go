package main

// freehand.go: the outline of a pen stroke, a port of perfect-freehand with the
// options of the board (thinning 0.55, smoothing 0.5, streamline 0.45, round ends).
// perfect-freehand is MIT, Copyright (c) 2021 Stephen Ruiz Ltd: see THIRD_PARTY.md.

import (
	"math"
	"slices"
)

type penPoint struct {
	p, vector              pt
	pressure, dist, length float64
}

const (
	penThin = 0.55
	penTurn = math.Pi + 1e-4
)

func perp(v pt) pt              { return pt{v[1], -v[0]} }
func add(a, b pt, k float64) pt { return pt{a[0] + b[0]*k, a[1] + b[1]*k} }
func dot(a, b pt) float64       { return a[0]*b[0] + a[1]*b[1] }
func lerp(a, b pt, t float64) pt {
	return pt{a[0] + (b[0]-a[0])*t, a[1] + (b[1]-a[1])*t}
}
func unitVec(v pt) pt {
	l := math.Hypot(v[0], v[1])
	return pt{v[0] / l, v[1] / l}
}

func penPoints(raw [][]float64, size float64) []penPoint {
	const follow = 0.15 + (1-0.45)*0.85
	if len(raw) == 0 {
		return nil
	}
	raw = slices.Clone(raw)
	if len(raw) == 2 {
		a, b := pt{raw[0][0], raw[0][1]}, pt{raw[1][0], raw[1][1]}
		raw = raw[:1]
		for i := 1; i < 5; i++ {
			q := lerp(a, b, float64(i)/4)
			raw = append(raw, []float64{q[0], q[1]})
		}
	}
	if len(raw) == 1 {
		raw = append(raw, append([]float64{raw[0][0] + 1, raw[0][1] + 1}, raw[0][2:]...))
	}
	pressure := func(q []float64, none float64) float64 {
		if len(q) > 2 && q[2] >= 0 {
			return q[2]
		}
		return none
	}
	out := []penPoint{{p: pt{raw[0][0], raw[0][1]}, vector: pt{1, 1}, pressure: pressure(raw[0], 0.25)}}
	started, total := false, 0.0
	last := out[0]
	for i := 1; i < len(raw); i++ {
		q := lerp(last.p, pt{raw[i][0], raw[i][1]}, follow)
		if q == last.p {
			continue
		}
		d := math.Sqrt(dist2(q, last.p))
		total += d
		if i < len(raw)-1 && !started {
			if total < size {
				continue
			}
			started = true
		}
		last = penPoint{q, unitVec(add(last.p, q, -1)), pressure(raw[i], 0.5), d, total}
		out = append(out, last)
	}
	out[0].vector = pt{}
	if len(out) > 1 {
		out[0].vector = out[1].vector
	}
	return out
}

func penOutline(raw [][]float64, size float64) []pt {
	ps := penPoints(raw, size)
	if len(ps) == 0 || size <= 0 {
		return nil
	}
	simulate := len(raw[0]) < 3
	radius := func(p float64) float64 { return size * (0.5 - penThin*(0.5-p)) }
	press := func(prev, d float64) float64 {
		r := math.Min(1, d/size)
		return math.Min(1, prev+(math.Min(1, 1-r)-prev)*(r*0.275))
	}
	n := len(ps)
	total := ps[n-1].length
	near := (size * 0.5) * (size * 0.5)

	prev := ps[0].pressure
	for _, p := range ps[:min(10, n)] {
		v := p.pressure
		if simulate {
			v = press(prev, p.dist)
		}
		prev = (prev + v) / 2
	}
	r := radius(ps[n-1].pressure)
	firstR := 0.0
	vec := ps[0].vector
	lastL, lastR := ps[0].p, ps[0].p
	var left, right []pt
	turned := false
	for i, p := range ps {
		end := i == n-1
		if !end && total-p.length < 3 {
			continue
		}
		v := p.pressure
		if simulate {
			v = press(prev, p.dist)
		}
		r = radius(v)
		if firstR == 0 {
			firstR = r
		}
		r = math.Max(0.01, r)
		next, nd := p.vector, 1.0
		if !end {
			next = ps[i+1].vector
			nd = dot(p.vector, next)
		}
		sharp, nextSharp := dot(p.vector, vec) < 0 && !turned, nd < 0
		if sharp || nextSharp {
			off := perp(vec)
			for t := 0.0; t <= 1; t += 0.07692307692307693 {
				lastL = rotate(add(p.p, off, -r), p.p, penTurn*t)
				left = append(left, lastL)
				lastR = rotate(add(p.p, off, r), p.p, -penTurn*t)
				right = append(right, lastR)
			}
			if nextSharp {
				turned = true
			}
			continue
		}
		turned = false
		if end {
			off := perp(p.vector)
			left = append(left, add(p.p, off, -r))
			right = append(right, add(p.p, off, r))
			continue
		}
		off := perp(lerp(next, p.vector, nd))
		if q := add(p.p, off, -r); i <= 1 || dist2(lastL, q) > near {
			left = append(left, q)
			lastL = q
		}
		if q := add(p.p, off, r); i <= 1 || dist2(lastR, q) > near {
			right = append(right, q)
			lastR = q
		}
		prev, vec = v, p.vector
	}
	const step = 1.0 / 13
	if n == 1 {
		c := ps[0].p
		if firstR == 0 {
			firstR = r
		}
		start := add(c, unitVec(perp(pt{-1, -1})), -firstR)
		var out []pt
		for t := step; t <= 1; t += step {
			out = append(out, rotate(start, c, penTurn*2*t))
		}
		return out
	}
	var head, tail []pt
	if len(right) > 0 {
		for t := step; t <= 1; t += step {
			head = append(head, rotate(right[0], ps[0].p, penTurn*t))
		}
	}
	c := ps[n-1].p
	start := add(c, perp(pt{-ps[n-1].vector[0], -ps[n-1].vector[1]}), r)
	for t := 1.0 / 29; t < 1; t += 1.0 / 29 {
		tail = append(tail, rotate(start, c, penTurn*3*t))
	}
	slices.Reverse(right)
	return slices.Concat(left, tail, right, head)
}
