package main

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"testing"
	"unicode/utf8"
)

func fakeMeasure(s string, size float64) float64 {
	return float64(utf8.RuneCountInString(s)) * size * 0.5
}

func testBoard(r *rand.Rand) []map[string]any {
	shapes := []string{"", "", "table", "cylinder", "pill", "data", "document", "subroutine", "hexagon", "cloud", "lifeline", "frame"}
	heads := []any{nil, "arrow", "none", "one", "zero-one", "many", "zero-many", "triangle", "diamond"}
	pick := func(n int) int { return r.IntN(n) }
	var els []map[string]any
	for i := range 9 {
		e := map[string]any{"id": fmt.Sprint("s", i), "seed": 1, "type": []string{"rect", "rect", "ellipse", "diamond", "text", "comment"}[pick(6)],
			"x": float64(pick(900)), "y": float64(pick(700)), "w": float64(40 + pick(200)), "h": float64(30 + pick(300))}
		switch e["type"] {
		case "rect":
			if s := shapes[pick(len(shapes))]; s != "" {
				e["shape"] = s
			}
			if e["shape"] == "table" {
				e["label"] = "users\nid int PK\nname text\nteam_id int FK"
			} else if pick(2) == 0 {
				e["label"] = "Etiket\niki satır"
			}
		case "text", "comment":
			e["text"] = "Kısa not\nikinci satır"
		}
		if pick(2) == 0 {
			e["fill"] = "#ffffff"
		}
		els = append(els, e)
	}
	for i := range 14 {
		e := map[string]any{"id": fmt.Sprint("a", i), "seed": 1, "type": []string{"arrow", "arrow", "line"}[pick(3)], "x": float64(pick(900)), "y": float64(pick(700)),
			"points": []any{[]any{0, 0}, []any{pick(300) - 150, pick(300) - 150}}}
		if pick(5) > 0 {
			e["from"] = fmt.Sprint("s", pick(9))
		}
		if pick(5) > 0 {
			e["to"] = fmt.Sprint("s", pick(9))
		}
		if h := heads[pick(len(heads))]; h != nil {
			e["head"] = h
		}
		if h := heads[pick(len(heads))]; h != nil {
			e["tail"] = h
		}
		switch pick(6) {
		case 0:
			e["elbow"] = true
		case 1:
			e["elbow"] = "x"
		case 2:
			e["elbow"], e["bend"] = "y", 0.3
		case 3:
			e["elbow"], e["via"] = true, []any{20, 60, 25}
		case 4:
			e["points"] = []any{[]any{0, 0}, []any{50, 80}, []any{160, 40}}
		}
		if pick(3) == 0 {
			e["fromRow"], e["toRow"] = "id", "team_id"
		}
		els = append(els, e)
	}
	for i, axis := range []any{"x", "y", nil} {
		e := map[string]any{"id": fmt.Sprint("d", i), "seed": 1, "type": "dim", "x": float64(pick(900)), "y": float64(pick(700)), "scale": 4, "suffix": " mm",
			"points": []any{[]any{0, 0}, []any{pick(200) - 100, pick(200) - 100}}}
		if axis != nil {
			e["axis"] = axis
		}
		els = append(els, e)
	}
	return els
}

type testPen struct {
	Pen map[string]any   `json:"pen"`
	Els []map[string]any `json:"els"`
}

func testPenLines(r *rand.Rand) (out []testPen) {
	els := []map[string]any{{"id": "a", "seed": 1, "type": "rect", "x": 0, "y": 0, "w": 100, "h": 60}, {"id": "b", "seed": 1, "type": "ellipse", "x": 300, "y": 200, "w": 120, "h": 80}}
	add := func(ps ...pt) {
		var full []any
		for i, p := range ps {
			if i == 0 {
				full = append(full, []any{0, 0})
				continue
			}
			q := ps[i-1]
			for k := 1; k <= 12; k++ {
				at := lerp(q, p, float64(k)/12)
				full = append(full, []any{r1(at[0] - ps[0][0] + r.Float64()*3), r1(at[1] - ps[0][1] + r.Float64()*3)})
			}
		}
		out = append(out, testPen{map[string]any{"id": "p", "type": "pen", "seed": 1, "x": ps[0][0], "y": ps[0][1], "points": full}, els})
	}
	for range 6 {
		w, h := 60+r.Float64()*200, 60+r.Float64()*150
		add(pt{500, 500}, pt{500 + w, 500}, pt{500 + w, 500 + h}, pt{500, 500 + h}, pt{502, 503})
		add(pt{500 + w/2, 500}, pt{500 + w, 500 + h/2}, pt{500 + w/2, 500 + h}, pt{500, 500 + h/2}, pt{500 + w/2, 502})
		add(pt{500 + w/2, 500}, pt{500 + w, 500 + h}, pt{500, 500 + h}, pt{500 + w/2, 502})
		var ring []pt
		for a := 0.0; a < 6.4; a += 0.3 {
			ring = append(ring, pt{600 + w*math.Cos(a), 600 + h*math.Sin(a)})
		}
		add(ring...)
		add(pt{100, 60}, pt{305, 215})
		add(pt{500, 500}, pt{500 + w, 505})
		add(pt{500, 500}, pt{700, 500}, pt{680, 490}, pt{700, 500}, pt{682, 512})
		add(pt{90, 50}, pt{250, 60 + h}, pt{320, 230})
		add(pt{500, 500}, pt{560, 540}, pt{520, 580}, pt{610, 600}, pt{530, 660})
	}
	return
}

func TestSameGeometryAsBefore(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 7))
	in := struct {
		Boards [][]map[string]any `json:"boards"`
		Clicks [][2]float64       `json:"clicks"`
		Pens   []testPen          `json:"pens"`
	}{Pens: testPenLines(r)}
	for range 60 {
		in.Boards = append(in.Boards, testBoard(r))
	}
	for range 150 {
		in.Clicks = append(in.Clicks, [2]float64{r.Float64() * 1100, r.Float64() * 1000})
	}
	var js struct {
		Boards []struct {
			Els    [][]float64
			Bounds []rect4
			Hits   [][]int
			At     []string
		}
		Pens [][]any
	}
	recorded(t, "geometry", &js)
	load := func(list []map[string]any) (els []*element) {
		for _, m := range list {
			els = append(els, newElement(m, fakeMeasure))
		}
		return
	}
	near := func(a, b float64) bool { return math.Abs(a-b) < 0.051 }
	for n, b := range in.Boards {
		els, want := routeArrows(load(b)), js.Boards[n]
		for i, e := range els {
			got := []float64{e.X, e.Y, e.W, e.H}
			for _, p := range e.Points {
				got = append(got, p...)
			}
			same := len(got) == len(want.Els[i])
			for k := range got {
				same = same && near(got[k], want.Els[i][k])
			}
			if !same {
				t.Errorf("board %d, %v:\n got %v\nwant %v", n, b[i], got, want.Els[i])
			}
			if g := e.bounds(fakeMeasure); !near(g[0], want.Bounds[i][0]) || !near(g[1], want.Bounds[i][1]) || !near(g[2], want.Bounds[i][2]) || !near(g[3], want.Bounds[i][3]) {
				t.Errorf("board %d, bounds of %v: %v, want %v", n, b[i], g, want.Bounds[i])
			}
		}
		for k, c := range in.Clicks {
			var hits []int
			for i, e := range els {
				if e.hit(c[0], c[1], 6, false, fakeMeasure) {
					hits = append(hits, i)
				}
			}
			if fmt.Sprint(hits) != fmt.Sprint(want.Hits[k]) {
				t.Errorf("board %d, click %v hits %v, want %v", n, c, hits, want.Hits[k])
			}
			id := ""
			if e := shapeAt(els, c[0], c[1], ""); e != nil {
				id = e.ID
			}
			if id != want.At[k] {
				t.Errorf("board %d, shape at %v: %q, want %q", n, c, id, want.At[k])
			}
		}
	}
	kinds := map[any]int{}
	for i, p := range in.Pens {
		q := recognize(newElement(p.Pen, fakeMeasure), load(p.Els))
		want := js.Pens[i]
		if q == nil || want == nil {
			kinds["pen"]++
			if (q == nil) != (want == nil) {
				t.Errorf("pen %d: %v, want %v", i, q, want)
			}
			continue
		}
		kinds[want[0]]++
		e := newElement(q, fakeMeasure)
		got := []any{e.Type, e.X, e.Y, e.W, e.H, e.From, e.To}
		for _, p := range e.Points {
			got = append(got, p[0], p[1])
		}
		same := len(got) == len(want)
		for k := range got {
			if v, ok := got[k].(float64); ok && same {
				same = near(v, want[k].(float64))
			} else {
				same = same && got[k] == want[k]
			}
		}
		if !same {
			t.Errorf("pen %d: %v, want %v", i, got, want)
		}
	}
	for _, k := range []any{"rect", "ellipse", "diamond", "line", "arrow", "pen"} {
		if kinds[k] == 0 {
			t.Errorf("no pen line became a %v: %v", k, kinds)
		}
	}
}

// Saving must not lose what this window does not know, and must round like the browser.
func TestElementKeepsUnknownFields(t *testing.T) {
	var e element
	if err := json.Unmarshal([]byte(`{"id":"a","type":"rect","x":1.26,"y":2,"w":30,"h":20,"claim":true,"sources":[{"url":"u"}],"fontSize":"big"}`), &e); err != nil {
		t.Fatal(err)
	}
	e.normalize(fakeMeasure)
	d := e.at(5.55, 7).with(map[string]any{"fill": "#fff", "claim": nil}, fakeMeasure).data()
	if d["x"] != 5.6 || d["fill"] != "#fff" || d["sources"] == nil || d["claim"] != nil || d["w"] != 30.0 {
		t.Errorf("saved as %v", d)
	}
	if e.X != 1.26 || e.Fill != "" || e.raw["claim"] != true {
		t.Error("the old element changed")
	}
}
