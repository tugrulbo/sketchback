package main

import (
	"encoding/json"
	"math"
	"os"
	"strings"
	"testing"
)

func TestChartValue(t *testing.T) {
	for s, want := range map[string]float64{"12": 12, "1,250": 1250, "1.250": 1.25, "12,5": 12.5, "40%": 40, "0.125": 0.125, "-3": -3, "1.234.567,8": 1234567.8, "1,234,567.8": 1234567.8, "1,234,567": 1234567, "12.5": 12.5} {
		if v := chartValue(s); math.Abs(v-want) > 1e-9 {
			t.Errorf("%s = %v", s, v)
		}
	}
	inTurkish(t)
	for s, want := range map[string]float64{"1.250": 1250, "1,250": 1.25, "12,5": 12.5, "12.5": 12.5, "%40": 40, "0.125": 0.125, "1.234.567,8": 1234567.8} {
		if v := chartValue(s); math.Abs(v-want) > 1e-9 {
			t.Errorf("Turkish: %s = %v", s, v)
		}
	}
	for _, s := range []string{"", "-", "abc", "12a", "."} {
		if v := chartValue(s); !math.IsNaN(v) {
			t.Errorf("%q = %v", s, v)
		}
	}
}

// The server and the window must read a label alike: native/recorded_test.go checks the window against the same file.
func TestChartLabels(t *testing.T) {
	inTurkish(t) // the labels in the file are Turkish
	raw, err := os.ReadFile("testdata/chart_labels.json")
	if err != nil {
		t.Fatal(err)
	}
	var list []struct {
		Label, Title string
		Series       []string
		Rows         [][]any
	}
	if err := json.Unmarshal(raw, &list); err != nil || len(list) == 0 {
		t.Fatal(err, len(list))
	}
	for _, want := range list {
		title, series, rows := chartData(want.Label)
		if title != want.Title || strings.Join(series, "|") != strings.Join(want.Series, "|") || len(rows) != len(want.Rows) {
			t.Errorf("%q: %q %v %v / %+v", want.Label, title, series, rows, want)
			continue
		}
		for k, r := range rows {
			vals := want.Rows[k][1].([]any)
			if r.name != want.Rows[k][0] || len(vals) != len(r.values) {
				t.Errorf("%q: %v / %v", want.Label, r, want.Rows[k])
				continue
			}
			for j, v := range r.values {
				if b, ok := vals[j].(float64); ok == math.IsNaN(v) || ok && b != v {
					t.Errorf("%q: %v / %v", want.Label, r, want.Rows[k])
				}
			}
		}
	}
}

func TestChartUpdateKeepsPlace(t *testing.T) {
	in := chartIn{ID: "speed", Kind: "bar-chart", Title: "Hız", Rows: []chartRow{{"biz", []any{1250.5}}, {"onlar", []any{nil}}}}
	ops, _, _, err := buildChart(in, nil)
	if err != nil {
		t.Fatal(err)
	}
	e := wireElems(ops)[0]
	if str(e, "label") != "Hız\nbiz | 1250.5\nonlar |" {
		t.Errorf("%q", str(e, "label"))
	}
	if notes := chartNotes(e); len(notes) != 1 || !strings.Contains(notes[0], "onlar") {
		t.Error(notes)
	}
	e["x"], e["w"], e["stroke"] = 700.0, 640.0, "#e03131"
	in.Rows[1].Values[0] = 3.0
	ops, _, _, _ = buildChart(in, []Element{e})
	if n := wireElems(ops)[0]; n["x"] != 700.0 || n["w"] != 640.0 || n["stroke"] != "#e03131" || !strings.HasSuffix(str(n, "label"), "onlar | 3") {
		t.Error(n)
	}
	in.Rows = []chartRow{{"a", []any{1.0, 2.0}}}
	if _, _, _, err := buildChart(in, nil); err == nil {
		t.Error("two series need names")
	}
}
