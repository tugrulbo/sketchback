package main

// Chart: one element (rect, shape bar-chart …). Its data is in its label: the first line is the title, the next ones "name | number | number";
// a first line with an empty name ("| 2025 | 2026") or without numbers names the series. When the user corrects the text the chart is drawn again. The drawing
// and the same reading rule are in native/chart.go: if one changes the other has to change too.

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var chartKinds = []string{"bar-chart", "stacked-chart", "row-chart", "line-chart", "pie-chart", "scatter-chart"}

func isChart(e Element) bool { return strings.HasSuffix(str(e, "shape"), "-chart") }

// isFrame is a screen frame or a phase frame (shape:frame): its name is above it, its contents are separate elements.
func isFrame(e Element) bool {
	s := str(e, "shape")
	return s == "phone" || s == "browser" || s == "frame"
}

type chartRow struct {
	Label  string `json:"label" jsonschema:"name of the row (month, product …)"`
	Values []any  `json:"values" jsonschema:"one number per series; null if unknown. scatter-chart: [x, y]"`
}

type chartIn struct {
	Board  string     `json:"board" jsonschema:"board id"`
	ID     string     `json:"id" jsonschema:"id of the chart (English). Calling again with the same id updates it"`
	Kind   string     `json:"kind" jsonschema:"bar-chart (comparison) | row-chart (long names, ranking) | stacked-chart (parts of a whole, row by row) | line-chart (change over time) | pie-chart (at most 6 slices) | scatter-chart (place between two measures, e.g. effort / effect)"`
	Title  string     `json:"title" jsonschema:"title; write the unit too: Duration (ms)"`
	Series []string   `json:"series,omitempty" jsonschema:"names of the series (required with more than one, at most 6); scatter-chart: [name of the x axis, name of the y axis]"`
	Rows   []chartRow `json:"rows" jsonschema:"rows of data, in the order to be shown"`
	X      *float64   `json:"x,omitempty" jsonschema:"top left corner x (left out: its old place or right of the existing drawing)"`
	Y      *float64   `json:"y,omitempty" jsonschema:"top left corner y"`
	W      float64    `json:"w,omitempty" jsonschema:"width px (left out: from the data)"`
	H      float64    `json:"h,omitempty" jsonschema:"height px"`
	Color  string     `json:"color,omitempty" jsonschema:"colour of a single series, hex (default blue)"`
	Style  string     `json:"style,omitempty" jsonschema:"sketch (default, hatched hand-drawn) | clean (plain fill)"`
}

var (
	chartNum   = regexp.MustCompile(`^[-+]?[\d.,]*\d[\d.,]*$`)
	thousands  = regexp.MustCompile(`^[-+]?[1-9]\d{0,2}([.,]\d{3})+$`)
	chartSplit = regexp.MustCompile(`^(.*\S)\s+(\S+)$`)
)

// chartValue reads a number as people write it: 12.5 and 12,5, 1,250 (or 1.250 in Turkish), 40% and %40.
func chartValue(s string) float64 {
	s = strings.NewReplacer("%", "", " ", "").Replace(s)
	if !chartNum.MatchString(s) {
		return math.NaN()
	}
	v, err := strconv.ParseFloat(plainNumber(s, language() == langTurkish), 64)
	if err != nil {
		return math.NaN()
	}
	return v
}

type chartLine struct {
	name   string
	values []float64
}

func chartData(label string) (title string, series []string, rows []chartLine) {
	lines := strings.Split(label, "\n")
	for _, l := range lines[1:] {
		if strings.TrimSpace(l) == "" {
			continue
		}
		cells := strings.Split(l, "|")
		if m := chartSplit.FindStringSubmatch(strings.TrimSpace(l)); len(cells) == 1 && m != nil && !math.IsNaN(chartValue(m[2])) {
			cells = m[1:]
		}
		r := chartLine{name: strings.TrimSpace(cells[0])}
		known := false
		for i, c := range cells {
			cells[i] = strings.TrimSpace(c)
			if i > 0 {
				v := chartValue(cells[i])
				known = known || !math.IsNaN(v)
				r.values = append(r.values, v)
			}
		}
		if series == nil && rows == nil && len(cells) > 1 && (!known || cells[0] == "") {
			series = cells[1:]
			continue
		}
		rows = append(rows, r)
	}
	return strings.TrimSpace(lines[0]), series, rows
}

// plainNumber undoes the marks of thousands and decimals. With both marks the last one is the decimal; a single mark is one
// too, unless exactly three digits follow it and it is the mark of thousands in the user's language (1.250 in Turkish, 1,250 in English).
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

// decimal writes a number with the decimal mark of the user's language.
func decimal(v float64) string {
	s := strconv.FormatFloat(v, 'f', -1, 64)
	if language() == langTurkish {
		s = strings.Replace(s, ".", ",", 1)
	}
	return s
}

// chartNotes names data that will not show on the chart or be read wrongly.
func chartNotes(e Element) []string {
	var out []string
	_, series, rows := chartData(str(e, "label"))
	n := max(len(series), 1)
	scatter := str(e, "shape") == "scatter-chart"
	if scatter {
		n = 2
	}
	if len(rows) == 0 {
		return []string{"no rows of data (\"name | number\")"}
	}
	for _, r := range rows {
		switch {
		case !slices.ContainsFunc(r.values, func(v float64) bool { return !math.IsNaN(v) }):
			out = append(out, fmt.Sprintf("there is no number in the row %q", r.name))
		case len(r.values) > n:
			out = append(out, fmt.Sprintf("the row %q has %d numbers, there are %d series names", r.name, len(r.values), n))
		case str(e, "shape") == "pie-chart" && r.values[0] < 0:
			out = append(out, fmt.Sprintf("%q is negative: it cannot be a slice of a pie", r.name))
		}
	}
	if len(series) > 6 || str(e, "shape") == "pie-chart" && len(rows) > 6 {
		out = append(out, "more than 6 colours cannot be told apart: gather the small ones as \"Other\"")
	}
	return out
}

// chartSize is the size by the data: the names should fit side by side.
func chartSize(kind string, series []string, rows []chartLine) (w, h float64) {
	const fs = 14.0
	names, n := 0.0, float64(max(len(series), 1))
	for _, r := range rows {
		tw, _ := textSize(r.name, fs)
		names = max(names, tw)
	}
	count := float64(len(rows))
	switch kind {
	case "row-chart":
		return 520, max(150, 70+count*(n*22+14))
	case "pie-chart":
		return 390 + names, 250
	case "scatter-chart":
		return 520, 380
	case "line-chart":
		return min(max(480, count*44+90), 900), 300
	case "stacked-chart":
		n = 1
	}
	return min(max(380, count*max(names+18, n*26+22)+90), 1000), 300
}

func buildChart(in chartIn, existing []Element) ([]Op, []string, string, error) {
	fail := func(format string, a ...any) ([]Op, []string, string, error) {
		return nil, nil, "", fmt.Errorf(format, a...)
	}
	if !slices.Contains(chartKinds, in.Kind) {
		return fail("unknown kind %q (%s)", in.Kind, strings.Join(chartKinds, ", "))
	}
	if in.ID == "" || len(in.Rows) == 0 {
		return fail("id and at least one row are required")
	}
	n := 1
	for _, r := range in.Rows {
		n = max(n, len(r.Values))
	}
	if in.Kind == "pie-chart" && n > 1 {
		return fail("a pie-chart takes one series; for more use stacked-chart")
	}
	if len(in.Series) < n && n > 1 || len(in.Series) > n {
		return fail("the rows have %d numbers, series must give %d names", n, n)
	}
	cell := strings.NewReplacer("|", "/", "\n", " ")
	lines := []string{cell.Replace(in.Title)}
	if len(in.Series) > 0 {
		s := ""
		for _, name := range in.Series {
			s += " | " + cell.Replace(name)
		}
		lines = append(lines, strings.TrimSpace(s))
	}
	for _, r := range in.Rows {
		l := cell.Replace(r.Label) + " "
		for _, v := range r.Values {
			l += "| "
			switch v := v.(type) {
			case nil:
			case float64:
				l += decimal(v) + " "
			default:
				return fail("%q: values can only be numbers or null (%v)", r.Label, v)
			}
		}
		lines = append(lines, strings.TrimSpace(l))
	}
	label := strings.Join(lines, "\n")
	_, series, rows := chartData(label)
	w, h := chartSize(in.Kind, series, rows)
	i := indexOf(existing, in.ID)
	e := Element{}
	if i >= 0 {
		if !isChart(existing[i]) {
			return fail("the id %q is used by another element on the board; give another id", in.ID)
		}
		e = cloneMap(existing[i]) // place, colour and size as the user left them
		w, h = num(e, "w", w), num(e, "h", h)
	} else {
		x, y := placeGroup(existing, in.ID, nil, nil)
		e["x"], e["y"], e["roughness"], e["fontSize"] = x, y, 1.0, 14.0
	}
	for k, v := range map[string]*float64{"x": in.X, "y": in.Y} {
		if v != nil {
			e[k] = *v
		}
	}
	if in.W > 0 {
		w = in.W
	}
	if in.H > 0 {
		h = in.H
	}
	e["id"], e["type"], e["shape"], e["label"], e["w"], e["h"] = in.ID, "rect", in.Kind, label, w, h
	if in.Color != "" {
		e["stroke"] = in.Color
	}
	switch in.Style {
	case "clean":
		e["roughness"], e["fillStyle"] = 0.0, "solid"
	case "sketch":
		e["roughness"], e["fillStyle"] = 1.0, "hachure"
	}
	x, y := num(e, "x", 0), num(e, "y", 0)
	info := fmt.Sprintf("chart %q: %s, %d rows, %d series · area (%.0f, %.0f) → (%.0f, %.0f)", in.ID, in.Kind, len(rows), max(len(series), 1), x, y, x+w, y+h)
	return []Op{{"op": "put", "element": e}}, []string{in.ID}, info, nil
}
