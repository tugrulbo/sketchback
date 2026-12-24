package main

import "testing"

func TestDiagramFrame(t *testing.T) {
	x, y := 600.0, 0.0
	in := diagramIn{Board: "b", ID: "p2", X: &x, Y: &y, Frame: "Faz 2", Nodes: []diagramNode{{ID: "d1", Label: "Sepet"}, {ID: "d2", Label: "Ödeme"}},
		Edges: []diagramEdge{{From: "d1", To: "d2"}}}
	ops, _, _, err := buildDiagram(in, nil)
	if err != nil {
		t.Fatal(err)
	}
	var frame Element
	for _, op := range ops {
		if e, _ := op["element"].(Element); str(e, "id") == "p2-frame" {
			frame = e
		}
	}
	if frame == nil || str(frame, "shape") != "frame" || str(frame, "label") != "Faz 2" {
		t.Fatalf("no phase frame: %v", frame)
	}
	if fx := num(frame, "x", 0); fx < 500 || fx > 600 {
		t.Fatalf("frame does not hug its nodes: x=%v", fx)
	}
	if ids := toStrings(ops[len(ops)-1]["ids"]); len(ids) == 0 || ids[0] != "p2-frame" {
		t.Fatalf("frame not sent behind: %v", ops[len(ops)-1])
	}
}
