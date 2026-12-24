package main

// Layout with cornered arrows (the draw.io look): ER diagram, flow with lanes. The layers are found in diagram.go; here
// the space between layers (the "gap") is divided into tracks and every arrow turns in its own track. Arrows that skip a layer
// or go back run through a free corridor between the boxes: no arrow passes over a box.
//
// Axes: the main axis is the direction in which the layers go (x for right, y for down), the cross axis is at right angles to it.

import (
	"math"
	"slices"
	"sort"
)

const (
	trackGap   = 16.0 // between two turns in the same gap
	trackEdge  = 30.0 // least distance from the box to the first turn (room for the crow's foot)
	laneHead   = 40.0 // title of a lane
	lanePad    = 24.0
	channelGap = 14.0 // least distance of the corridor from a box
)

type elbowGraph struct {
	down     bool
	layers   [][]int // in order; N and above are dummy nodes, they take no room here
	layer    []int
	ws, hs   []float64
	nodes    []Element // without a place; layout writes x / y
	lane     []int     // node → lane
	lanes    []string  // "" = without a frame
	edges    [][2]int
	in       []diagramEdge
	labelGap float64
}

type laneFrame struct{ x, y, w, h, headW, headH float64 }

type elbowRoute struct {
	bend float64
	via  []any
}

// layout places the nodes (top left corner 0,0) and returns where the arrows turn and the frames of the lanes.
func (g *elbowGraph) layout() ([]elbowRoute, []laneFrame) {
	along := func(i int) float64 { // size on the cross axis
		if g.down {
			return g.ws[i]
		}
		return g.hs[i]
	}
	depth := func(i int) float64 { // size on the main axis
		if g.down {
			return g.hs[i]
		}
		return g.ws[i]
	}
	gap := 36.0
	if g.down {
		gap = nodeGap
	}

	// 1) Cross axis: every lane is a band; the nodes of a layer stand in the middle of the band.
	N, L := len(g.nodes), len(g.layers)
	cell := make([][][]int, L) // layer → lane → nodes
	width := make([]float64, len(g.lanes))
	span := func(ids []int) float64 {
		s := 0.0
		for k, i := range ids {
			s += along(i)
			if k > 0 {
				s += gap
			}
		}
		return s
	}
	headMain := 0.0 // room the title takes on the main axis
	named := slices.ContainsFunc(g.lanes, func(s string) bool { return s != "" })
	for k, name := range g.lanes {
		tw, th := textSize(name, 18)
		if name == "" {
			continue
		}
		if g.down {
			width[k], headMain = tw+32, laneHead
		} else {
			width[k], headMain = th+32, max(headMain, tw+32)
		}
	}
	for l, ly := range g.layers {
		cell[l] = make([][]int, len(g.lanes))
		for _, i := range ly {
			if i < N {
				cell[l][g.lane[i]] = append(cell[l][g.lane[i]], i)
			}
		}
		for k := range g.lanes {
			w := span(cell[l][k])
			if g.lanes[k] != "" {
				w += 2 * lanePad
			}
			width[k] = max(width[k], w)
		}
	}
	start := make([]float64, len(g.lanes)+1)
	for k, w := range width {
		start[k+1] = start[k] + w
	}
	cross := make([]float64, N)
	for l := range cell {
		for k, ids := range cell[l] {
			c := start[k] + (width[k]-span(ids))/2
			for _, i := range ids {
				cross[i] = c
				c += along(i) + gap
			}
		}
	}
	center := func(i int) float64 { return cross[i] + along(i)/2 }
	port := func(i int, row string) float64 { // where the arrow touches the shape (on the cross axis)
		e := cloneMap(g.nodes[i])
		e["y"] = cross[i]
		if y, ok := rowY(e, row); ok {
			return y
		}
		return center(i)
	}

	// 2) The upright pieces in the gaps for every arrow. Gap k: after layer k (−1 = at the very start).
	type seg struct {
		edge, part int // part: 0 single turn, 1 out to the corridor, 2 in from the corridor
		c1, c2     float64
		key        [2]float64 // arrows leaving the same source share a track
	}
	gutters := make([][]seg, L+1) // index = gap + 1
	channel := make([]float64, len(g.edges))
	type lanePath struct {
		at     float64
		pad    float64 // half width with its text
		lo, hi int
	}
	var used []lanePath
	for k, e := range g.edges {
		u, v := e[0], e[1]
		if u == v {
			continue
		}
		c1, c2 := port(u, g.in[k].FromRow), port(v, g.in[k].ToRow)
		key := [2]float64{float64(u), c1}
		if g.layer[v] == g.layer[u]+1 {
			if math.Abs(c1-c2) >= 1 {
				gutters[g.layer[u]+1] = append(gutters[g.layer[u]+1], seg{k, 0, c1, c2, key})
			}
			continue
		}
		lo, hi := g.layer[u]+1, g.layer[v]-1
		if g.layer[v] <= g.layer[u] {
			lo, hi = g.layer[v], g.layer[u]
		}
		pad := channelGap
		if label := g.in[k].Label; label != "" { // the text stands in the middle of the corridor
			tw, th := textSize(label, 16)
			if g.down {
				pad = max(pad, tw/2+8)
			} else {
				pad = max(pad, th/2+4)
			}
		}
		type interval struct{ a, b float64 }
		var boxes []interval
		for l := lo; l <= hi; l++ {
			for _, i := range g.layers[l] {
				if i < N {
					boxes = append(boxes, interval{cross[i] - pad, cross[i] + along(i) + pad})
				}
			}
		}
		for _, p := range used {
			if p.lo <= hi && p.hi >= lo {
				boxes = append(boxes, interval{p.at - max(p.pad, pad), p.at + max(p.pad, pad)})
			}
		}
		cand := []float64{c1, c2}
		for _, b := range boxes {
			cand = append(cand, b.a-4, b.b+4)
		}
		best, cost := 0.0, math.Inf(1)
		for _, x := range cand {
			free := !slices.ContainsFunc(boxes, func(b interval) bool { return x > b.a && x < b.b })
			if c := math.Abs(x-c1) + math.Abs(x-c2); free && c < cost {
				best, cost = x, c
			}
		}
		channel[k] = best
		used = append(used, lanePath{best, pad, lo, hi})
		gutters[g.layer[u]+1] = append(gutters[g.layer[u]+1], seg{k, 1, c1, best, key})
		gutters[g.layer[v]] = append(gutters[g.layer[v]], seg{k, 2, best, c2, [2]float64{-1 - float64(k), 0}})
	}

	// 3) Tracks: of those going down the lower one turns first, of those going up the upper one (fewer crossings).
	track := make([]map[[2]float64]int, L+1)
	size := make([]float64, L+1)
	for gi, segs := range gutters {
		sort.SliceStable(segs, func(a, b int) bool {
			da, db := segs[a].c2 > segs[a].c1, segs[b].c2 > segs[b].c1
			if da != db {
				return da
			}
			if da {
				return segs[a].c1 > segs[b].c1
			}
			return segs[a].c1 < segs[b].c1
		})
		track[gi] = map[[2]float64]int{}
		for _, s := range segs {
			if _, ok := track[gi][s.key]; !ok {
				track[gi][s.key] = len(track[gi])
			}
		}
		n := float64(len(track[gi]))
		switch {
		case gi > 0 && gi < L:
			size[gi] = max(rankGap+g.labelGap, 2*trackEdge+n*trackGap)
		case n > 0:
			size[gi] = trackEdge + n*trackGap
		}
	}

	// 4) Main axis.
	main := make([]float64, N)
	from := make([]float64, L+1) // where the gap starts
	at := headMain
	if named {
		at += lanePad
	}
	from[0] = at
	at += size[0]
	for l := range cell {
		d := 0.0
		for _, ids := range cell[l] {
			for _, i := range ids {
				d = max(d, depth(i))
			}
		}
		for _, ids := range cell[l] {
			for _, i := range ids {
				main[i] = at + (d-depth(i))/2
			}
		}
		at += d
		from[l+1] = at
		at += size[l+1]
	}
	turn := func(gi int, key [2]float64) float64 {
		a, b := from[gi], from[gi]+size[gi]
		if gi > 0 {
			a += trackEdge
		}
		if gi < L {
			b -= trackEdge
		}
		return a + (b-a)*(float64(track[gi][key])+0.5)/float64(len(track[gi]))
	}

	// 5) Let the top left corner be 0,0: drawing again must not move the diagram.
	minC, maxC := 0.0, start[len(g.lanes)]
	if named {
		for _, p := range used {
			minC, maxC = min(minC, p.at-p.pad), max(maxC, p.at+p.pad)
		}
	} else {
		minC = slices.Min(cross)
	}
	minM := 0.0
	if !named {
		minM = slices.Min(main)
	}
	for i := range N {
		c, m := round1(cross[i]-minC), round1(main[i]-minM)
		if g.down {
			g.nodes[i]["x"], g.nodes[i]["y"] = c, m
		} else {
			g.nodes[i]["x"], g.nodes[i]["y"] = m, c
		}
	}

	// 6) Turn the bends into the arrow's own fields (the same edge calculation as elbowPoints).
	edgeAt := func(i int, d, gap float64) float64 {
		s, _ := shapeOf(g.nodes[i])
		if g.down {
			_, y := edgePoint(s, s.cx(), s.cy()+d*1e6, gap)
			return y
		}
		x, _ := edgePoint(s, s.cx()+d*1e6, s.cy(), gap)
		return x
	}
	routes := make([]elbowRoute, len(g.edges))
	for gi, segs := range gutters {
		for _, s := range segs {
			u, v := g.edges[s.edge][0], g.edges[s.edge][1]
			m1 := edgeAt(u, 1, headGap(g.in[s.edge].Tail))
			m2 := edgeAt(v, -1, headGap(g.in[s.edge].Head))
			t := turn(gi, s.key) - minM
			r := &routes[s.edge]
			if s.part == 0 {
				r.bend = math.Round((t-m1)/(m2-m1)*1000) / 1000
				continue
			}
			if r.via == nil {
				r.via = []any{0.0, round1(channel[s.edge] - center(u)), 0.0}
			}
			if s.part == 1 {
				r.via[0] = round1(t - m1)
			} else {
				r.via[2] = round1(m2 - t)
			}
		}
	}

	// 7) Frames of the lanes.
	if !named {
		return routes, nil
	}
	frames := make([]laneFrame, len(g.lanes))
	for k := range g.lanes {
		a, b := start[k]-minC, start[k+1]-minC
		if k == 0 {
			a = 0
		}
		if k == len(g.lanes)-1 {
			b = maxC - minC
		}
		end := at + lanePad
		if g.down {
			frames[k] = laneFrame{round1(a), 0, round1(b - a), round1(end), round1(b - a), headMain}
		} else {
			frames[k] = laneFrame{0, round1(a), round1(end), round1(b - a), headMain, round1(b - a)}
		}
	}
	return routes, frames
}
