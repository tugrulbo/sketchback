package main

// Technical drawing: Claude gives parts and dimensions in millimetres; the server picks the scale, turns them into board
// pixels and places them with straight lines (not hand-drawn). Dimensions are "dim" elements: the value is worked out from the
// length, and changes when the user moves an end. Updated by group id like a diagram.

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
)

type techPart struct {
	ID         string      `json:"id,omitempty" jsonschema:"part id (English, short; e.g. base-plate)"`
	Shape      string      `json:"shape" jsonschema:"rect | circle | polygon (closed) | line (open)"`
	X          *float64    `json:"x,omitempty" jsonschema:"rect: top left corner x (mm)"`
	Y          *float64    `json:"y,omitempty" jsonschema:"rect: top left corner y (mm; grows downwards)"`
	W          *float64    `json:"w,omitempty" jsonschema:"rect: width (mm)"`
	H          *float64    `json:"h,omitempty" jsonschema:"rect: height (mm)"`
	CX         *float64    `json:"cx,omitempty" jsonschema:"circle: centre x (mm)"`
	CY         *float64    `json:"cy,omitempty" jsonschema:"circle: centre y (mm)"`
	D          *float64    `json:"d,omitempty" jsonschema:"circle: diameter (mm)"`
	Points     [][]float64 `json:"points,omitempty" jsonschema:"polygon / line: [[x,y], ...] mm, absolute"`
	Style      string      `json:"style,omitempty" jsonschema:"outline (default, visible edge) | hidden (hidden edge, dashed) | center (centre line) | section (section, hatched)"`
	Color      string      `json:"color,omitempty" jsonschema:"line colour: dark (default) | blue | green | red | orange | purple | gray"`
	Fill       string      `json:"fill,omitempty" jsonschema:"light fill colour (optional): blue | green | red | orange | purple | gray | yellow"`
	Label      string      `json:"label,omitempty" jsonschema:"text inside a rect/circle (short)"`
	CenterMark bool        `json:"center_mark,omitempty" jsonschema:"circle: draw a centre mark through the centre (for holes)"`
}

type techDim struct {
	ID       string    `json:"id,omitempty" jsonschema:"dimension id (optional)"`
	From     []float64 `json:"from" jsonschema:"first measured point [x, y] mm"`
	To       []float64 `json:"to" jsonschema:"second measured point [x, y] mm"`
	Axis     string    `json:"axis,omitempty" jsonschema:"x (horizontal distance) | y (vertical distance) | aligned (straight between two points). Left out: x if the points are at the same height, y if above each other, else aligned"`
	Side     string    `json:"side,omitempty" jsonschema:"side of the dimension line: below | above | left | right (default: below for x, right for y)"`
	Distance *float64  `json:"distance,omitempty" jsonschema:"distance of the dimension line from the outermost point on that side (mm). Left out ~30 px; dimensions on the same side are staggered automatically"`
	Prefix   string    `json:"prefix,omitempty" jsonschema:"before the value: like Ø (diameter), R (radius), M (screw)"`
	Suffix   string    `json:"suffix,omitempty" jsonschema:"after the value: a tolerance like ' ±0.2'"`
	Text     string    `json:"text,omitempty" jsonschema:"write this instead of the computed value (e.g. 'T + 0.3')"`
}

type techNote struct {
	ID   string   `json:"id,omitempty"`
	X    float64  `json:"x" jsonschema:"mm"`
	Y    float64  `json:"y" jsonschema:"mm"`
	Text string   `json:"text"`
	Size *float64 `json:"size,omitempty" jsonschema:"text size px (default 16)"`
}

type technicalIn struct {
	Board string     `json:"board" jsonschema:"board id"`
	ID    string     `json:"id,omitempty" jsonschema:"id of the drawing (default: drawing). Calling again with the same id updates the drawing (it keeps its place, elements that are gone are deleted). Use separate ids for different views of a part (e.g. leg-front, leg-side)"`
	Title string     `json:"title,omitempty" jsonschema:"title of the drawing (e.g. 'Leg · side section'); the unit is added below it"`
	Parts []techPart `json:"parts" jsonschema:"parts (mm)"`
	Dims  []techDim  `json:"dims,omitempty" jsonschema:"dimensions"`
	Notes []techNote `json:"notes,omitempty" jsonschema:"notes on the drawing (at a place in mm)"`
	Scale *float64   `json:"scale,omitempty" jsonschema:"pixels per mm (left out, picked so that the drawing fits in ~500 px). Use the same scale for all views of a part"`
	X     *float64   `json:"x,omitempty" jsonschema:"top left corner of the drawing, board pixels (left out: its old place on an update, else right of the existing drawing)"`
	Y     *float64   `json:"y,omitempty"`
}

var niceScales = []float64{0.1, 0.2, 0.25, 0.5, 1, 1.5, 2, 2.5, 3, 4, 5, 6, 8, 10, 12, 15, 20, 25, 30, 40, 50}

const dimGapPx = 30.0 // default distance of a dimension line from the object
const dimStepPx = 26.0

func buildTechnical(in technicalIn, existing []Element) ([]Op, []string, string, error) {
	gid := in.ID
	if gid == "" {
		gid = "drawing"
	}
	if len(in.Parts) == 0 {
		return nil, nil, "", fmt.Errorf("at least one part is required")
	}
	if len(in.Parts)+len(in.Dims)+len(in.Notes) > 400 {
		return nil, nil, "", fmt.Errorf("too many elements; split the drawing into views")
	}
	// limits in mm (parts only)
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	grow := func(x, y float64) {
		x0, y0, x1, y1 = min(x0, x), min(y0, y), max(x1, x), max(y1, y)
	}
	for i, p := range in.Parts {
		where := p.ID
		if where == "" {
			where = fmt.Sprintf("part %d", i+1)
		}
		switch p.Shape {
		case "rect":
			if p.X == nil || p.Y == nil || p.W == nil || p.H == nil || *p.W <= 0 || *p.H <= 0 {
				return nil, nil, "", fmt.Errorf("%s: a rect needs x, y, w > 0, h > 0", where)
			}
			grow(*p.X, *p.Y)
			grow(*p.X+*p.W, *p.Y+*p.H)
		case "circle":
			if p.CX == nil || p.CY == nil || p.D == nil || *p.D <= 0 {
				return nil, nil, "", fmt.Errorf("%s: a circle needs cx, cy, d > 0", where)
			}
			grow(*p.CX-*p.D/2, *p.CY-*p.D/2)
			grow(*p.CX+*p.D/2, *p.CY+*p.D/2)
		case "polygon", "line":
			need := 2
			if p.Shape == "polygon" {
				need = 3
			}
			if len(p.Points) < need {
				return nil, nil, "", fmt.Errorf("%s: %s needs at least %d points", where, p.Shape, need)
			}
			for _, q := range p.Points {
				if len(q) < 2 {
					return nil, nil, "", fmt.Errorf("%s: a point must be [x, y]", where)
				}
				grow(q[0], q[1])
			}
		default:
			return nil, nil, "", fmt.Errorf("%s: shape must be rect | circle | polygon | line", where)
		}
	}
	for i, d := range in.Dims {
		if len(d.From) < 2 || len(d.To) < 2 {
			return nil, nil, "", fmt.Errorf("dimension %d: from and to must be [x, y]", i+1)
		}
	}
	spanX, spanY := max(x1-x0, 1e-6), max(y1-y0, 1e-6)

	// Scale: the given one, else a "round" value that makes the long side ~500 px.
	s := 0.0
	if in.Scale != nil && *in.Scale > 0 {
		s = *in.Scale
	} else {
		want := 500 / max(spanX, spanY)
		s = niceScales[0]
		for _, v := range niceScales {
			if v <= want {
				s = v
			}
		}
	}

	// Place: the given one, else the old place of the same drawing, else right of the existing drawing.
	byID := map[string]Element{}
	for _, e := range existing {
		byID[str(e, "id")] = e
	}
	ox, oy := 100.0, 160.0
	oldX, oldY, haveOld := math.Inf(1), math.Inf(1), false
	bx1, by0, haveAny := math.Inf(-1), math.Inf(1), false
	for _, e := range existing {
		t := str(e, "type")
		if str(e, "group") == gid {
			if t != "dim" && t != "text" && str(e, "role") != "center-mark" { // top left of the parts = reference of the drawing
				b := elemBounds(e)
				oldX, oldY, haveOld = min(oldX, b[0]), min(oldY, b[1]), true
			}
			continue
		}
		b := elemBounds(e)
		bx1, by0, haveAny = max(bx1, b[2]), min(by0, b[1]), true
	}
	switch {
	case haveOld:
		ox, oy = oldX, oldY
	case haveAny:
		ox, oy = math.Round(bx1+180), math.Round(by0+80)
	}
	if in.X != nil {
		ox = *in.X
	}
	if in.Y != nil {
		oy = *in.Y
	}
	px := func(x, y float64) (float64, float64) { return ox + (x-x0)*s, oy + (y-y0)*s }

	var els []Element
	used := map[string]bool{}
	idFor := func(want, kind string, i int) (string, error) {
		id := want
		if id == "" {
			id = fmt.Sprintf("%s-%s-%d", gid, kind, i+1)
		}
		if used[id] {
			return "", fmt.Errorf("id used twice: %q", id)
		}
		if e, ok := byID[id]; ok && str(e, "group") != gid {
			return "", fmt.Errorf("the id %q is used by another element on the board; give another id", id)
		}
		used[id] = true
		return id, nil
	}
	lineColor := func(name string) string {
		if name == "" || name == "dark" {
			return "#1e1e1e"
		}
		if c, ok := palette[name]; ok {
			return c[0]
		}
		return "#1e1e1e"
	}

	for i, p := range in.Parts {
		id, err := idFor(p.ID, "part", i)
		if err != nil {
			return nil, nil, "", err
		}
		stroke := lineColor(p.Color)
		el := Element{"id": id, "group": gid, "stroke": stroke, "roughness": 0.0, "strokeWidth": 2.0}
		switch p.Style {
		case "hidden":
			el["strokeWidth"], el["strokeStyle"] = 1.5, "dashed"
		case "center":
			el["strokeWidth"], el["strokeStyle"] = 1.0, "dashdot"
		case "section":
			el["fill"], el["fillStyle"], el["hatchGap"] = stroke, "hachure", 8.0
		}
		if p.Fill != "" && p.Style != "section" {
			if c, ok := palette[p.Fill]; ok {
				el["fill"], el["fillStyle"] = c[1], "solid"
			}
		}
		switch p.Shape {
		case "rect":
			x, y := px(*p.X, *p.Y)
			el["type"], el["x"], el["y"], el["w"], el["h"] = "rect", round1(x), round1(y), round1(*p.W*s), round1(*p.H*s)
		case "circle":
			x, y := px(*p.CX-*p.D/2, *p.CY-*p.D/2)
			el["type"], el["x"], el["y"], el["w"], el["h"] = "ellipse", round1(x), round1(y), round1(*p.D*s), round1(*p.D*s)
		default:
			x, y := px(p.Points[0][0], p.Points[0][1])
			pts := make([]any, len(p.Points))
			for k, q := range p.Points {
				qx, qy := px(q[0], q[1])
				pts[k] = []any{round1(qx - x), round1(qy - y)}
			}
			el["type"], el["x"], el["y"], el["points"] = "line", round1(x), round1(y), pts
			if p.Shape == "polygon" {
				el["closed"] = true
			}
		}
		if p.Label != "" && (p.Shape == "rect" || p.Shape == "circle") {
			el["label"], el["fontSize"], el["labelColor"] = p.Label, 16.0, stroke
		}
		els = append(els, el)
		if p.Shape == "circle" && p.CenterMark {
			cx, cy := px(*p.CX, *p.CY)
			r := *p.D * s / 2
			ext := r + max(8, 2*s)
			for k, v := range [][4]float64{{cx - ext, cy, cx + ext, cy}, {cx, cy - ext, cx, cy + ext}} {
				els = append(els, Element{
					"id": fmt.Sprintf("%s-axis-%d", id, k+1), "type": "line", "group": gid, "roughness": 0.0,
					"x": round1(v[0]), "y": round1(v[1]), "points": []any{[]any{0.0, 0.0}, []any{round1(v[2] - v[0]), round1(v[3] - v[1])}},
					"stroke": stroke, "strokeWidth": 1.0, "strokeStyle": "dashdot", "role": "center-mark",
				})
				used[fmt.Sprintf("%s-axis-%d", id, k+1)] = true
			}
		}
	}

	// Dimensions: those on the same side, in the same line and with overlapping ranges are staggered.
	type placed struct {
		axis, side string
		line       float64
		lo, hi     float64
	}
	var lanes []placed
	// short dimensions near the part, long ones outside: staggered from short to long
	order := make([]int, len(in.Dims))
	for i := range order {
		order[i] = i
	}
	span := func(i int) float64 { d := in.Dims[i]; return math.Hypot(d.To[0]-d.From[0], d.To[1]-d.From[1]) }
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(span(a), span(b)) })
	dimEls := make([]Element, len(in.Dims))
	for _, i := range order {
		d := in.Dims[i]
		id, err := idFor(d.ID, "dim", i)
		if err != nil {
			return nil, nil, "", err
		}
		ax, ay := px(d.From[0], d.From[1])
		bx, by := px(d.To[0], d.To[1])
		axis := d.Axis
		if axis == "" {
			switch {
			case math.Abs(ay-by) < 1e-6:
				axis = "x"
			case math.Abs(ax-bx) < 1e-6:
				axis = "y"
			default:
				axis = "aligned"
			}
		}
		side := d.Side
		if side == "" {
			side = map[string]string{"x": "below", "y": "right", "aligned": "above"}[axis]
		}
		dist := dimGapPx
		auto := d.Distance == nil
		if !auto {
			dist = *d.Distance * s
		}
		el := Element{
			"id": id, "type": "dim", "group": gid, "x": round1(ax), "y": round1(ay),
			"points": []any{[]any{0.0, 0.0}, []any{round1(bx - ax), round1(by - ay)}},
			"scale":  s, "stroke": "#495057", "strokeWidth": 1.0, "fontSize": 14.0,
		}
		switch axis {
		case "x", "y":
			el["axis"] = axis
			var line, lo, hi float64
			sign := 1.0
			if axis == "x" {
				if side == "above" {
					sign, line = -1, min(ay, by)-dist
				} else {
					side, line = "below", max(ay, by)+dist
				}
				lo, hi = min(ax, bx), max(ax, bx)
			} else {
				if side == "left" {
					sign, line = -1, min(ax, bx)-dist
				} else {
					side, line = "right", max(ax, bx)+dist
				}
				lo, hi = min(ay, by), max(ay, by)
			}
			if auto {
				for moved := true; moved; {
					moved = false
					for _, l := range lanes {
						if l.axis == axis && l.side == side && math.Abs(l.line-line) < dimStepPx-1 && lo < l.hi-1 && hi > l.lo+1 {
							line += sign * dimStepPx
							moved = true
						}
					}
				}
			}
			lanes = append(lanes, placed{axis, side, line, lo, hi})
			if axis == "x" {
				el["offset"] = round1(line - ay)
			} else {
				el["offset"] = round1(line - ax)
			}
		default:
			l := math.Max(math.Hypot(bx-ax, by-ay), 1e-6)
			nx, ny := -(by-ay)/l, (bx-ax)/l
			dir := map[string][2]float64{"above": {0, -1}, "below": {0, 1}, "left": {-1, 0}, "right": {1, 0}}[side]
			sign := 1.0
			if nx*dir[0]+ny*dir[1] < 0 {
				sign = -1
			}
			el["offset"] = round1(sign * dist)
		}
		if d.Prefix != "" {
			el["prefix"] = d.Prefix
		}
		if d.Suffix != "" {
			el["suffix"] = d.Suffix
		}
		if d.Text != "" {
			el["text"] = d.Text
		}
		dimEls[i] = el
	}
	els = append(els, dimEls...)

	for i, n := range in.Notes {
		id, err := idFor(n.ID, "note", i)
		if err != nil {
			return nil, nil, "", err
		}
		x, y := px(n.X, n.Y)
		size := 16.0
		if n.Size != nil && *n.Size > 0 {
			size = *n.Size
		}
		els = append(els, Element{"id": id, "type": "text", "group": gid, "x": round1(x), "y": round1(y),
			"text": n.Text, "fontSize": size, "stroke": "#495057"})
	}

	// Title: above the drawing (dimensions included).
	top, left := math.Inf(1), math.Inf(1)
	for _, e := range els {
		b := elemBounds(e)
		top, left = min(top, b[1]), min(left, b[0])
	}
	title := in.Title
	if title == "" {
		title = gid
	}
	titleID := gid + "-title"
	if !used[titleID] {
		used[titleID] = true
		els = append(els, Element{"id": titleID, "type": "text", "group": gid, "x": round1(left), "y": round1(top - 52),
			"text": title + tr("\ndimensions in mm"), "fontSize": 18.0, "stroke": "#1e1e1e"})
	}

	// Ops: delete what is left of the old group, write the rest (the seed is kept for the hand-drawn wobble).
	var puts []Op
	var touched []string
	for _, el := range els {
		id := str(el, "id")
		if old, ok := byID[id]; ok {
			if sd, ok := old["seed"]; ok {
				el["seed"] = sd
			}
		}
		touched = append(touched, id)
		puts = append(puts, Op{"op": "put", "element": el})
	}
	var gone []any
	var goneS []string
	for _, e := range existing {
		if id := str(e, "id"); str(e, "group") == gid && !used[id] {
			gone = append(gone, id)
			goneS = append(goneS, id)
		}
	}
	ops := puts
	if len(gone) > 0 {
		ops = append([]Op{{"op": "remove", "ids": gone}}, puts...)
	}
	info := fmt.Sprintf("technical drawing %q: %d parts, %d dimensions · scale 1 mm = %s px · parts (%.0f, %.0f) → (%.0f, %.0f) px\n"+
		"conversion (for more elements with apply_ops): px_x = %s + mm_x × %s, px_y = %s + mm_y × %s",
		gid, len(in.Parts), len(in.Dims), trimNum(s), ox, oy, ox+spanX*s, oy+spanY*s,
		trimNum(round1(ox-x0*s)), trimNum(s), trimNum(round1(oy-y0*s)), trimNum(s))
	if len(goneS) > 0 {
		slices.Sort(goneS)
		info += "\nsilinen: " + strings.Join(goneS, ", ")
	}
	return ops, touched, info, nil
}

func trimNum(v float64) string {
	return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.2f", v), "0"), ".")
}
