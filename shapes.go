package main

// Shapes like those of draw.io: the shape field of a rect (table, database, start/end …), cornered arrows and relation ends.
// The contents of a table are its label: the first line is the name, the next ones "column type PK|FK|UK". The calculations of size and arrow path
// are in the window too (native/: tableFit, elbowPoints): if one changes the other has to change too.

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
)

const (
	tableFont = 16.0
	tableRow  = 1.6 // row height = text size × this
	loopOut   = 30  // how far the arrow swings out when it returns to itself or the shapes stand side by side
)

var (
	rectShapes = []string{"table", "pill", "data", "cylinder", "document", "subroutine", "hexagon", "cloud", "lifeline"}
	// allShapes: rectShapes can be nodes of a diagram; the others are wireframe (wireframe.go) and chart (chart.go)
	allShapes  = slices.Concat(rectShapes, []string{"phone", "browser", "frame", "image", "model", "dropdown"}, chartKinds)
	arrowHeads = []string{"none", "arrow", "one", "zero-one", "many", "zero-many", "triangle", "diamond"}
	keyRe      = regexp.MustCompile(`(?i)^(pk|fk|uk),?$`)
)

type tableLine struct{ name, kind, keys string }

// tableLines splits the label into lines; the first line is the name of the table.
func tableLines(label string) []tableLine {
	lines := strings.Split(label, "\n")
	out := make([]tableLine, len(lines))
	out[0].name = strings.TrimSpace(lines[0])
	for i, l := range lines[1:] {
		var rest, keys []string
		for _, f := range strings.Fields(l) {
			if keyRe.MatchString(f) {
				keys = append(keys, strings.ToUpper(strings.TrimSuffix(f, ",")))
			} else {
				rest = append(rest, f)
			}
		}
		r := tableLine{keys: strings.Join(keys, " ")}
		if len(rest) > 0 {
			r.name, r.kind = rest[0], strings.Join(rest[1:], " ")
		}
		out[i+1] = r
	}
	return out
}

func isTable(e Element) bool { return str(e, "type") == "rect" && str(e, "shape") == "table" }

// The participant of a sequence diagram: name box on top, lifeline below it (bars: the [y0, y1] ranges in which it is active).
// A message arrow (above:true) ties to the line at its own height.
func isLifeline(e Element) bool { return str(e, "type") == "rect" && str(e, "shape") == "lifeline" }

func lifeHead(e Element) float64 {
	_, h := textSize(str(e, "label"), num(e, "fontSize", 20))
	return h + 20
}

// lifePoint is the point of the line at height y.
func lifePoint(e Element, s shape, y float64) shape {
	return shape{x: s.cx(), y: min(max(y, s.y+lifeHead(e)+10), s.y+s.h), kind: "lifeline"}
}

// tableSize is the smallest width and the (fixed) height of a table.
func tableSize(label string, fs float64) (w, h float64) {
	rows := tableLines(label)
	width := func(s string, size float64) float64 { tw, _ := textSize(s, size); return tw }
	keyW := 0.0
	for _, r := range rows {
		if r.keys != "" {
			keyW = max(keyW, width(r.keys, fs*0.7)+fs*0.5)
		}
	}
	for i, r := range rows {
		rw := width(r.name, fs)
		if i > 0 {
			rw += keyW
		}
		if r.kind != "" {
			rw += fs + width(r.kind, fs)
		}
		w = max(w, rw+fs)
	}
	return math.Ceil(w), round1(float64(len(rows)) * fs * tableRow)
}

// fixTable sizes a table by its contents. It may differ by a few pixels from the window's size and leaves that alone.
func fixTable(e Element) {
	if !isTable(e) {
		return
	}
	fs := num(e, "fontSize", tableFont)
	e["fontSize"] = fs
	w, h := tableSize(str(e, "label"), fs)
	if num(e, "w", 0) < w-2 {
		e["w"] = w + 2
	}
	if math.Abs(num(e, "h", 0)-h) > 0.5 {
		e["h"] = h
	}
}

// rowY is the vertical middle of a column in the table; ok=false without the table or the column.
func rowY(e Element, name string) (float64, bool) {
	if name == "" || !isTable(e) {
		return 0, false
	}
	for i, r := range tableLines(str(e, "label")) {
		if i > 0 && r.name == name {
			return num(e, "y", 0) + (float64(i)+0.5)*num(e, "fontSize", tableFont)*tableRow, true
		}
	}
	return 0, false
}

func dataSkew(w, h float64) float64 { return min(w*0.2, h/2, 24) } // slant of the parallelogram
func curveDepth(h float64) float64  { return min(h*0.16, 14) }     // lid of the cylinder, wave of the document
func isCrow(head string) bool {
	return strings.Contains(head, "one") && head != "none" || strings.Contains(head, "many")
}
func textIn(s string, l []string) bool { return s == "" || slices.Contains(l, s) }

// headGap is the gap between the arrow head and the shape: a crow's foot must touch the shape.
func headGap(head string) float64 {
	if isCrow(head) {
		return 0
	}
	return arrowGap
}

// checkShape tells Claude about a wrong shape / head / tail.
func checkShape(e Element) error {
	if s := str(e, "shape"); str(e, "type") == "rect" && !textIn(s, allShapes) {
		return fmt.Errorf("unknown shape %q (%s)", s, strings.Join(allShapes, ", "))
	}
	for _, k := range []string{"head", "tail"} {
		if s := str(e, k); str(e, "type") == "arrow" && !textIn(s, arrowHeads) {
			return fmt.Errorf("unknown %s %q (%s)", k, s, strings.Join(arrowHeads, ", "))
		}
	}
	return nil
}

func isElbow(e Element) bool {
	s, _ := e["elbow"].(string)
	b, _ := e["elbow"].(bool)
	return s != "" || b
}

// elbowPoints is the path of a cornered arrow. a / b are the shapes at the ends (at a free end kind is empty, w = h = 0).
//
//	elbow: true (the places of the shapes choose the direction) | "x" (from the side) | "y" (from above / below)
//	bend:  place of the turn between the two shapes, 0–1 (0.5)
//	via:   [g1, v, g2] around the boxes in between: turn g1 after leaving, go along the corridor v away from the
//	       middle of a, turn g2 before arriving. Leaving is always forward (right / down), arriving always from behind.
func elbowPoints(e, ea, eb Element, a, b shape) [][2]float64 {
	ra, hasA := rowY(ea, str(e, "fromRow"))
	rb, hasB := rowY(eb, str(e, "toRow"))
	if a.kind == "lifeline" {
		ra, hasA = a.y, true
	}
	if b.kind == "lifeline" {
		rb, hasB = b.y, true
	}
	rows := hasA || hasB
	ga, gb := headGap(str(e, "tail")), headGap(str(e, "head"))
	if a.kind != "" && str(e, "from") == str(e, "to") && !rows {
		x, y := a.x+a.w+loopOut, a.y+a.h+loopOut
		return [][2]float64{{a.x + a.w + ga, a.cy()}, {x, a.cy()}, {x, y}, {a.cx(), y}, {a.cx(), a.y + a.h + gb}}
	}
	gx := max(b.x-a.x-a.w, a.x-b.x-b.w)
	gy := max(b.y-a.y-a.h, a.y-b.y-b.h)
	want, _ := e["elbow"].(string)
	via, _ := e["via"].([]any)
	var v bool
	switch {
	case rows:
	case want == "y" && (gy >= 20 || len(via) == 3):
		v = true
	case want == "x" && (gx >= 20 || len(via) == 3):
	default:
		v = gy > gx
	}
	// main axis (m): y if v, else x
	main := func(s shape, d, gap float64) float64 {
		dx, dy := d*1e6, 0.0
		if v {
			dx, dy = 0, d*1e6
		}
		x, y := s.cx(), s.cy()
		if s.kind != "" {
			x, y = edgePoint(s, x+dx, y+dy, gap)
		}
		if v {
			return y
		}
		return x
	}
	c1, c2, ac, bc := a.cy(), b.cy(), a.cx(), b.cx()
	if v {
		c1, c2, ac, bc = a.cx(), b.cx(), a.cy(), b.cy()
	}
	mid := c1
	if hasA {
		c1 = ra
	}
	if hasB {
		c2 = rb
	}
	var pts [][2]float64
	switch {
	case len(via) == 3:
		g1, _ := via[0].(float64)
		off, _ := via[1].(float64)
		g2, _ := via[2].(float64)
		m1, m2 := main(a, 1, ga), main(b, -1, gb)
		pts = [][2]float64{{m1, c1}, {m1 + g1, c1}, {m1 + g1, mid + off}, {m2 - g2, mid + off}, {m2 - g2, c2}, {m2, c2}}
	case !v && gx < 20: // shapes above each other: the one going round on the right
		m1, m2 := main(a, 1, ga), main(b, 1, gb)
		m := max(m1, m2) + loopOut
		pts = [][2]float64{{m1, c1}, {m, c1}, {m, c2}, {m2, c2}}
	default:
		d := 1.0
		if bc < ac {
			d = -1
		}
		m1, m2 := main(a, d, ga), main(b, -d, gb)
		if math.Abs(c1-c2) < 1 {
			pts = [][2]float64{{m1, c1}, {m2, c2}}
			break
		}
		m := m1 + (m2-m1)*num(e, "bend", 0.5)
		pts = [][2]float64{{m1, c1}, {m, c1}, {m, c2}, {m2, c2}}
	}
	if v {
		for i, p := range pts {
			pts[i] = [2]float64{p[1], p[0]}
		}
	}
	return pts
}
