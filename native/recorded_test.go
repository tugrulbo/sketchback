package main

import (
	"compress/gzip"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// recorded reads what the code of the old browser UI (until 2026-12-24) answered to the same input: boards drawn there must
// still look and behave the same. The input is made in the test from a fixed seed; whoever changes it, or a shape on purpose,
// must drop or replace the records.
func recorded(t *testing.T, name string, out any) {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", name+".json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.NewDecoder(z).Decode(out); err != nil {
		t.Fatal(err)
	}
}

// The window and the server must read the label of a chart alike (chart_test.go of the server reads the same file).
func TestChartLabels(t *testing.T) {
	raw, err := os.ReadFile("../testdata/chart_labels.json")
	if err != nil {
		t.Fatal(err)
	}
	var list []struct {
		Label, Title string
		Series       []string
		Rows         [][2]json.RawMessage
	}
	if err := json.Unmarshal(raw, &list); err != nil || len(list) == 0 {
		t.Fatal(err, len(list))
	}
	setLanguage(langTurkish) // the records were made in Turkish
	defer setLanguage(langEnglish)
	for _, want := range list {
		title, series, rows := chartData(want.Label)
		if title != want.Title || strings.Join(series, "|") != strings.Join(want.Series, "|") || len(rows) != len(want.Rows) {
			t.Errorf("%q: %q %v %v", want.Label, title, series, rows)
			continue
		}
		for i, r := range rows {
			var name string
			var values []*float64
			_ = json.Unmarshal(want.Rows[i][0], &name)
			_ = json.Unmarshal(want.Rows[i][1], &values)
			same := r.name == name && len(r.v) == len(values)
			for k := range values {
				same = same && (values[k] == nil && math.IsNaN(r.v[k]) || values[k] != nil && *values[k] == r.v[k])
			}
			if !same {
				t.Errorf("%q: %v, want %s", want.Label, r, want.Rows[i])
			}
		}
	}
}

// Whatever the user types, a chart is drawn: a line chart without numbers once looped until the memory was full.
func TestChartWithoutNumbers(t *testing.T) {
	for _, kind := range []string{"bar-chart", "row-chart", "stacked-chart", "line-chart", "pie-chart", "scatter-chart"} {
		for _, label := range []string{"Boş\nA | yok\nB | yok", "\n | x | y\nA | - | -", "Uzun\nA | " + strings.Repeat("9", 400) + "\nB | 3", "Yakın\nA | 100000000000000000\nB | 100000000000000032", "Tek\nA | 5"} {
			c := chart(newElement(map[string]any{"type": "rect", "shape": kind, "x": 0, "y": 0, "w": 400, "h": 300, "label": label, "fontSize": 14, "stroke": "#1e1e1e", "strokeWidth": 2}, fakeMeasure), fakeMeasure)
			bad := len(c.marks)+len(c.texts) > 300
			for _, m := range c.marks {
				for _, p := range m.pts {
					bad = bad || math.IsNaN(p[0]+p[1]) || math.IsInf(p[0]+p[1], 0)
				}
			}
			for _, x := range c.texts {
				bad = bad || math.IsNaN(x.x+x.y+x.size) || math.IsInf(x.x+x.y+x.size, 0)
			}
			if bad {
				t.Errorf("%s %.40q: a place that is not a number, or too many marks (%d)", kind, label, len(c.marks))
			}
		}
	}
}
