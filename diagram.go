package main

// Diagram with automatic layout: Claude gives the nodes and the connections, the server works out the coordinates.
// Layered layout (a plain form of Sugiyama): break cycles → assign layers by the longest path → order by the
// average of the neighbours (fewer crossings) → place the layers centred.
// Arrows are tied to shapes (from/to), so they follow when the user moves boxes.

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
)

type diagramNode struct {
	ID      string     `json:"id" jsonschema:"node id (English, short; e.g. api-server)"`
	Label   string     `json:"label" jsonschema:"text in the box (\\n for more lines); for a table the name of the table"`
	Shape   string     `json:"shape,omitempty" jsonschema:"rect (default) | ellipse | diamond (decision) | pill (start/end) | data (input/output) | cylinder (database) | document | subroutine (sub-process) | hexagon (preparation) | cloud (outside system) | table (database table)"`
	Columns []string   `json:"columns,omitempty" jsonschema:"table: columns, each \"name type PK|FK|UK\" (e.g. user_id int FK)"`
	Lane    string     `json:"lane,omitempty" jsonschema:"name of the lane (swimlane): the person / unit doing the work; lanes stand in the order they first appear"`
	Color   string     `json:"color,omitempty" jsonschema:"blue (default) | green | red | orange | purple | gray | yellow"`
	W       *float64   `json:"w,omitempty" jsonschema:"optional width (left out: from the text)"`
	H       *float64   `json:"h,omitempty" jsonschema:"optional height"`
	Sources []sourceIn `json:"sources,omitempty" jsonschema:"sources of the claim (in research): address + a short quote that is on the page word for word; the server looks for the quote on the page"`
}

type diagramEdge struct {
	From    string `json:"from" jsonschema:"id of the source node"`
	To      string `json:"to" jsonschema:"id of the target node"`
	Label   string `json:"label,omitempty" jsonschema:"text in the middle of the arrow (short)"`
	FromRow string `json:"fromRow,omitempty" jsonschema:"if from is a table, the column the arrow leaves from"`
	ToRow   string `json:"toRow,omitempty" jsonschema:"if to is a table, the column the arrow goes to"`
	Head    string `json:"head,omitempty" jsonschema:"end at to: arrow (default) | none | one (exactly one) | zero-one | many (one or more) | zero-many | triangle (inheritance) | diamond (part of)"`
	Tail    string `json:"tail,omitempty" jsonschema:"end at from, same values (default none). Left out between two tables: tail many, head one, from FK to PK"`
	Dashed  bool   `json:"dashed,omitempty" jsonschema:"dashed line (optional / weak relation)"`
}

type diagramIn struct {
	Board     string        `json:"board" jsonschema:"board id"`
	ID        string        `json:"id,omitempty" jsonschema:"id of the diagram (default: diagram). Calling again with the same id updates the diagram: it keeps its place, nodes and arrows that are gone are deleted"`
	Nodes     []diagramNode `json:"nodes" jsonschema:"nodes"`
	Edges     []diagramEdge `json:"edges,omitempty" jsonschema:"connections (arrows)"`
	Direction string        `json:"direction,omitempty" jsonschema:"down (default, top to bottom) | right (left to right; always this for tables)"`
	Lines     string        `json:"lines,omitempty" jsonschema:"straight (default) | elbow: arrows with corners, the draw.io look; elbow by itself if there are tables or lanes"`
	X         *float64      `json:"x,omitempty" jsonschema:"top left corner x (left out: its old place on an update, else right of the existing drawing)"`
	Y         *float64      `json:"y,omitempty" jsonschema:"top left corner y"`
	Style     string        `json:"style,omitempty" jsonschema:"sketch (default, hand-drawn) | clean (straight lines)"`
	Research  bool          `json:"research,omitempty" jsonschema:"research diagram: every node is a claim (one with a ? in its text counts as a question); without sources it is shown grey and dashed, with sources '↗ 2 sources ✓' is written below it"`
	Frame     string        `json:"frame,omitempty" jsonschema:"puts the diagram into a phase frame with this name (e.g. 'Phase 1 · Research'): the user moves the frame with its contents and folds it"`
}

var palette = map[string][2]string{
	"blue": {"#1971c2", "#a5d8ff"}, "green": {"#2f9e44", "#b2f2bb"}, "red": {"#e03131", "#ffc9c9"},
	"orange": {"#e8590c", "#ffd8a8"}, "purple": {"#9c36b5", "#eebefa"}, "gray": {"#868e96", "#e9ecef"},
	"yellow": {"#f08c00", "#ffec99"},
}

const (
	nodeFont  = 20.0
	nodeGap   = 60.0 // between nodes of the same layer
	rankGap   = 90.0 // between layers
	labelRank = 40.0 // added between layers if an arrow has a label
	dummySize = 30.0 // strip set aside for a middle point of a long arrow
)

// buildDiagram makes the operations of the diagram: deletes what is left over from the old group, writes nodes and arrows.
func buildDiagram(in diagramIn, existing []Element) ([]Op, []string, string, error) {
	gid := in.ID
	if gid == "" {
		gid = "diagram"
	}
	if len(in.Nodes) == 0 {
		return nil, nil, "", fmt.Errorf("at least one node is required")
	}
	idx := make(map[string]int, len(in.Nodes))
	for i, n := range in.Nodes {
		if n.ID == "" {
			return nil, nil, "", fmt.Errorf("node %d: id is required", i)
		}
		if _, dup := idx[n.ID]; dup {
			return nil, nil, "", fmt.Errorf("node id used twice: %q", n.ID)
		}
		idx[n.ID] = i
	}
	byID := map[string]Element{}
	for _, e := range existing {
		byID[str(e, "id")] = e
	}
	for _, n := range in.Nodes {
		if e, ok := byID[n.ID]; ok && str(e, "group") != gid {
			return nil, nil, "", fmt.Errorf("the id %q is used by another element on the board; give the node another id", n.ID)
		}
	}
	type edge struct{ u, v int }
	var edges []edge
	for i, e := range in.Edges {
		u, ok1 := idx[e.From]
		v, ok2 := idx[e.To]
		if !ok1 || !ok2 {
			return nil, nil, "", fmt.Errorf("connection %d: %q → %q, not among the nodes", i, e.From, e.To)
		}
		edges = append(edges, edge{u, v})
	}
	N := len(in.Nodes)
	tables := slices.ContainsFunc(in.Nodes, func(n diagramNode) bool { return n.Shape == "table" })
	lanes := slices.ContainsFunc(in.Nodes, func(n diagramNode) bool { return n.Lane != "" })
	down := in.Direction != "right" && !tables
	elbow := in.Lines == "elbow" || tables || lanes
	labels := make([]string, N)
	in.Edges = slices.Clone(in.Edges)
	for i, n := range in.Nodes {
		if n.Shape != "ellipse" && n.Shape != "diamond" && n.Shape != "rect" && (n.Shape == "lifeline" || !textIn(n.Shape, rectShapes)) {
			return nil, nil, "", fmt.Errorf("node %q: unknown shape %q (rect, ellipse, diamond, %s; for a sequence diagram draw_sequence)", n.ID, n.Shape, strings.Join(rectShapes[:len(rectShapes)-1], ", "))
		}
		labels[i] = n.Label
		if n.Shape == "table" {
			labels[i] = strings.Join(append([]string{n.Label}, n.Columns...), "\n")
		}
	}
	for k := range in.Edges {
		e := &in.Edges[k]
		from, to := in.Nodes[idx[e.From]], in.Nodes[idx[e.To]]
		if from.Shape == "table" && to.Shape == "table" && e.Head == "" && e.Tail == "" {
			e.Head, e.Tail = "one", "many"
		}
		for _, p := range []struct {
			row   string
			node  diagramNode
			field string
		}{{e.FromRow, from, "fromRow"}, {e.ToRow, to, "toRow"}} {
			probe := Element{"type": "rect", "shape": p.node.Shape, "label": labels[idx[p.node.ID]]}
			if _, ok := rowY(probe, p.row); p.row != "" && !ok {
				return nil, nil, "", fmt.Errorf("connection %s → %s: the table %q has no column %q (%s)", e.From, e.To, p.node.ID, p.row, p.field)
			}
		}
	}

	// Sizes: the text should fit with room to spare (in line with labelRoom in geometry.go).
	ws, hs := make([]float64, N), make([]float64, N)
	for i, n := range in.Nodes {
		tw, th := textSize(labels[i], nodeFont)
		switch n.Shape {
		case "ellipse":
			ws[i], hs[i] = max(150, tw/0.72+24), max(76, th/0.72+16)
		case "diamond":
			ws[i], hs[i] = max(170, tw/0.5+16), max(100, th/0.5+12)
		case "table":
			tw, th = tableSize(labels[i], tableFont)
			ws[i], hs[i] = max(160, tw+12), th
		case "data", "hexagon":
			ws[i], hs[i] = max(160, tw+72), max(64, th+32)
		case "cylinder":
			ws[i], hs[i] = max(140, tw+48), max(92, th+56)
		case "document":
			ws[i], hs[i] = max(140, tw+48), max(80, th+46)
		case "subroutine":
			ws[i], hs[i] = max(150, tw+68), max(64, th+32)
		case "cloud":
			ws[i], hs[i] = max(170, tw/0.7+20), max(100, th/0.55+16)
		default:
			ws[i], hs[i] = max(140, tw+48), max(64, th+32)
		}
		if n.W != nil && *n.W > 0 {
			ws[i] = *n.W
		}
		if n.H != nil && *n.H > 0 && n.Shape != "table" {
			hs[i] = *n.H
		}
	}

	// 1) Break cycles: in the DFS an edge back to a node on the stack is a back edge and counts as reversed for the layers.
	out := make([][]int, N)
	for _, e := range edges {
		if e.u != e.v {
			out[e.u] = append(out[e.u], e.v)
		}
	}
	state := make([]int, N) // 0 not seen, 1 on the stack, 2 done
	back := map[[2]int]bool{}
	var dfs func(int)
	dfs = func(u int) {
		state[u] = 1
		for _, v := range out[u] {
			switch state[v] {
			case 0:
				dfs(v)
			case 1:
				back[[2]int{u, v}] = true
			}
		}
		state[u] = 2
	}
	for i := range N {
		if state[i] == 0 {
			dfs(i)
		}
	}
	// 2) Layers by the longest path.
	preds := make([][]int, N)
	for _, e := range edges {
		if e.u == e.v {
			continue
		}
		u, v := e.u, e.v
		if back[[2]int{u, v}] {
			u, v = v, u
		}
		preds[v] = append(preds[v], u)
	}
	layer := make([]int, N)
	for i := range layer {
		layer[i] = -1
	}
	var depth func(int, int) int
	depth = func(v, guard int) int {
		if layer[v] >= 0 {
			return layer[v]
		}
		if guard > N {
			return 0
		}
		l := 0
		for _, u := range preds[v] {
			l = max(l, depth(u, guard+1)+1)
		}
		layer[v] = l
		return l
	}
	L := 0
	for i := range N {
		L = max(L, depth(i, 0)+1)
	}
	// Long connections: a middle point (dummy node) goes into every layer in between. Middle points take part in the ordering,
	// so the arrow runs in a strip of its own and does not cut through boxes.
	chains := make([][]int, len(edges)) // the chain of nodes of each connection from top to bottom
	for k, e := range edges {
		if e.u == e.v {
			continue
		}
		u, v := e.u, e.v
		if layer[u] > layer[v] {
			u, v = v, u
		}
		chain := []int{u}
		for l := layer[u] + 1; l < layer[v]; l++ {
			chain = append(chain, len(layer))
			layer = append(layer, l)
			ws, hs = append(ws, dummySize), append(hs, dummySize)
		}
		chains[k] = append(chain, v)
	}
	M := len(layer) // real + dummy nodes
	layers := make([][]int, L)
	for i := range M {
		layers[layer[i]] = append(layers[layer[i]], i)
	}
	// 3) Order by the average place of the neighbours (a few rounds down and up).
	nbr := make([][]int, M)
	for _, ch := range chains {
		for k := 1; k < len(ch); k++ {
			nbr[ch[k-1]] = append(nbr[ch[k-1]], ch[k])
			nbr[ch[k]] = append(nbr[ch[k]], ch[k-1])
		}
	}
	pos := make([]float64, M)
	setPos := func() {
		for _, ly := range layers {
			for k, v := range ly {
				pos[v] = float64(k)
			}
		}
	}
	laneNames := []string{}
	laneOf := make([]int, M)
	for i, n := range in.Nodes {
		k := slices.Index(laneNames, n.Lane)
		if k < 0 {
			k = len(laneNames)
			laneNames = append(laneNames, n.Lane)
		}
		laneOf[i] = k
	}
	for _, ch := range chains {
		for _, d := range ch {
			if d >= N {
				laneOf[d] = laneOf[ch[0]]
			}
		}
	}
	setPos()
	sweep := func(l, ref int) {
		bc := map[int]float64{}
		for _, v := range layers[l] {
			sum, n := 0.0, 0
			for _, u := range nbr[v] {
				if layer[u] == ref {
					sum += pos[u]
					n++
				}
			}
			if n > 0 {
				bc[v] = sum / float64(n)
			} else {
				bc[v] = pos[v]
			}
		}
		sort.SliceStable(layers[l], func(a, b int) bool {
			va, vb := layers[l][a], layers[l][b]
			if laneOf[va] != laneOf[vb] {
				return laneOf[va] < laneOf[vb]
			}
			return bc[va] < bc[vb]
		})
		setPos()
	}
	for range 4 {
		for l := 1; l < L; l++ {
			sweep(l, l-1)
		}
		for l := L - 2; l >= 0; l-- {
			sweep(l, l+1)
		}
	}

	rough := 1.0
	if in.Style == "clean" {
		rough = 0
	}
	els := make([]Element, N)
	for i, n := range in.Nodes {
		col, ok := palette[n.Color]
		if !ok {
			col = palette["blue"]
		}
		el := Element{
			"id": n.ID, "type": "rect", "group": gid, "w": round1(ws[i]), "h": round1(hs[i]),
			"label": labels[i], "fontSize": nodeFont, "stroke": col[0], "fill": col[1], "fillStyle": "solid",
			"roughness": rough,
		}
		switch n.Shape {
		case "ellipse", "diamond":
			el["type"] = n.Shape
		case "", "rect":
			el["round"] = true
		default:
			el["shape"] = n.Shape
		}
		if n.Shape == "table" {
			el["fontSize"] = tableFont
		}
		if in.Research && !strings.Contains(n.Label, "?") { // a question box is not a claim
			el["claim"] = true
		}
		if len(n.Sources) > 0 {
			el["sources"] = normSources(n.Sources)
		}
		if old, ok := byID[n.ID]; ok {
			if s, ok := old["seed"]; ok {
				el["seed"] = s // keep the same hand-drawn wobble
			}
		}
		els[i] = el
	}

	// 4) Coordinates (local; moved to the starting point later).
	hasLabels := slices.ContainsFunc(in.Edges, func(e diagramEdge) bool { return e.Label != "" })
	gap := rankGap
	if hasLabels {
		gap += labelRank
	}
	along := func(i int) float64 { // size along the layer
		if down {
			return ws[i]
		}
		return hs[i]
	}
	cross := func(i int) float64 { // size across the layers
		if down {
			return hs[i]
		}
		return ws[i]
	}
	inGap := nodeGap
	if !down {
		inGap = 36
	}
	spans := make([]float64, L)
	widest := 0.0
	for l, ly := range layers {
		for k, v := range ly {
			spans[l] += along(v)
			if k > 0 {
				spans[l] += inGap
			}
		}
		widest = max(widest, spans[l])
	}
	px, py := make([]float64, M), make([]float64, M)
	var routes []elbowRoute
	var frames []laneFrame
	if elbow {
		g := elbowGraph{down: down, layers: layers, layer: layer, ws: ws, hs: hs, nodes: els, lane: laneOf, lanes: laneNames, in: in.Edges, labelGap: gap - rankGap}
		for _, e := range edges {
			g.edges = append(g.edges, [2]int{e.u, e.v})
		}
		routes, frames = g.layout()
		for i, e := range els {
			px[i], py[i] = num(e, "x", 0), num(e, "y", 0)
		}
		layers = nil
	}
	at := 0.0
	for l, ly := range layers {
		depthL := 0.0
		for _, v := range ly {
			depthL = max(depthL, cross(v))
		}
		c := (widest - spans[l]) / 2
		for _, v := range ly {
			a, b := c, at+(depthL-cross(v))/2
			if down {
				px[v], py[v] = a, b
			} else {
				px[v], py[v] = b, a
			}
			c += along(v) + inGap
		}
		at += depthL + gap
	}

	// 5) Starting point: the given one, else the place of the old diagram, else right of the existing drawing.
	ox, oy := placeGroup(existing, gid, in.X, in.Y)

	keep := map[string]bool{}
	var puts []Op
	var touched []string
	var behind []any // lanes behind everything
	for k, f := range frames {
		if laneNames[k] == "" {
			continue
		}
		id := fmt.Sprintf("%s-lane-%d", gid, k+1)
		base := Element{"type": "rect", "group": gid, "x": round1(ox + f.x), "y": round1(oy + f.y), "stroke": "#868e96", "roughness": 0.0, "strokeWidth": 1.0, "seed": 1.0}
		frame, head := cloneMap(base), cloneMap(base)
		frame["id"], frame["w"], frame["h"] = id, f.w, f.h
		head["id"], head["w"], head["h"] = id+"-title", f.headW, f.headH
		head["label"], head["fontSize"], head["fill"], head["fillStyle"], head["labelColor"] = laneNames[k], 18.0, "#e9ecef", "solid", "#343a40"
		for _, e := range []Element{frame, head} {
			keep[str(e, "id")] = true
			behind = append(behind, str(e, "id"))
			puts = append(puts, Op{"op": "put", "element": e})
		}
	}
	for i, n := range in.Nodes {
		el := els[i]
		el["x"], el["y"] = round1(ox+px[i]), round1(oy+py[i])
		keep[n.ID] = true
		touched = append(touched, n.ID)
		puts = append(puts, Op{"op": "put", "element": el})
	}
	pair := map[[2]string]bool{}
	for _, e := range in.Edges {
		pair[[2]string{e.From, e.To}] = true
	}
	used := map[string]int{}
	center := func(i int) (float64, float64) { return ox + px[i] + ws[i]/2, oy + py[i] + hs[i]/2 }
	for k, e := range in.Edges {
		id := e.From + "--" + e.To
		used[id]++
		if used[id] > 1 {
			id = fmt.Sprintf("%s-%d", id, used[id])
		}
		el := Element{
			"id": id, "type": "arrow", "group": gid, "from": e.From, "to": e.To,
			"x": 0.0, "y": 0.0, "points": []any{[]any{0.0, 0.0}, []any{0.0, 0.0}}, "roughness": rough,
		}
		ia, ib := idx[e.From], idx[e.To]
		for f, v := range map[string]string{"fromRow": e.FromRow, "toRow": e.ToRow, "head": e.Head, "tail": e.Tail} {
			if v != "" {
				el[f] = v
			}
		}
		if elbow {
			el["elbow"] = "x"
			if down {
				el["elbow"] = "y"
			}
			if r := routes[k]; r.via != nil {
				el["via"] = r.via
			} else if r.bend != 0 {
				el["bend"] = r.bend
			}
		} else if ch := chains[k]; len(ch) > 2 {
			// a smooth arrow through the middle points (the chain goes from top to bottom; the arrow from → to)
			if ch[0] != ia {
				ch = slices.Clone(ch)
				slices.Reverse(ch)
			}
			x0, y0 := center(ch[0])
			pts := make([]any, len(ch))
			for j, n := range ch {
				cx, cy := center(n)
				pts[j] = []any{round1(cx - x0), round1(cy - y0)}
			}
			el["x"], el["y"], el["points"], el["curve"] = round1(x0), round1(y0), pts, true
		}
		ax, ay := center(ia)
		bx, by := center(ib)
		bend := 0.0
		if !elbow && len(chains[k]) == 2 && pair[[2]string{e.To, e.From}] && e.From != e.To {
			bend = 28 // a connection both ways: a curve, so that the arrows do not lie on each other
		}
		if bend != 0 {
			mx, my := (ax+bx)/2, (ay+by)/2
			dx, dy := bx-ax, by-ay
			l := math.Max(math.Hypot(dx, dy), 1)
			mx, my = mx-dy/l*bend, my+dx/l*bend
			el["x"], el["y"] = round1(ax), round1(ay)
			el["points"] = []any{[]any{0.0, 0.0}, []any{round1(mx - ax), round1(my - ay)}, []any{round1(bx - ax), round1(by - ay)}}
			el["curve"] = true
		}
		if e.Label != "" {
			el["label"] = e.Label
			el["fontSize"] = 16.0
		}
		if e.Dashed {
			el["strokeStyle"] = "dashed"
		}
		if old, ok := byID[id]; ok {
			if s, ok := old["seed"]; ok {
				el["seed"] = s
			}
		}
		keep[id] = true
		puts = append(puts, Op{"op": "put", "element": el})
	}
	if in.Frame != "" {
		if el, ok := phaseFrame(gid, in.Frame, puts, byID); ok {
			puts = append([]Op{{"op": "put", "element": el}}, puts...)
			keep[str(el, "id")] = true
			behind = append([]any{str(el, "id")}, behind...)
		}
	}
	ops, removed := dropOld(existing, gid, keep, puts)
	if len(behind) > 0 {
		ops = append(ops, Op{"op": "order", "ids": behind})
	}
	var x1, y1 float64
	for _, f := range frames {
		x1, y1 = max(x1, f.x+f.w), max(y1, f.y+f.h)
	}
	for i := range N {
		x1, y1 = max(x1, px[i]+ws[i]), max(y1, py[i]+hs[i])
	}
	info := fmt.Sprintf("diagram %q: %d nodes, %d arrows, %d layers · area (%.0f, %.0f) → (%.0f, %.0f)",
		gid, N, len(in.Edges), L, ox, oy, ox+x1, oy+y1)
	return ops, touched, info + removed, nil
}

// placeGroup is the top left corner of the drawing: the given one, else the old place of the same drawing, else right of what is on the board.
func placeGroup(existing []Element, gid string, x, y *float64) (ox, oy float64) {
	ox, oy = 100, 100
	oldX, oldY, haveOld := math.Inf(1), math.Inf(1), false
	bx1, by0, haveAny := math.Inf(-1), math.Inf(1), false
	for _, e := range existing {
		s, ok := shapeOf(e)
		if !ok {
			continue
		}
		if str(e, "group") == gid {
			oldX, oldY, haveOld = min(oldX, s.x), min(oldY, s.y), true
			continue
		}
		bx1, by0, haveAny = max(bx1, s.x+s.w), min(by0, s.y), true
	}
	switch {
	case haveOld:
		ox, oy = oldX, oldY
	case haveAny:
		ox, oy = math.Round(bx1+150), math.Round(by0)
	}
	if x != nil {
		ox = *x
	}
	if y != nil {
		oy = *y
	}
	return ox, oy
}

// dropOld deletes elements that are gone from an updated drawing; returns the operations and the note for the result.
func dropOld(existing []Element, gid string, keep map[string]bool, puts []Op) ([]Op, string) {
	var gone []any
	var names []string
	for _, e := range existing {
		if id := str(e, "id"); str(e, "group") == gid && !keep[id] {
			gone, names = append(gone, id), append(names, id)
		}
	}
	if len(gone) == 0 {
		return puts, ""
	}
	return append([]Op{{"op": "remove", "ids": gone}}, puts...), " · deleted: " + strings.Join(names, ", ")
}

// phaseFrame is a phase frame (shape:frame) around the drawn elements: its title sits above it, the user moves
// and folds it with what is inside. A redraw keeps what the user changed on it (folded, colour).
func phaseFrame(gid, title string, puts []Op, byID map[string]Element) (Element, bool) {
	const pad = 40.0
	var b [4]float64
	n := 0
	for _, op := range puts {
		e, _ := op["element"].(Element)
		if t := str(e, "type"); e == nil || t == "arrow" || t == "line" {
			continue // arrows get their place from the nodes later (routeArrows); the nodes are enough
		}
		eb := elemBounds(e)
		if n == 0 {
			b = eb
		} else {
			b = [4]float64{min(b[0], eb[0]), min(b[1], eb[1]), max(b[2], eb[2]), max(b[3], eb[3])}
		}
		n++
	}
	if n == 0 {
		return nil, false
	}
	id := gid + "-frame"
	el := Element{"id": id, "type": "rect", "shape": "frame", "group": gid, "label": title, "fontSize": 22.0,
		"x": round1(b[0] - pad), "y": round1(b[1] - pad), "w": round1(b[2] - b[0] + 2*pad), "h": round1(b[3] - b[1] + 2*pad),
		"stroke": "#868e96", "fill": "#f8f9fa", "fillStyle": "solid", "roughness": 0.0, "strokeWidth": 1.0, "seed": 1.0}
	if old, ok := byID[id]; ok {
		for _, k := range []string{"folded", "fill", "stroke"} {
			if v, ok := old[k]; ok {
				el[k] = v
			}
		}
	}
	return el, true
}
