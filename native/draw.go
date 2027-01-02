package main

// draw.go: what a board element looks like, as a list of filled areas, lines, letters and pictures in the element's own
// coordinates (render.js). raster.go turns the list into pixels. What this window does not draw yet (charts) is a
// crossed box with its name, and is counted in missing.

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"path"
	"strconv"
	"strings"
)

type painter struct {
	text    *typesetter
	clean   bool // project boards: straight lines, plain fills
	images  func(src string) image.Image
	models  func(src string) *mesh
	missing map[string]int
	states  map[string]codeState // of the linked code on the open board
	mute    bool                 // leave the words out: they are being written
}

// decimal writes a number with the mark of the language and at most one digit after it.
func decimal(v float64) string {
	return inMarks(strconv.FormatFloat(jsRound(v*10)/10, 'f', -1, 64))
}

func hex(s string) color.NRGBA {
	s = strings.TrimPrefix(s, "#")
	if len(s) == 3 {
		s = string([]byte{s[0], s[0], s[1], s[1], s[2], s[2]})
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil || len(s) != 6 {
		return color.NRGBA{A: 255, R: 0x1e, G: 0x1e, B: 0x1e}
	}
	return color.NRGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 255}
}

func strokeOps(o *list, ops []rop, width float64, c color.NRGBA) {
	if len(ops) > 0 && width > 0 {
		o.add(prim{kind: 'S', ops: ops, width: width, c: c})
	}
}

func fillOps(o *list, ops []rop, c color.NRGBA) {
	if len(ops) > 0 {
		o.add(prim{kind: 'F', ops: ops, c: c})
	}
}

func fillRect(o *list, x, y, w, h float64, c color.NRGBA) {
	fillOps(o, []rop{move(x, y), line(x+w, y), line(x+w, y+h), line(x, y+h)}, c)
}

// dashed cuts a path into dashes; the pattern starts again on every sub-path, as on a canvas.
func dashed(ops []rop, pattern []float64) []rop {
	var out []rop
	var cur, first pt
	i, left, on := 0, pattern[0], true
	restart := func() { i, left, on = 0, pattern[0], true }
	walk := func(to pt) {
		l := math.Sqrt(dist2(cur, to))
		from := cur
		for done := 0.0; done < l; {
			step := math.Min(left, l-done)
			done += step
			q := lerp(from, to, done/l)
			if on {
				if n := len(out); n == 0 || out[n-1].kind == 'M' && (out[n-1].d[0] != cur[0] || out[n-1].d[1] != cur[1]) || (pt{out[n-1].d[0], out[n-1].d[1]}) != cur {
					out = append(out, move(cur[0], cur[1]))
				}
				out = append(out, line(q[0], q[1]))
			}
			cur = q
			if left -= step; left <= 1e-9 {
				i = (i + 1) % len(pattern)
				left, on = pattern[i], !on
			}
		}
		cur = to
	}
	for _, r := range cubic(ops) {
		switch r.kind {
		case 'M':
			cur = pt{r.d[0], r.d[1]}
			first = cur
			restart()
		case 'L':
			walk(pt{r.d[0], r.d[1]})
		case 'C':
			b := [4]pt{cur, {r.d[0], r.d[1]}, {r.d[2], r.d[3]}, {r.d[4], r.d[5]}}
			for _, q := range splitCubic(b, 0.1, nil)[1:] {
				walk(q)
			}
		case 'Z':
			walk(first)
		}
	}
	return out
}

func dashes(e *element) []float64 {
	w := e.width()
	switch e.StrokeStyle {
	case "dashed":
		return []float64{8 + w*2, 6 + w}
	case "dotted":
		return []float64{1.5, 6 + w}
	case "dashdot":
		return []float64{16 + w*2, 4 + w, 2, 4 + w}
	}
	return nil
}

func (p *painter) rough(e *element) roughOpts {
	o := roughOpts{seed: e.Seed, roughness: val(e.Roughness, 1), hachureAngle: val(e.HatchAngle, -41), hachureGap: or(e.HatchGap, e.width()*4)}
	if p.clean {
		o.roughness = 0
	}
	if e.Fill != "" && e.Fill != "transparent" {
		o.fill, o.fillStyle = true, e.FillStyle
		if p.clean {
			o.fillStyle = "solid"
		}
	}
	o.single = e.StrokeStyle != "solid" || o.roughness == 0
	return o
}

type ink struct {
	stroke, fill string
	width        float64
	dash         []float64
	sketch       float64 // width of the hatching; 0: half the line's
}

func (p *painter) sets(o *list, sets []opset, k ink) {
	for _, s := range sets {
		switch s.kind {
		case setFill:
			fillOps(o, s.ops, hex(k.fill))
		case setSketch:
			strokeOps(o, s.ops, or(k.sketch, k.width/2), hex(k.fill))
		case setPath:
			ops := s.ops
			if k.dash != nil {
				ops = dashed(ops, k.dash)
			}
			strokeOps(o, ops, k.width, hex(k.stroke))
		}
	}
}

// ---------- text ----------

// where the canvas puts the baseline under textBaseline "top", per font size (Segoe UI; measured)
const emAscent = 0.768

// at draws one line with its baseline at y; align: left | center | right.
func (p *painter) at(o *list, s string, x, y, size float64, bold bool, c color.NRGBA, align string) {
	gs, width := p.text.line(s, bold)
	switch align {
	case "center":
		x -= width * size / 2
	case "right":
		x -= width * size
	}
	if len(gs) > 0 {
		o.add(prim{kind: 'T', text: gs, x: x, y: y, size: size, c: c})
	}
}

func (p *painter) lines(o *list, s string, x, y, size float64, c, align string) {
	lh := size * lineHeight
	for i, l := range strings.Split(s, "\n") {
		if l != "" && !p.mute {
			p.at(o, l, x, y+(lh-size)/2+float64(i)*lh+size*emAscent, size, false, hex(c), align)
		}
	}
}

// ---------- elements ----------

// record lists what the element draws.
func (p *painter) record(e *element) []prim {
	o := &list{alpha: math.Max(0, math.Min(1, val(e.Opacity, 1)))}
	p.element(o, e)
	return o.prims
}

func (p *painter) element(o *list, e *element) {
	switch e.Type {
	case "text":
		p.lines(o, e.text(), 0, 0, e.FontSize, e.Stroke, "left")
	case "comment":
		p.comment(o, e)
	case "dim":
		p.dim(o, e)
	case "pen":
		pen := penOutline(e.Points, e.width()*2.5+2)
		if len(pen) == 0 {
			return
		}
		ops := []rop{move(pen[0][0], pen[0][1])}
		for i := 1; i < len(pen); i++ {
			a, b := pen[i], pen[(i+1)%len(pen)]
			ops = append(ops, quad(a[0], a[1], (a[0]+b[0])/2, (a[1]+b[1])/2))
		}
		fillOps(o, ops, hex(e.Stroke))
	case "line", "arrow":
		p.lineOrArrow(o, e)
	case "rect", "ellipse", "diamond":
		p.box(o, e)
	default:
		p.missing[e.Type]++
	}
}

func (p *painter) box(o *list, e *element) {
	opts := p.rough(e)
	k := ink{e.Stroke, e.Fill, e.width(), dashes(e), 0}
	labelled := e.Label != "" && !e.frame()
	switch {
	case e.Type == "ellipse":
		p.sets(o, newRough(opts).ellipse(e.W/2, e.H/2, e.W, e.H), k)
	case e.Type == "diamond":
		p.sets(o, newRough(opts).polygon([]pt{{e.W / 2, 0}, {e.W, e.H / 2}, {e.W / 2, e.H}, {0, e.H / 2}}), k)
	case e.Shape == "table":
		p.table(o, e, opts, k)
		labelled = false
	case e.Shape == "lifeline":
		outer, inner := outline(e.Shape, e.W, e.H, textHeight(e.Label, e.FontSize)+20)
		p.sets(o, newRough(opts).path(outer), k)
		thin := opts
		thin.fill, thin.single = false, true
		p.sets(o, newRough(thin).path(inner), ink{e.Stroke, "", 1, []float64{10, 7}, 0})
		bar := opts
		bar.fill, bar.fillStyle = true, "solid"
		k := k
		if !opts.fill {
			k.fill = "#ffffff"
		}
		for _, b := range e.Bars {
			if len(b) == 2 {
				p.sets(o, newRough(bar).rectangle(e.W/2-6, b[0], 12, b[1]-b[0]), k)
			}
		}
	case e.chart():
		p.chart(o, e)
		labelled = false
	case e.picture():
		if p.filled(o, e) {
			if e.Label != "" {
				p.lines(o, e.Label, e.W/2, e.H+caption, e.FontSize, or(e.LabelColor, e.Stroke), "center")
			}
			labelled = false
			break
		}
		fallthrough
	case e.Shape == "model":
		p.missing[e.Shape]++
		outer, inner := outline("image", e.W, e.H, 0)
		opts.fill, opts.roughness, opts.single = false, 0, true
		gray := ink{"#ced4da", "", 1, nil, 0}
		p.sets(o, newRough(opts).path(outer), gray)
		p.sets(o, newRough(opts).path(inner), gray)
		name := strings.SplitN(e.Label, "\n", 2)[0]
		p.lines(o, strings.TrimSpace(e.Shape+" · "+name), e.W/2, e.H/2-10, 14, "#868e96", "center")
		labelled = false
	case e.Shape != "":
		outer, inner := outline(e.Shape, e.W, e.H, e.H/2.5)
		p.sets(o, newRough(opts).path(outer), k)
		if inner != nil {
			opts.fill = false
			p.sets(o, newRough(opts).path(inner), k)
		}
	case e.Round:
		r := 24.0
		if p.clean {
			r = 8
		}
		p.sets(o, newRough(opts).path(roundRect(e.W, e.H, math.Min(r, math.Min(e.W, e.H)*0.2))), k)
	default:
		p.sets(o, newRough(opts).rectangle(0, 0, e.W, e.H), k)
	}
	color := or(e.LabelColor, e.Stroke)
	if e.frame() {
		title := e.Label
		if e.Shape == "frame" {
			title = map[bool]string{true: "▸ ", false: "▾ "}[e.Folded] + title
		}
		p.lines(o, title, 4, -frameTitle, e.FontSize, color, "left")
		if e.Folded && e.Shape == "frame" {
			p.lines(o, tr("folded · ▸ to open"), e.W/2, e.H/2-10, 16, "#868e96", "center")
		}
	}
	if labelled {
		x, y := e.W/2, (e.H-textHeight(e.Label, e.FontSize))/2
		switch e.Shape {
		case "cylinder":
			y += dip(e.H)
		case "document":
			y -= dip(e.H) / 2
		case "lifeline":
			y = 10
		}
		if e.Align != "" {
			x = 12
		}
		p.lines(o, e.Label, x, y, e.FontSize, color, or(e.Align, "center"))
	}
	p.marks(o, e)
}

// filled draws a photo, an SVG or a 3D model; false while it is not there.
func (p *painter) filled(o *list, e *element) bool {
	e.waits = false
	switch {
	case e.Shape == "model":
		m := p.models(e.Src)
		if m == nil || e.W < 1 || e.H < 1 {
			break
		}
		k := math.Min(2, 1600/math.Max(e.W, e.H)) // sharp up to 200 %
		o.add(prim{kind: 'I', img: m.render(e.View, max(1, int(e.W*k)), max(1, int(e.H*k)), 1, 1), size: 1 / k})
		return true
	case e.SVG != "":
		return p.svg(o, e.SVG, e.W, e.H)
	default:
		if img := p.images(e.Src); img != nil {
			picture(o, img, e.W, e.H)
			return true
		}
	}
	e.waits = true
	return false
}

func picture(o *list, img image.Image, w, h float64) {
	sz := img.Bounds().Size()
	k := math.Min(w/float64(sz.X), h/float64(sz.Y))
	o.add(prim{kind: 'I', img: img, x: (w - float64(sz.X)*k) / 2, y: (h - float64(sz.Y)*k) / 2, size: k})
}

func (p *painter) table(o *list, e *element, opts roughOpts, k ink) {
	rh, fs := e.rowH(), e.FontSize
	body, head := opts, opts
	body.fill, body.fillStyle, head.fillStyle = true, "solid", "solid"
	white := k
	white.fill = "#ffffff"
	p.sets(o, newRough(body).rectangle(0, 0, e.W, e.H), white)
	p.sets(o, newRough(head).rectangle(0, 0, e.W, rh), k)
	rows, keyW, _ := tableFit(e, p.text.measure)
	for i, r := range rows {
		y := float64(i)*rh + (rh-fs*lineHeight)/2
		if i == 0 {
			p.lines(o, r[0], e.W/2, y, fs, or(e.LabelColor, e.Stroke), "center")
			continue
		}
		if i > 1 {
			fillRect(o, 3, float64(i)*rh, e.W-6, 1, hex("#dee2e6"))
		}
		p.lines(o, r[2], fs/2, y+fs*0.2, fs*0.7, e.Stroke, "left")
		p.lines(o, r[0], fs/2+keyW, y, fs, "#343a40", "left")
		p.lines(o, r[1], e.W-fs/2, y, fs, "#868e96", "right")
	}
}

func (p *painter) lineOrArrow(o *list, e *element) {
	ps := e.points()
	opts := p.rough(e)
	k := ink{e.Stroke, e.Fill, e.width(), dashes(e), 0}
	many := len(ps) > 2
	switch {
	case many && e.Closed:
		p.sets(o, newRough(opts).polygon(ps), k)
		return
	case many && e.Curve:
		p.sets(o, newRough(opts).curve(ps), k)
	default:
		p.sets(o, []opset{newRough(opts).polyline(ps, false)}, k)
	}
	if e.Type == "arrow" && len(ps) > 1 {
		p.head(o, e, ps, or(e.Head, "arrow"))
		back := make([]pt, len(ps))
		for i, q := range ps {
			back[len(ps)-1-i] = q
		}
		p.head(o, e, back, or(e.Tail, "none"))
	}
	if e.Label == "" {
		return
	}
	w, h := blockWidth(e.Label, e.FontSize, p.text.measure), textHeight(e.Label, e.FontSize)
	q := midpoint(ps, e.elbow())
	if e.Above && many {
		q[0] += w/2 + 8
	} else if e.Above {
		q[1] -= h/2 + 7
	}
	fillRect(o, q[0]-w/2-5, q[1]-h/2-2, w+10, h+4, color.NRGBA{255, 255, 255, 235})
	p.lines(o, e.Label, q[0], q[1]-h/2, e.FontSize, or(e.LabelColor, e.Stroke), "center")
}

// head draws the arrow's end at the last point; one / many / zero-: database relations.
func (p *painter) head(o *list, e *element, ps []pt, kind string) {
	if kind == "none" {
		return
	}
	tip := ps[len(ps)-1]
	prev := ps[len(ps)-2]
	for i := len(ps) - 2; i >= 0; i-- {
		prev = ps[i]
		if math.Sqrt(dist2(tip, prev)) > 10 {
			break
		}
	}
	a := math.Atan2(tip[1]-prev[1], tip[0]-prev[0])
	l := math.Min(14+e.width()*3, math.Max(math.Sqrt(dist2(tip, prev))*0.6, 6))
	wing := func(s float64) pt { return pt{tip[0] - l*math.Cos(a+s*0.45), tip[1] - l*math.Sin(a+s*0.45)} }
	at := func(d, s float64) pt {
		return pt{tip[0] - d*math.Cos(a) - s*math.Sin(a), tip[1] - d*math.Sin(a) + s*math.Cos(a)}
	}
	opts := p.rough(e)
	opts.fill = false
	filled := opts
	filled.fill, filled.fillStyle = true, "solid"
	k := ink{e.Stroke, "#ffffff", e.width(), nil, 0}
	open := func(ps ...pt) { p.sets(o, []opset{newRough(opts).polyline(ps, false)}, k) }
	switch kind {
	case "arrow":
		open(wing(1), tip, wing(-1))
		return
	case "triangle":
		p.sets(o, newRough(filled).polygon([]pt{tip, wing(1), wing(-1)}), k)
		return
	case "diamond":
		k.fill = e.Stroke
		p.sets(o, newRough(filled).polygon([]pt{tip, at(9, 6), at(18, 0), at(9, -6)}), k)
		return
	}
	bar := func(d float64) { open(at(d, 7), at(d, -7)) }
	first, second, ring := 8.0, 13.0, 17.0
	if strings.HasSuffix(kind, "many") {
		open(at(0, 8), at(13, 0), at(0, -8))
		second, ring = 17, 18
	} else {
		bar(first)
	}
	if strings.HasPrefix(kind, "zero") {
		c := at(ring, 0)
		p.sets(o, newRough(filled).ellipse(c[0], c[1], 10, 10), k)
	} else {
		bar(second)
	}
}

func (p *painter) comment(o *list, e *element) {
	back, edge, who := "#fff9db", "#f08c00", tr("You")
	if e.Author == "claude" {
		back, edge, who = "#f8f0fc", "#9c36b5", "Claude"
	}
	area := roundRect(e.W, e.H, 8)
	fillOps(o, area, hex(back))
	strokeOps(o, area, 1.5, hex(edge))
	p.at(o, who, commentPad, commentPad-2+12*emAscent, 12, true, hex(edge), "left")
	p.lines(o, e.text(), commentPad, commentPad+commentHead, e.FontSize, "#343a40", "left")
}

// marks: a plan box's status in its corner and its place in the code below it.
func (p *painter) marks(o *list, e *element) {
	if m, ok := map[string][2]string{"todo": {"", "#868e96"}, "doing": {"▸", "#1971c2"}, "done": {"✓", "#2f9e44"}, "blocked": {"!", "#e03131"}}[e.Status]; ok {
		const r, k = 10, 10 * 0.5523
		x := e.W
		ring := []rop{move(x+r, 0), bez(x+r, k, x+k, r, x, r), bez(x-k, r, x-r, k, x-r, 0), bez(x-r, -k, x-k, -r, x, -r), bez(x+k, -r, x+r, -k, x+r, 0)}
		back := hex(m[1])
		if m[0] == "" {
			back = hex("#ffffff")
		}
		fillOps(o, ring, back)
		strokeOps(o, ring, 1.5, hex(m[1]))
		p.at(o, m[0], e.W, 4.5, 12, true, hex("#ffffff"), "center")
	}
	t, ink := e.Cite, "#868e96"
	if t == "" {
		t, ink = p.codeMark(e)
	}
	if t != "" {
		p.at(o, t, 0, e.H+15, 12, true, hex(or(e.CiteColor, ink)), "left")
	}
}

// codeMark is what stands below an element that is linked to code: the file and its lines.
func (p *painter) codeMark(e *element) (t, ink string) {
	if e.Cite != "" || e.Code == nil || e.Code.File == "" {
		return
	}
	st, known := p.states[e.ID]
	tail, l := "", e.Code.Lines
	if tail, ink = st.tail(); known && st.Lines[0] > 0 {
		l = st.Lines[:]
	}
	t = "</> " + path.Base(e.Code.File)
	if len(l) > 0 {
		t += fmt.Sprintf(":%d", l[0])
		if len(l) > 1 && l[1] > l[0] {
			t += fmt.Sprintf("-%d", l[1])
		}
	}
	return t + tail, ink
}

// dim: a dimension line with its value (scene.js dimGeometry, render.js drawDim).
func (p *painter) dim(o *list, e *element) {
	g := dimGeometry(e, p.text.measure)
	p1, p2, w, c := g.p1, g.p2, e.width(), hex(e.Stroke)
	var ops []rop
	seg := func(s, t pt) { ops = append(ops, move(s[0], s[1]), line(t[0], t[1])) }
	for _, x := range g.ext {
		seg(x[0], x[1])
	}
	d := math.Sqrt(dist2(p1, p2))
	u := pt{1, 0}
	if d > 0 {
		u = pt{(p2[0] - p1[0]) / d, (p2[1] - p1[1]) / d}
	}
	al, aw := dimArrow(e), 3+w
	seg(p1, p2)
	s := 1.0
	if g.narrow {
		s = -1
		seg(p1, add(p1, u, -al-8))
		seg(p2, add(p2, u, al+8))
	}
	strokeOps(o, ops, w, c)
	tip := func(t, v pt) {
		n := pt{-v[1], v[0]}
		l, r := add(add(t, v, -al), n, aw), add(add(t, v, -al), n, -aw)
		fillOps(o, []rop{move(t[0], t[1]), line(l[0], l[1]), line(r[0], r[1])}, c)
	}
	tip(p1, pt{-u[0] * s, -u[1] * s})
	tip(p2, pt{u[0] * s, u[1] * s})

	tw, th, mid, angle, label := g.tw, g.th, g.mid, g.angle, g.label
	corner := func(x, y float64) pt { return rotate(pt{mid[0] + x, mid[1] + y}, mid, angle) }
	poly := []rop{}
	for i, q := range []pt{corner(-tw/2-2, -th/2), corner(tw/2+2, -th/2), corner(tw/2+2, th/2), corner(-tw/2-2, th/2)} {
		poly = append(poly, line(q[0], q[1]))
		if i == 0 {
			poly[0].kind = 'M'
		}
	}
	fillOps(o, poly, color.NRGBA{255, 255, 255, 217})
	gs, width := p.text.line(label, false)
	start := corner(-width*e.FontSize/2, 1+e.FontSize*(emAscent-0.5))
	o.add(prim{kind: 'T', text: gs, x: start[0], y: start[1], size: e.FontSize, turn: angle, c: hex(or(e.LabelColor, e.Stroke))})
}
