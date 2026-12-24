package main

// chart.go: a chart is a box whose label holds the data; here it becomes lines, shapes and texts, exactly as in
// the old browser UI drew it (recorded_test.go); chartData reads the label like chart.go of the server.

import (
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var chartColors = []string{"#1971c2", "#e8590c", "#0ca678", "#9c36b5", "#f08c00", "#e64980"}

const chartInk, chartSoft = "#343a40", "#868e96"

// chartMark is one shape: path | rectangle | ellipse | polygon.
type chartMark struct {
	kind         string
	pts          []pt // path, polygon; else corner (or centre) and size
	stroke, fill string
	flat         bool    // solid, without the hand-drawn look
	width        float64 // 0: of the element
}

type chartText struct {
	s        string
	x, y     float64
	size     float64
	c, align string
}

type chartLayout struct {
	marks []chartMark
	texts []chartText
}

var (
	chartNumber = regexp.MustCompile(`^[-+]?[\d.,]*\d[\d.,]*$`)
	thousands   = regexp.MustCompile(`^[-+]?[1-9]\d{0,2}([.,]\d{3})+$`)
	lastWord    = regexp.MustCompile(`^(.*\S)\s+(\S+)$`)
)

// chartValue reads a number as people write it: 12.5 and 12,5, 1,250 (or 1.250 in Turkish), 40% and %40.
func chartValue(s string) float64 {
	s = strings.NewReplacer("%", "", " ", "", "\u00a0", "").Replace(s)
	if !chartNumber.MatchString(s) {
		return math.NaN()
	}
	v, err := strconv.ParseFloat(plainNumber(s, inTurkish()), 64)
	if err != nil {
		return math.NaN()
	}
	return v
}

// plainNumber undoes the marks of thousands and decimals (the same as in chart.go of the server). With both marks the last one is
// the decimal; a single mark is one too, unless exactly three digits follow it and it is the mark of thousands in the language.
func plainNumber(s string, turkish bool) string {
	comma, dot := strings.LastIndex(s, ","), strings.LastIndex(s, ".")
	mark, thousand := ".", ","
	if comma > dot {
		mark, thousand = ",", "."
	}
	if comma < 0 || dot < 0 {
		group := ","
		if turkish {
			group = "."
		}
		if strings.Count(s, mark) > 1 || mark == group && thousands.MatchString(s) {
			return strings.ReplaceAll(s, mark, "")
		}
	}
	return strings.Replace(strings.ReplaceAll(s, thousand, ""), mark, ".", 1)
}

type chartRow struct {
	name string
	v    []float64
}

func (r chartRow) at(i int) float64 {
	if i < len(r.v) {
		return r.v[i]
	}
	return math.NaN()
}

func chartData(label string) (title string, series []string, rows []chartRow) {
	lines := strings.Split(label, "\n")
	for _, l := range lines[1:] {
		if strings.TrimSpace(l) == "" {
			continue
		}
		c := strings.Split(l, "|")
		for i := range c {
			c[i] = strings.TrimSpace(c[i])
		}
		if len(c) < 2 {
			if m := lastWord.FindStringSubmatch(c[0]); m != nil && !math.IsNaN(chartValue(m[2])) {
				c = m[1:]
			}
		}
		var v []float64
		words := true
		for _, s := range c[1:] {
			n := chartValue(s)
			v, words = append(v, n), words && math.IsNaN(n)
		}
		if len(v) > 0 && (c[0] == "" || words) && len(rows) == 0 && len(series) == 0 {
			series = c[1:]
		} else {
			rows = append(rows, chartRow{c[0], v})
		}
	}
	return strings.TrimSpace(lines[0]), series, rows
}

// trNumber writes at most two decimals: 1.234,5.
func trNumber(v float64) string {
	s := strconv.FormatFloat(math.Floor(math.Abs(v)*100+0.5)/100, 'f', 2, 64)
	whole, part, _ := strings.Cut(s, ".")
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "." + whole[i:]
	}
	if part = strings.TrimRight(part, "0"); part != "" {
		whole += "," + part
	}
	if v < 0 {
		whole = "-" + whole
	}
	return whole
}

// niceTicks are round values from below lo to above hi.
func niceTicks(lo, hi float64) (out []float64) {
	raw := or(hi-lo, 1) / 4
	p := math.Pow(10, math.Floor(math.Log10(raw)))
	step := 10 * p
	for _, k := range []float64{1, 2, 5, 10} {
		if k*p >= raw*0.999 {
			step = k * p
			break
		}
	}
	for i := math.Floor(lo/step + 1e-9); len(out) < 100; i++ {
		v, _ := strconv.ParseFloat(strconv.FormatFloat(i*step, 'g', 12, 64), 64)
		if out = append(out, v); i*step >= hi-step*1e-6 {
			break
		}
	}
	return
}

func chart(e *element, m measure) (out chartLayout) {
	title, series, rows := chartData(e.Label)
	kind, w, h, fs := e.Shape, e.W, e.H, e.FontSize
	lh := fs * lineHeight
	size := func(s string) float64 { return blockWidth(s, fs, m) }
	text := func(s string, x, y float64, align, c string) {
		out.texts = append(out.texts, chartText{s, x, y, fs, c, align})
	}
	rule := func(a, b pt, c string) {
		out.marks = append(out.marks, chartMark{kind: "path", pts: []pt{a, b}, stroke: c, flat: true, width: 1})
	}
	n := max(1, len(series))
	var all []float64
	for _, r := range rows {
		n = max(n, len(r.v))
		for _, v := range r.v {
			if !math.IsNaN(v) {
				all = append(all, v)
			}
		}
	}
	color := func(i int) string {
		if n < 2 && e.Stroke != "#1e1e1e" {
			return e.Stroke
		}
		return chartColors[i%6]
	}
	block := func(x, y, bw, bh float64, i int) {
		if bw > 0.5 && bh > 0.5 {
			out.marks = append(out.marks, chartMark{kind: "rectangle", pts: []pt{{x, y}, {bw, bh}}, stroke: color(i), fill: color(i)})
		}
	}
	key := func(x, y float64, c string) {
		out.marks = append(out.marks, chartMark{kind: "rectangle", pts: []pt{{x, y + lh/2 - 5}, {10, 10}}, stroke: c, fill: c, flat: true, width: 2})
	}
	dot := func(x, y float64, c string) {
		out.marks = append(out.marks, chartMark{kind: "ellipse", pts: []pt{{x, y}, {9, 9}}, stroke: "#ffffff", fill: c, flat: true, width: 2})
	}
	top := 0.0
	if title != "" {
		out.texts = append(out.texts, chartText{title, 0, 0, fs * 1.25, chartInk, "left"})
		top = lh*1.25 + 8
	}
	if len(rows) == 0 {
		if e.Label != "" {
			text(tr("Double click to add rows: name | number"), 0, top, "left", chartSoft)
		}
		return
	}

	if kind == "pie-chart" {
		vals, sum := make([]float64, len(rows)), 0.0
		for i, r := range rows {
			if v := r.at(0); v > 0 {
				vals[i] = v
				sum += v
			}
		}
		sum = or(sum, 1)
		r := math.Max(math.Min(h-top, w/2)/2-2, 5)
		cy, x, step := top+r, 2*r+24, math.Min(lh*1.3, (h-top)/float64(len(rows)))
		a, y := -math.Pi/2, math.Max(top, cy-step*float64(len(rows))/2)
		for i, row := range rows {
			c, end := chartColors[i%6], a+vals[i]/sum*2*math.Pi
			k := int(math.Ceil((end - a) / 0.1))
			pts := []pt{{r, cy}}
			for j := 0; j <= k; j++ {
				t := a
				if k > 0 {
					t = a + (end-a)*float64(j)/float64(k)
				}
				pts = append(pts, pt{r + r*math.Cos(t), cy + r*math.Sin(t)})
			}
			if k > 0 {
				out.marks = append(out.marks, chartMark{kind: "polygon", pts: pts, stroke: "#ffffff", fill: c, flat: false, width: 3})
			}
			key(x, y, c)
			text(row.name+" · "+trNumber(vals[i])+" (%"+trNumber(jsRound(vals[i]/sum*100))+")", x+20, y, "left", chartInk)
			a = end
			y += step
		}
		return
	}

	widest := func(ts []float64) (w float64) {
		for _, t := range ts {
			w = math.Max(w, size(trNumber(t)))
		}
		return
	}
	if kind == "scatter-chart" {
		var pts []chartRow
		lo, hi := pt{}, pt{}
		for _, r := range rows {
			if math.IsNaN(r.at(0)) || math.IsNaN(r.at(1)) {
				continue
			}
			pts = append(pts, r)
			for k := range 2 {
				lo[k], hi[k] = math.Min(lo[k], r.v[k]), math.Max(hi[k], r.v[k])
			}
		}
		xs, ys := niceTicks(lo[0], hi[0]), niceTicks(lo[1], hi[1])
		L, B, R := widest(ys)+10, h-2*lh-4, w-14
		if len(series) > 1 && series[1] != "" {
			text(series[1]+" ↑", 0, top, "left", chartInk)
		}
		if len(series) > 0 && series[0] != "" {
			text(series[0]+" →", w, h-lh, "right", chartInk)
		}
		top += lh + 8
		px := func(v float64) float64 { return L + (v-xs[0])/or(xs[len(xs)-1]-xs[0], 1)*(R-L) }
		py := func(v float64) float64 { return B - (v-ys[0])/or(ys[len(ys)-1]-ys[0], 1)*(B-top) }
		for _, t := range ys {
			rule(pt{L, py(t)}, pt{R, py(t)}, "#dee2e6")
			text(trNumber(t), L-8, py(t)-lh/2, "right", chartSoft)
		}
		for _, t := range xs {
			rule(pt{px(t), top}, pt{px(t), B}, "#dee2e6")
			text(trNumber(t), px(t), B+4, "center", chartSoft)
		}
		var busy []rect4
		for _, r := range pts {
			busy = append(busy, rect4{px(r.v[0]) - 6, py(r.v[1]) - 6, px(r.v[0]) + 6, py(r.v[1]) + 6})
		}
		for _, r := range pts {
			x, y, tw := px(r.v[0]), py(r.v[1]), size(r.name)
			dot(x, y, color(0))
			// the name goes where there is room: right, left, above, below; else right
			spots := []pt{{x + 9, y - lh/2}, {x - 9 - tw, y - lh/2}, {x - tw/2, y - lh - 5}, {x - tw/2, y + 5}}
			at := slices.IndexFunc(spots, func(p pt) bool {
				return p[0] > L && p[0]+tw < w && p[1] > top-lh && !slices.ContainsFunc(busy, func(o rect4) bool {
					return p[0] < o[2] && p[0]+tw > o[0] && p[1]+3 < o[3] && p[1]+lh-3 > o[1]
				})
			})
			p := spots[max(at, 0)]
			busy = append(busy, rect4{p[0], p[1], p[0] + tw, p[1] + lh})
			text(r.name, p[0], p[1], "left", chartInk)
		}
		return
	}

	if n > 1 { // names of the series
		x := 0.0
		for i := range n {
			name := strconv.Itoa(i + 1)
			if i < len(series) && series[i] != "" {
				name = series[i]
			}
			tw := size(name) + 38
			if x > 0 && x+tw-18 > w {
				x, top = 0, top+lh
			}
			key(x, top, color(i))
			text(name, x+18, top, "left", chartInk)
			x += tw
		}
		top += lh + 8
	}
	stacked, count := kind == "stacked-chart", float64(len(rows))
	tall := all
	if stacked {
		tall = nil
		for _, r := range rows {
			sum := 0.0
			for _, v := range r.v {
				if v > 0 {
					sum += v
				}
			}
			tall = append(tall, sum)
		}
	}
	lo, hi := 0.0, 0.0
	for _, v := range tall {
		lo, hi = math.Min(lo, v), math.Max(hi, v)
	}

	if kind == "row-chart" { // the value stands at the end of its bar: no axis
		L, vw := 0.0, 0.0
		for _, r := range rows {
			L = math.Max(L, size(r.name))
		}
		L, vw = math.Min(L, w*0.5)+10, widest(all)+8
		x0 := L
		if lo < 0 {
			x0 += vw
		}
		px := func(v float64) float64 { return x0 + (v-lo)/or(hi-lo, 1)*math.Max(w-vw-x0, 10) }
		band := (h - top) / count
		t := math.Min(22, band*0.8/float64(n))
		for k, r := range rows {
			y := top + band*(float64(k)+0.5)
			text(r.name, L-10, y-lh/2, "right", chartInk)
			for i, d := range r.v {
				if math.IsNaN(d) {
					continue
				}
				yy := y + (float64(i)-float64(n)/2)*t
				block(math.Min(px(0), px(d)), yy+1, math.Abs(px(d)-px(0)), t-2, i)
				if d < 0 {
					text(trNumber(d), px(d)-6, yy+t/2-lh/2, "right", chartSoft)
				} else {
					text(trNumber(d), px(d)+6, yy+t/2-lh/2, "left", chartSoft)
				}
			}
		}
		rule(pt{px(0), top}, pt{px(0), h}, chartSoft)
		return
	}

	// upright: bars, stacked, line. Names that do not fit break between words; if they still do not, some are left out
	lined := kind == "line-chart"
	if lined && len(all) > 0 && slices.Min(all) > slices.Max(all)/2 {
		lo = slices.Min(all)
	}
	ticks, vw := niceTicks(lo, hi), widest(all)
	capped := !lined && !stacked && n < 2 && vw+4 < w/count // every bar has its value on top: no axis
	L, R := widest(ticks)+10, w
	if capped {
		L = 0
	}
	if lined {
		R = w - vw - 10
	}
	band := math.Max(R-L, 10) / count
	names, wide, deep := make([]string, len(rows)), 0.0, 1
	for k, r := range rows {
		a := ""
		for _, t := range strings.Split(r.name, " ") {
			last := a[strings.LastIndex(a, "\n")+1:]
			switch {
			case a == "":
				a = t
			case size(last+" "+t) < band-4:
				a += " " + t
			default:
				a += "\n" + t
			}
		}
		names[k], wide, deep = a, math.Max(wide, size(a)), max(deep, lineCount(a))
	}
	room := band + 2
	if lined {
		room = band + 6
	}
	skip := max(1, int(math.Ceil(wide/room)))
	B, T := h-float64(deep)*lh-6, top+6
	if capped || stacked {
		T = top + lh
	}
	a, b, under := ticks[0], ticks[len(ticks)-1], 0.0
	if capped {
		if a, b = lo, hi; lo < 0 {
			under = lh
		}
	}
	py := func(v float64) float64 { return B - under - (v-a)/or(b-a, 1)*math.Max(B-T-under, 10) }
	if !capped {
		for _, t := range ticks {
			c := "#dee2e6"
			if t == 0 {
				c = chartSoft
			}
			rule(pt{L, py(t)}, pt{R, py(t)}, c)
			text(trNumber(t), L-8, py(t)-lh/2, "right", chartSoft)
		}
	}
	for k, s := range names {
		if k%skip == 0 {
			text(s, L+band*(float64(k)+0.5), B+6, "center", chartInk)
		}
	}
	if lined {
		var ends []float64
		for i := range n {
			var run, known []pt
			var last float64
			flush := func() {
				if len(run) > 1 {
					out.marks = append(out.marks, chartMark{kind: "path", pts: run, stroke: color(i), width: math.Max(e.width(), 2)})
				}
				run = nil
			}
			for k, r := range rows {
				if d := r.at(i); math.IsNaN(d) {
					flush()
				} else {
					p := pt{L + band*(float64(k)+0.5), py(d)}
					run, known, last = append(run, p), append(known, p), d
				}
			}
			flush()
			if len(rows) < 25 {
				for _, p := range known {
					dot(p[0], p[1], color(i))
				}
			}
			if len(known) > 0 {
				p := known[len(known)-1]
				if !slices.ContainsFunc(ends, func(y float64) bool { return math.Abs(y-p[1]) < lh*0.8 }) {
					ends = append(ends, p[1])
					text(trNumber(last), p[0]+10, p[1]-lh/2, "left", chartInk)
				}
			}
		}
		return
	}
	t := math.Min(52, band*0.72/float64(n))
	if stacked {
		t = math.Min(52, band*0.72)
	}
	for k, r := range rows {
		x, sum := L+band*(float64(k)+0.5), 0.0
		for i, d := range r.v {
			switch {
			case math.IsNaN(d):
			case stacked: // white between the parts
				up := math.Max(d, 0)
				block(x-t/2, py(sum+up), t, py(sum)-py(sum+up)-2, i)
				sum += up
			default:
				block(x+(float64(i)-float64(n)/2)*t+1, math.Min(py(0), py(d)), t-2, math.Abs(py(d)-py(0)), i)
				if capped && d < 0 {
					text(trNumber(d), x, py(d)+2, "center", chartInk)
				} else if capped {
					text(trNumber(d), x, py(d)-lh-1, "center", chartInk)
				}
			}
		}
		if stacked && size(trNumber(sum)) < band {
			text(trNumber(sum), x, py(sum)-lh-1, "center", chartInk)
		}
	}
	if capped {
		rule(pt{L, py(0)}, pt{R, py(0)}, chartSoft)
	}
	return
}

func (p *painter) chart(o *list, e *element) {
	l := chart(e, p.text.measure)
	for _, m := range l.marks {
		if slices.ContainsFunc(m.pts, func(q pt) bool { return math.IsNaN(q[0] + q[1]) }) { // never into the rasterizer
			continue
		}
		opts := p.rough(e)
		opts.fill, opts.hachureGap = m.fill != "", 6
		if opts.fillStyle = e.FillStyle; p.clean {
			opts.fillStyle = "solid"
		}
		if m.flat {
			opts.fillStyle, opts.roughness = "solid", 0
		}
		if m.kind == "polygon" {
			opts.roughness = 0
		}
		opts.single = e.StrokeStyle != "solid" || opts.roughness == 0
		k := ink{stroke: m.stroke, fill: m.fill, width: or(m.width, e.width()), dash: dashes(e), sketch: 1.5}
		r := newRough(opts)
		switch m.kind {
		case "path":
			p.sets(o, []opset{r.polyline(m.pts, false)}, k)
		case "polygon":
			p.sets(o, r.polygon(m.pts), k)
		case "rectangle":
			p.sets(o, r.rectangle(m.pts[0][0], m.pts[0][1], m.pts[1][0], m.pts[1][1]), k)
		case "ellipse":
			p.sets(o, r.ellipse(m.pts[0][0], m.pts[0][1], m.pts[1][0], m.pts[1][1]), k)
		}
	}
	for _, t := range l.texts {
		if math.IsNaN(t.x + t.y) {
			continue
		}
		p.lines(o, t.s, t.x, t.y, t.size, t.c, t.align)
	}
}
