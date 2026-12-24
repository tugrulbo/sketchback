package main

import "testing"

func TestPlaceNote(t *testing.T) {
	box := func(id string, x, y, w, h float64) Element {
		return Element{"id": id, "type": "rect", "x": x, "y": y, "w": w, "h": h}
	}
	// free on the right: right next to the part, top aligned
	els := []Element{box("a", 0, 0, 200, 100)}
	x, y, err := placeNote(els, "a", "kısa not")
	if err != nil || x != 200+noteGap || y != 0 {
		t.Fatalf("right of the part: %v,%v %v", x, y, err)
	}
	// right side taken: the note must not land on the neighbour and stays close to the part
	els = append(els, box("b", 230, -50, 300, 400))
	x, y, err = placeNote(els, "a", "kısa not")
	if err != nil {
		t.Fatal(err)
	}
	w, h := noteSize("kısa not")
	nb := [4]float64{x, y, x + w, y + h}
	if b := elemBounds(els[1]); nb[0] < b[2] && nb[2] > b[0] && nb[1] < b[3] && nb[3] > b[1] {
		t.Fatalf("note on top of b: %v", nb)
	}
	if x != 0 || y != 100+noteGap {
		t.Fatalf("expected below the part, got %v,%v", x, y)
	}
	// general notes: one column right of the drawing, one under the other
	x1, y1, _ := placeNote(els, "", "genel")
	if x1 < 530 {
		t.Fatalf("general note inside the drawing: %v", x1)
	}
	els = append(els, Element{"id": "n1", "type": "comment", "author": "claude", "x": x1, "y": y1, "text": "genel"})
	x2, y2, _ := placeNote(els, "", "ikinci genel")
	if x2 != x1 || y2 <= y1 {
		t.Fatalf("second general note not under the first: %v,%v after %v,%v", x2, y2, x1, y1)
	}
	if _, _, err := placeNote(els, "missing", "x"); err == nil {
		t.Fatal("missing target accepted")
	}
}
