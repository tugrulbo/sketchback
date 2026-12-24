package main

import (
	"fmt"
	"math"
	"math/rand/v2"
	"strings"
	"testing"
)

// drawn is the final state of the diagram on the board (arrows routed).
func drawn(t *testing.T, in diagramIn, existing []Element) []Element {
	t.Helper()
	ops, _, _, err := buildDiagram(in, existing)
	if err != nil {
		t.Fatal(err)
	}
	var els []Element
	for _, op := range ops {
		if op["op"] != "put" {
			continue
		}
		e := op["element"].(Element)
		if err := fixElement(e, "claude"); err != nil {
			t.Fatal(err)
		}
		els = append(els, e)
	}
	routeArrows(els)
	return els
}

// crossings are pieces of arrows that go through boxes (the arrow's own ends too: it may touch its box only at the edge).
func crossings(els []Element) []string {
	var bad []string
	for _, a := range els {
		if str(a, "type") != "arrow" {
			continue
		}
		pts := absPoints(a)
		for _, b := range els {
			s, ok := shapeOf(b)
			if !ok || strings.Contains(str(b, "id"), "-lane-") {
				continue
			}
			if s.kind == "data" { // a slanted edge is inside the bounding box
				k := dataSkew(s.w, s.h)/2 + 1
				s.x, s.w = s.x+k, s.w-2*k
			} else if s.kind == "document" {
				s.h -= curveDepth(s.h)
			}
			for i := 1; i < len(pts); i++ {
				x0, x1 := min(pts[i-1][0], pts[i][0]), max(pts[i-1][0], pts[i][0])
				y0, y1 := min(pts[i-1][1], pts[i][1]), max(pts[i-1][1], pts[i][1])
				if x1 > s.x+1 && x0 < s.x+s.w-1 && y1 > s.y+1 && y0 < s.y+s.h-1 {
					bad = append(bad, fmt.Sprintf("%s piece %d → %s", str(a, "id"), i, str(b, "id")))
				}
			}
		}
	}
	return bad
}

func TestElbowNeverCrossesBoxes(t *testing.T) {
	kinds := []string{"rect", "ellipse", "diamond", "pill", "data", "cylinder", "document", "subroutine", "hexagon", "cloud"}
	for seed := range uint64(400) {
		r := rand.New(rand.NewPCG(seed, 1))
		in := diagramIn{ID: "g", Lines: "elbow"}
		if seed%2 == 1 {
			in.Direction = "right"
		}
		er := seed%4 >= 2
		n := 3 + r.IntN(12)
		for i := range n {
			node := diagramNode{ID: fmt.Sprint("n", i), Label: strings.Repeat("ab ", 1+r.IntN(6)), Shape: kinds[r.IntN(len(kinds))]}
			if er {
				node.Shape = "table"
				for c := range 1 + r.IntN(7) {
					node.Columns = append(node.Columns, fmt.Sprintf("c%d int", c))
				}
			} else if seed%3 == 0 {
				node.Lane = fmt.Sprint("kulvar ", r.IntN(3))
			}
			in.Nodes = append(in.Nodes, node)
		}
		for range n + r.IntN(n) {
			a, b := r.IntN(n), r.IntN(n)
			e := diagramEdge{From: fmt.Sprint("n", a), To: fmt.Sprint("n", b)}
			if er {
				e.FromRow = fmt.Sprint("c", r.IntN(len(in.Nodes[a].Columns)))
				e.ToRow = "c0"
			} else if r.IntN(3) == 0 {
				e.Label = "evet"
			}
			in.Edges = append(in.Edges, e)
		}
		els := drawn(t, in, nil)
		if bad := crossings(els); len(bad) > 0 {
			t.Fatalf("seed %d: arrow over a box: %v", seed, bad)
		}
		for _, e := range els {
			for _, p := range absPoints(e) {
				if math.IsNaN(p[0]) || math.IsInf(p[0], 0) || math.IsNaN(p[1]) {
					t.Fatalf("seed %d: a point of %s is damaged", seed, str(e, "id"))
				}
			}
		}
		// does not move when drawn again
		again := drawn(t, in, els)
		for i := range els {
			if els[i]["x"] != again[i]["x"] || els[i]["y"] != again[i]["y"] {
				t.Fatalf("seed %d: %s moved when drawn again", seed, str(els[i], "id"))
			}
		}
		// boxes do not overlap
		for i, a := range els {
			for _, b := range els[i+1:] {
				sa, oka := shapeOf(a)
				sb, okb := shapeOf(b)
				if oka && okb && !strings.Contains(str(a, "id")+str(b, "id"), "-lane-") &&
					min(sa.x+sa.w, sb.x+sb.w) > max(sa.x, sb.x) && min(sa.y+sa.h, sb.y+sb.h) > max(sa.y, sb.y) {
					t.Fatalf("seed %d: %s and %s overlap", seed, str(a, "id"), str(b, "id"))
				}
			}
		}
	}
}

func TestTableRelations(t *testing.T) {
	in := diagramIn{Nodes: []diagramNode{
		{ID: "users", Label: "kullanıcılar", Shape: "table", Columns: []string{"id int PK", "ad varchar(80)"}},
		{ID: "orders", Label: "siparişler", Shape: "table", Columns: []string{"id int PK", "user_id int FK", "tutar decimal(10,2)"}},
	}, Edges: []diagramEdge{{From: "orders", To: "users", FromRow: "user_id", ToRow: "id"}}}
	els := drawn(t, in, nil)
	arrow, orders := els[2], els[1]
	if arrow["tail"] != "many" || arrow["head"] != "one" {
		t.Fatalf("ends FK → PK: %v / %v", arrow["tail"], arrow["head"])
	}
	want, _ := rowY(orders, "user_id")
	if y := num(arrow, "y", 0); math.Abs(y-want) > 0.11 || math.Abs(want-num(orders, "y", 0)-2.5*25.6) > 0.11 {
		t.Fatalf("the arrow is not in line with the column: %v, want %v", y, want)
	}
	if x := num(arrow, "x", 0); math.Abs(x-num(orders, "x", 0)-num(orders, "w", 0)) > 0.11 {
		t.Fatalf("the crow's foot does not touch the table: %v", x)
	}
	if line := elementLine(arrow); !strings.Contains(line, "orders.user_id->users.id") || strings.Contains(line, "via") {
		t.Fatalf("list line: %s", line)
	}
	in.Edges[0].ToRow = "kimlik"
	if _, _, _, err := buildDiagram(in, nil); err == nil || !strings.Contains(err.Error(), "kimlik") {
		t.Fatalf("a missing column must give an error: %v", err)
	}
	if err := fixElement(Element{"type": "rect", "shape": "silindir"}, ""); err == nil {
		t.Fatal("an unknown shape must give an error")
	}
	rows := tableLines("sipariş kalemleri\nid int PK, FK\nnot")
	if rows[0].name != "sipariş kalemleri" || rows[1] != (tableLine{"id", "int", "PK FK"}) || rows[2].name != "not" {
		t.Fatalf("rows: %+v", rows)
	}
}

// In an existing flow: an arrow tied to a table follows its column when the table moves; a free end stays where it is.
func TestElbowFollowsAndStaysPut(t *testing.T) {
	els := []Element{
		{"id": "a", "type": "rect", "shape": "table", "label": "a\nid int PK", "x": 0.0, "y": 0.0},
		{"id": "k", "type": "arrow", "from": "a", "fromRow": "id", "elbow": true, "x": 0.0, "y": 0.0, "points": []any{[]any{0.0, 0.0}, []any{400.0, 200.0}}},
	}
	for _, e := range els {
		if err := fixElement(e, "claude"); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 3 {
		routeArrows(els)
		pts := absPoints(els[1])
		if end := pts[len(pts)-1]; end != [2]float64{400, 200} {
			t.Fatalf("round %d: the free end moved: %v", i, end)
		}
	}
	els[0]["y"] = 100.0
	routeArrows(els)
	if y := num(els[1], "y", 0); math.Abs(y-(100+1.5*25.6)) > 0.11 {
		t.Fatalf("ok tabloyla gelmedi: %v", y)
	}
}
