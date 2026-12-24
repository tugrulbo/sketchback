package main

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

var testPens = [][][]float64{
	{{0, 0}, {10, 4}, {25, 9}, {40, 30}, {38, 60}, {10, 80}, {12, 40}}, {{5, 5}}, {{0, 0}, {30, 10}},
	{{0, 0, .2}, {20, 5, .6}, {50, 30, .9}, {80, 20, .4}},
}

// The same seed must give the same wobble as in the old browser UI.
func oldDrawings(t *testing.T) map[string]json.RawMessage {
	t.Helper()
	var out map[string]json.RawMessage
	recorded(t, "sketch", &out)
	return out
}

func TestSameSketchAsBefore(t *testing.T) {
	js := oldDrawings(t)
	pts := []pt{{0, 0}, {60, 40}, {140, 10}, {300, 120}}
	path := []rop{move(20, 0), line(180, 0), quad(200, 0, 200, 20), line(200, 80), bez(200, 120, 0, 120, 0, 80), line(0, 20), shut()}
	kinds := map[string]setKind{"path": setPath, "fillPath": setFill, "fillSketch": setSketch}
	for name, raw := range js {
		if name == "pens" {
			continue
		}
		f := strings.Split(name, "|")
		o := roughOpts{roughness: map[string]float64{"0": 0, "1": 1, "1.7": 1.7}[f[1]], fill: f[2] != "none", fillStyle: f[2],
			seed: map[string]int64{"7": 7, "912345678": 912345678}[f[3]], single: f[4] == "true", hachureAngle: -41, hachureGap: 8}
		r := newRough(o)
		var got []opset
		switch f[0] {
		case "rect":
			got = r.rectangle(0, 0, 260, 90)
		case "ellipse":
			got = r.ellipse(80, 50, 160, 100)
		case "curve":
			got = r.curve(pts)
		case "path":
			got = r.path(path)
		case "lines":
			got = []opset{r.polyline(pts, false)}
		}
		var want [][2]json.RawMessage
		if err := json.Unmarshal(raw, &want); err != nil {
			t.Fatal(err)
		}
		if len(want) != len(got) {
			t.Errorf("%s: %d sets, the record has %d", name, len(got), len(want))
			continue
		}
		for i, w := range want {
			var kind string
			var ops [][]any
			json.Unmarshal(w[0], &kind)
			json.Unmarshal(w[1], &ops)
			if kinds[kind] != got[i].kind || len(ops) != len(got[i].ops) {
				t.Errorf("%s set %d: kind %d with %d operations, the record %s with %d", name, i, got[i].kind, len(got[i].ops), kind, len(ops))
				continue
			}
		ops:
			for k, op := range ops {
				for n, v := range op[1:] {
					if d := got[i].ops[k].d[n]; math.Abs(d-v.(float64)) > 1e-6 {
						t.Errorf("%s set %d operation %d: %v, the record %v", name, i, k, got[i].ops[k], op)
						break ops
					}
				}
			}
		}
	}
}

func TestSamePenAsBefore(t *testing.T) {
	var want [][]pt
	if err := json.Unmarshal(oldDrawings(t)["pens"], &want); err != nil {
		t.Fatal(err)
	}
	for i, pen := range testPens {
		got := penOutline(pen, 7)
		if len(got) != len(want[i]) {
			t.Errorf("pen %d: %d points, the record has %d", i, len(got), len(want[i]))
			continue
		}
		for k := range got {
			if math.Abs(got[k][0]-want[i][k][0]) > 1e-6 || math.Abs(got[k][1]-want[i][k][1]) > 1e-6 {
				t.Errorf("pen %d point %d: %v, the record %v", i, k, got[k], want[i][k])
				break
			}
		}
	}
}
