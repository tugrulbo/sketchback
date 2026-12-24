package main

// Geometry: estimates text sizes without asking the window, draws tied arrows again to the edges of shapes and
// gives feedback on Claude's drawing (label that does not fit, overlapping elements). The same arrow routing is
// in the window too (native/): the window routes what the user drags, the server what Claude does.

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// Character widths of Segoe UI at 100 px (measured 2026-12-22). For Turkish text their sum is
// within 0.1 % of the measured line; pairs drawn closer such as "AV", "To" come out 3-5 % too wide (the text always fits). For characters
// not in the table defaultCharWidth (kept wide: symbols, emoji).
var charWidths = map[rune]float64{
	' ': 27.4, '!': 28.4, '"': 39.2, '#': 59.1, '$': 53.9, '%': 81.8, '&': 80, '\'': 23, '(': 30.2, ')': 30.2,
	'*': 41.7, '+': 68.4, ',': 21.7, '-': 40, '.': 21.7, '/': 39, '0': 53.9, '1': 53.9, '2': 53.9, '3': 53.9, '4': 53.9,
	'5': 53.9, '6': 53.9, '7': 53.9, '8': 53.9, '9': 53.9, ':': 21.7, ';': 21.7, '<': 68.4, '=': 68.4, '>': 68.4,
	'?': 44.8, '@': 95.5, 'A': 64.5, 'B': 57.3, 'C': 61.9, 'D': 70.1, 'E': 50.6, 'F': 48.8, 'G': 68.6, 'H': 71,
	'I': 26.6, 'J': 35.7, 'K': 58, 'L': 47.1, 'M': 89.8, 'N': 74.8, 'O': 75.4, 'P': 56, 'Q': 75.4, 'R': 59.8, 'S': 53.1,
	'T': 52.4, 'U': 68.7, 'V': 62.1, 'W': 93.4, 'X': 59, 'Y': 55.3, 'Z': 57, '[': 30.2, '\\': 37.9, ']': 30.2,
	'^': 68.4, '_': 41.5, '`': 26.8, 'a': 50.9, 'b': 58.8, 'c': 46.2, 'd': 58.9, 'e': 52.3, 'f': 31.3, 'g': 58.9,
	'h': 56.6, 'i': 24.2, 'j': 24.2, 'k': 49.7, 'l': 24.2, 'm': 86.1, 'n': 56.6, 'o': 58.6, 'p': 58.8, 'q': 58.9,
	'r': 34.8, 's': 42.4, 't': 33.9, 'u': 56.6, 'v': 47.9, 'w': 72.3, 'x': 45.9, 'y': 48.4, 'z': 45.2, '{': 30.2,
	'|': 23.9, '}': 30.2, '~': 68.4, '§': 44.8, '©': 89, '°': 37.7, '±': 68.4, '²': 36.6, '³': 36.6, '·': 21.7,
	'½': 93.1, 'Ç': 61.9, 'Ö': 75.4, '×': 68.4, 'Ü': 68.7, 'â': 50.9, 'ç': 46.2, 'î': 24.2, 'ö': 58.6, '÷': 68.4,
	'û': 56.6, 'ü': 56.6, 'Ğ': 68.6, 'ğ': 58.9, 'İ': 26.6, 'ı': 24.2, 'Ş': 53.1, 'ş': 42.4, '–': 50, '—': 100,
	'‘': 22.9, '’': 22.9, '“': 37.7, '”': 37.7, '•': 40.6, '…': 73.3, '€': 53.9, '₺': 53.9, '™': 77.3, '←': 86.3,
	'↑': 47.2, '→': 86.3, '↓': 47.2, '↔': 86.2, '⇥': 86.2, '≈': 68.5, '≤': 68.5, '≥': 68.5, '⏱': 90.4, '■': 86.1,
	'□': 60.4, '▶': 86.1, '▸': 83.5, '▾': 83.5, '◆': 83.5, '✎': 100, '✓': 74.9, '✗': 81.7,
}

const (
	defaultCharWidth = 80
	lineHeight       = 1.35 // same as in native/shapes.go
	commentPad       = 10   // same as in native/shapes.go
	commentHead      = 18   // same as in native/shapes.go
	arrowGap         = 6    // gap between the end of a tied arrow and the edge of the shape
)

// textSize is the server's counterpart of the measurement in the window.
func textSize(text string, fontSize float64) (w, h float64) {
	lines := strings.Split(text, "\n")
	for _, l := range lines {
		lw := 0.0
		for _, r := range l {
			cw, ok := charWidths[r]
			if !ok {
				cw = defaultCharWidth
			}
			lw += cw
		}
		w = max(w, lw*fontSize/100)
	}
	return math.Ceil(w), math.Ceil(float64(len(lines)) * fontSize * lineHeight)
}

func num(e Element, k string, def float64) float64 {
	if v, ok := e[k].(float64); ok {
		return v
	}
	return def
}

func str(e Element, k string) string {
	s, _ := e[k].(string)
	return s
}

// shape is the area of an element; kind is for the edge calculation: rect | ellipse | diamond.
type shape struct {
	x, y, w, h float64
	kind       string
}

func (s shape) cx() float64 { return s.x + s.w/2 }
func (s shape) cy() float64 { return s.y + s.h/2 }

// shapeOf gives the area of boxes, texts and notes (estimated for a text without w/h). ok=false for lines.
func shapeOf(e Element) (shape, bool) {
	x, y := num(e, "x", 0), num(e, "y", 0)
	switch t := str(e, "type"); t {
	case "rect", "ellipse", "diamond":
		w, h := num(e, "w", 0), num(e, "h", 0)
		if w < 0 {
			x, w = x+w, -w
		}
		if h < 0 {
			y, h = y+h, -h
		}
		switch str(e, "shape") {
		case "data", "document": // the edge is not a plain rectangle (edgePoint)
			t = str(e, "shape")
		}
		return shape{x, y, w, h, t}, true
	case "text":
		// Stored w/h may be out of date after the text changed; the table of widths agrees with the real size within 0.1 %.
		w, h := textSize(str(e, "text"), num(e, "fontSize", 24))
		return shape{x, y, w, h, "rect"}, true
	case "comment":
		tw, th := textSize(str(e, "text"), num(e, "fontSize", 16))
		return shape{x, y, max(tw, 80) + 2*commentPad, th + commentHead + 2*commentPad, "rect"}, true
	}
	return shape{}, false
}

// edgePoint is where the ray from the centre of the shape towards (tx,ty) crosses the edge, gap further out.
func edgePoint(s shape, tx, ty, gap float64) (float64, float64) {
	cx, cy := s.cx(), s.cy()
	dx, dy := tx-cx, ty-cy
	if dx == 0 && dy == 0 {
		return cx, cy
	}
	hw, hh := max(s.w/2, 0.5), max(s.h/2, 0.5)
	var t float64
	switch s.kind {
	case "ellipse":
		t = 1 / math.Hypot(dx/hw, dy/hh)
	case "diamond":
		t = 1 / (math.Abs(dx)/hw + math.Abs(dy)/hh)
	default:
		t = math.Inf(1)
		ex := dx
		if s.kind == "data" { // parallelogram: undo the slant, compute as a rectangle
			k := dataSkew(s.w, s.h) / 2
			ex, hw = dx+dy/hh*k, hw-k
		} else if s.kind == "document" && dy > 0 { // the bottom edge is a wave: let the arrow touch the middle of the wave
			hh -= curveDepth(s.h)
		}
		if ex != 0 {
			t = hw / math.Abs(ex)
		}
		if dy != 0 {
			t = min(t, hh/math.Abs(dy))
		}
	}
	l := math.Hypot(dx, dy)
	t += gap / l
	return cx + dx*t, cy + dy*t
}

// absPoints turns the points of a line into world coordinates.
func absPoints(e Element) [][2]float64 {
	x, y := num(e, "x", 0), num(e, "y", 0)
	raw, _ := e["points"].([]any)
	out := make([][2]float64, 0, max(len(raw), 2))
	for _, p := range raw {
		a, ok := p.([]any)
		if !ok || len(a) < 2 {
			continue
		}
		px, _ := a[0].(float64)
		py, _ := a[1].(float64)
		out = append(out, [2]float64{x + px, y + py})
	}
	for len(out) < 2 {
		out = append(out, [2]float64{x, y})
	}
	return out
}

// routeArrows moves the ends of arrows and lines tied to shapes with from/to to the edges of the shapes.
// Returns the indexes of the changed elements (els is updated in place; elements are replaced by changed copies).
func routeArrows(els []Element) []int {
	byID := make(map[string]shape, len(els))
	elem := make(map[string]Element, len(els))
	for _, e := range els {
		if s, ok := shapeOf(e); ok {
			byID[str(e, "id")], elem[str(e, "id")] = s, e
		}
	}
	var changed []int
	for i, e := range els {
		if t := str(e, "type"); t != "arrow" && t != "line" {
			continue
		}
		from, hasFrom := byID[str(e, "from")]
		to, hasTo := byID[str(e, "to")]
		ea, eb := elem[str(e, "from")], elem[str(e, "to")]
		lifeA, lifeB := isLifeline(ea), isLifeline(eb)
		elbow := isElbow(e) || lifeA || lifeB
		if !elbow && ((!hasFrom && !hasTo) || (hasFrom && hasTo && str(e, "from") == str(e, "to"))) {
			continue
		}
		pts := absPoints(e)
		n := len(pts)
		if elbow {
			if !hasFrom {
				from = shape{x: pts[0][0], y: pts[0][1]}
			}
			if !hasTo {
				to = shape{x: pts[n-1][0], y: pts[n-1][1]}
			}
			if lifeA { // message: both ends at the same height; a message to itself comes back 30 px lower
				from = lifePoint(ea, from, pts[0][1])
			}
			if lifeB {
				y := pts[n-1][1]
				if lifeA {
					y = from.y
					if str(e, "from") == str(e, "to") {
						y += loopOut
					}
				}
				to = lifePoint(eb, to, y)
			}
			pts = elbowPoints(e, ea, eb, from, to)
			n, hasFrom, hasTo = len(pts), false, false
		}
		if hasFrom {
			rx, ry := pts[1][0], pts[1][1]
			if n == 2 {
				if hasTo {
					rx, ry = to.cx(), to.cy()
				} else {
					rx, ry = pts[n-1][0], pts[n-1][1]
				}
			}
			pts[0][0], pts[0][1] = edgePoint(from, rx, ry, headGap(str(e, "tail")))
		}
		if hasTo {
			rx, ry := pts[n-2][0], pts[n-2][1]
			if n == 2 && hasFrom {
				rx, ry = from.cx(), from.cy()
			}
			pts[n-1][0], pts[n-1][1] = edgePoint(to, rx, ry, headGap(str(e, "head")))
		}
		ox, oy := round1(pts[0][0]), round1(pts[0][1])
		np := make([]any, n)
		for k, p := range pts {
			np[k] = []any{round1(p[0] - ox), round1(p[1] - oy)}
		}
		if ox == num(e, "x", math.NaN()) && oy == num(e, "y", math.NaN()) && samePoints(e["points"], np) {
			continue
		}
		c := cloneMap(e)
		c["x"], c["y"], c["points"] = ox, oy, np
		els[i] = c
		changed = append(changed, i)
	}
	return changed
}

func samePoints(a any, b []any) bool {
	arr, ok := a.([]any)
	if !ok || len(arr) != len(b) {
		return false
	}
	for i := range arr {
		p, ok1 := arr[i].([]any)
		q := b[i].([]any)
		if !ok1 || len(p) < 2 || p[0] != q[0] || p[1] != q[1] {
			return false
		}
	}
	return true
}

// ---------- feedback ----------

// labelRoom is the inner area a box has for its label (roughly).
func labelRoom(s shape) (w, h float64) {
	switch s.kind {
	case "ellipse":
		return s.w * 0.72, s.h * 0.72
	case "diamond":
		return s.w * 0.5, s.h * 0.5
	}
	return s.w - 16, s.h - 8
}

// shapeRoom is the label area by the shape of the rect.
func shapeRoom(e Element, s shape) (w, h float64) {
	w, h = labelRoom(s)
	switch str(e, "shape") {
	case "pill":
		w -= min(s.w, s.h) * 0.4
	case "data", "hexagon":
		w -= 2*dataSkew(s.w, s.h) - 8
	case "cylinder":
		h -= 2 * curveDepth(s.h)
	case "subroutine":
		w -= 20
	case "cloud":
		w, h = s.w*0.7, s.h*0.55
	case "lifeline":
		h = lifeHead(e)
	case "dropdown":
		w -= 20
	}
	return w, h
}

// review writes the sizes and possible problems of the elements Claude touched, so that it notices mistakes like
// "the label does not fit" or "these overlap" without looking at the window.
func review(els []Element, touched []string) string {
	if len(touched) == 0 {
		return ""
	}
	tset := make(map[string]bool, len(touched))
	for _, id := range touched {
		tset[id] = true
	}
	type item struct {
		id    string
		s     shape
		kind  string
		group string
	}
	var all []item
	ids := map[string]bool{}
	for _, e := range els {
		id := str(e, "id")
		ids[id] = true
		if s, ok := shapeOf(e); ok {
			if isLifeline(e) { // a note or a box may be put over its line
				s.h = lifeHead(e)
			}
			all = append(all, item{id, s, str(e, "type"), str(e, "group")})
		}
		if str(e, "type") == "dim" { // the value of a dimension takes room too
			g := dimGeometry(e)
			all = append(all, item{id, shape{g.box[0], g.box[1], g.box[2] - g.box[0], g.box[3] - g.box[1], "rect"}, "dim", str(e, "group")})
		}
	}
	var sizes, warns []string
	for _, e := range els {
		id := str(e, "id")
		if !tset[id] {
			continue
		}
		s, _ := shapeOf(e)
		switch t := str(e, "type"); t {
		case "text":
			sizes = append(sizes, fmt.Sprintf("%s %.0f×%.0f", id, s.w, s.h))
		case "rect", "ellipse", "diamond":
			if isFrame(e) || isPicture(e) {
				continue // its name is above the frame, below the picture
			}
			if isChart(e) {
				for _, n := range chartNotes(e) {
					warns = append(warns, id+": "+n)
				}
			} else if isTable(e) { // its size comes from its contents
				sizes = append(sizes, fmt.Sprintf("%s %.0f×%.0f", id, s.w, s.h))
			} else if label := str(e, "label"); label != "" {
				lw, lh := textSize(label, num(e, "fontSize", 20))
				rw, rh := shapeRoom(e, s)
				if lw > rw+1 || lh > rh+1 {
					needW, needH := s.w*lw/max(rw, 1), s.h*lh/max(rh, 1)
					warns = append(warns, fmt.Sprintf("%s: the label does not fit (label %.0f×%.0f, inside of the %s %.0f×%.0f) → make w ≥ %.0f, h ≥ %.0f or shorten it",
						id, lw, lh, t, rw, rh, math.Ceil(max(s.w, needW)), math.Ceil(max(s.h, needH))))
				}
			}
		case "arrow", "line":
			for _, k := range []string{"from", "to"} {
				v := str(e, k)
				if v != "" && !ids[v] {
					warns = append(warns, fmt.Sprintf("%s: there is no element for %s=%q", id, k, v))
				} else if row := str(e, k+"Row"); row != "" {
					if j := indexOf(els, v); j < 0 {
						warns = append(warns, fmt.Sprintf("%s: %s must be a table for %sRow", id, k, k))
					} else if _, ok := rowY(els[j], row); !ok {
						warns = append(warns, fmt.Sprintf("%s: the table %s has no column %q (%sRow)", id, v, row, k))
					}
				}
			}
		}
	}
	// Overlap: a touched element crosses another one but neither contains the other completely.
	seen := map[string]bool{}
	for _, a := range all {
		if !tset[a.id] {
			continue
		}
		for _, b := range all {
			if a.id == b.id || seen[b.id+"|"+a.id] {
				continue
			}
			// parts of the same technical drawing / diagram may be nested on purpose
			if a.group != "" && a.group == b.group && a.kind != "dim" && b.kind != "dim" {
				continue
			}
			// dimension text and part: the check "falls on the part" below looks at it
			if (a.kind == "dim") != (b.kind == "dim") && !isNote(a.kind) && !isNote(b.kind) {
				continue
			}
			ix := min(a.s.x+a.s.w, b.s.x+b.s.w) - max(a.s.x, b.s.x)
			iy := min(a.s.y+a.s.h, b.s.y+b.s.h) - max(a.s.y, b.s.y)
			if ix <= 3 || iy <= 3 || encloses(a.s, b.s) || encloses(b.s, a.s) {
				continue
			}
			seen[a.id+"|"+b.id] = true
			warns = append(warns, fmt.Sprintf("%s and %s overlap (by %.0f×%.0f)", a.id, b.id, ix, iy))
		}
	}
	// The text of a dimension should not fall on a part (box, circle, closed polygon).
	for _, e := range els {
		id := str(e, "id")
		if !tset[id] || str(e, "type") != "dim" {
			continue
		}
		b := dimGeometry(e).box
		probes := [][2]float64{{(b[0] + b[2]) / 2, (b[1] + b[3]) / 2}, {b[0] + 2, b[1] + 2}, {b[2] - 2, b[1] + 2}, {b[0] + 2, b[3] - 2}, {b[2] - 2, b[3] - 2}}
		for _, p := range els {
			if pid := str(p, "id"); pid != id && overPart(p, probes) {
				warns = append(warns, fmt.Sprintf("%s: the dimension text falls on %s → move it out with side or distance", id, pid))
				break
			}
		}
	}
	var sb strings.Builder
	if len(sizes) > 0 {
		sort.Strings(sizes)
		if len(sizes) > 20 {
			sizes = append(sizes[:20], fmt.Sprintf("+%d", len(sizes)-20))
		}
		sb.WriteString("\ntext sizes (w×h): " + strings.Join(sizes, ", "))
	}
	if len(warns) == 0 {
		sb.WriteString("\nno warnings")
	} else {
		more := ""
		if len(warns) > 12 {
			more = fmt.Sprintf("\n- … and %d more warnings", len(warns)-12)
			warns = warns[:12]
		}
		sb.WriteString(warningMark + "\n- " + strings.Join(warns, "\n- ") + more)
	}
	return sb.String()
}

func encloses(o, i shape) bool {
	return i.x >= o.x-1 && i.y >= o.y-1 && i.x+i.w <= o.x+o.w+1 && i.y+i.h <= o.y+o.h+1
}

// elemBounds is [x0, y0, x1, y1] for every type of element.
func elemBounds(e Element) [4]float64 {
	if s, ok := shapeOf(e); ok {
		return [4]float64{s.x, s.y, s.x + s.w, s.y + s.h}
	}
	if str(e, "type") == "dim" {
		g := dimGeometry(e)
		b := g.box
		for _, p := range [][2]float64{g.a, g.b, g.p1, g.p2} {
			b[0], b[1], b[2], b[3] = min(b[0], p[0]), min(b[1], p[1]), max(b[2], p[0]), max(b[3], p[1])
		}
		return b
	}
	pts := absPoints(e)
	b := [4]float64{pts[0][0], pts[0][1], pts[0][0], pts[0][1]}
	for _, p := range pts {
		b[0], b[1], b[2], b[3] = min(b[0], p[0]), min(b[1], p[1]), max(b[2], p[0]), max(b[3], p[1])
	}
	return b
}

func intersects(b [4]float64, r []float64) bool {
	return b[0] <= r[2] && b[2] >= r[0] && b[1] <= r[3] && b[3] >= r[1]
}

// ---------- dimension line ----------

type dimGeom struct {
	a, b, p1, p2 [2]float64 // world coordinates: the measured points and the ends of the dimension line
	length       float64    // px
	label        string
	box          [4]float64 // box of the value text
}

// dimValue turns the length in px into the unit, with the decimal mark of the language (precision 0.1).
func dimValue(px, scale float64) string {
	v := math.Round(px/scale*10) / 10
	return decimal(v)
}

// dimGeometry is the same calculation as in the window (native/) (text width approximate: plain font).
func dimGeometry(e Element) dimGeom {
	pts := absPoints(e)
	a, b := pts[0], pts[len(pts)-1]
	off := num(e, "offset", 30)
	var g dimGeom
	g.a, g.b = a, b
	angle := 0.0
	switch str(e, "axis") {
	case "x":
		g.p1, g.p2, g.length = [2]float64{a[0], a[1] + off}, [2]float64{b[0], a[1] + off}, math.Abs(b[0]-a[0])
	case "y":
		g.p1, g.p2, g.length = [2]float64{a[0] + off, a[1]}, [2]float64{a[0] + off, b[1]}, math.Abs(b[1]-a[1])
		angle = -math.Pi / 2
	default:
		dx, dy := b[0]-a[0], b[1]-a[1]
		g.length = math.Hypot(dx, dy)
		ux, uy := 1.0, 0.0
		if g.length > 0 {
			ux, uy = dx/g.length, dy/g.length
		}
		g.p1, g.p2 = [2]float64{a[0] - uy*off, a[1] + ux*off}, [2]float64{b[0] - uy*off, b[1] + ux*off}
		angle = math.Atan2(uy, ux)
		if angle > math.Pi/2+1e-6 {
			angle -= math.Pi
		} else if angle <= -math.Pi/2-1e-6 {
			angle += math.Pi
		}
	}
	scale := num(e, "scale", 1)
	if scale <= 0 {
		scale = 1
	}
	if t := str(e, "text"); t != "" {
		g.label = t
	} else {
		g.label = str(e, "prefix") + dimValue(g.length, scale) + str(e, "suffix")
	}
	fs := num(e, "fontSize", 14)
	tw, th := float64(len([]rune(g.label)))*fs*0.56, math.Ceil(fs*1.2)
	var tx, ty float64
	arrowLen := 9 + num(e, "strokeWidth", 1)*2
	if d := math.Hypot(g.p2[0]-g.p1[0], g.p2[1]-g.p1[1]); d < 2*arrowLen+6 { // narrow dimension: the text goes beyond the arrow
		ux, uy := 1.0, 0.0
		if d > 0 {
			ux, uy = (g.p2[0]-g.p1[0])/d, (g.p2[1]-g.p1[1])/d
		}
		k := arrowLen + 12 + tw/2
		tx, ty = g.p2[0]+ux*k, g.p2[1]+uy*k
	} else {
		mx, my := (g.p1[0]+g.p2[0])/2, (g.p1[1]+g.p2[1])/2
		lift := th/2 + 2
		tx, ty = mx+math.Sin(angle)*lift, my-math.Cos(angle)*lift
	}
	cw := math.Abs(math.Cos(angle))*tw + math.Abs(math.Sin(angle))*th
	ch := math.Abs(math.Sin(angle))*tw + math.Abs(math.Cos(angle))*th
	g.box = [4]float64{tx - cw/2, ty - ch/2, tx + cw/2, ty + ch/2}
	return g
}

func isNote(kind string) bool { return kind == "text" || kind == "comment" }

// overPart: is one of the points inside a filled part (box, ellipse, diamond: bounding box; closed line: polygon).
func overPart(e Element, pts [][2]float64) bool {
	switch str(e, "type") {
	case "rect", "ellipse", "diamond":
		s, _ := shapeOf(e)
		for _, p := range pts {
			if p[0] > s.x+1 && p[0] < s.x+s.w-1 && p[1] > s.y+1 && p[1] < s.y+s.h-1 {
				return true
			}
		}
	case "line":
		if c, _ := e["closed"].(bool); !c {
			return false
		}
		poly := absPoints(e)
		for _, p := range pts {
			in := false
			for i, j := 0, len(poly)-1; i < len(poly); j, i = i, i+1 {
				a, b := poly[i], poly[j]
				if (a[1] > p[1]) != (b[1] > p[1]) && p[0] < (b[0]-a[0])*(p[1]-a[1])/(b[1]-a[1])+a[0] {
					in = !in
				}
			}
			if in {
				return true
			}
		}
	}
	return false
}
