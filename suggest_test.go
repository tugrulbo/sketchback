package main

import "testing"

func TestSuggest(t *testing.T) {
	t.Cleanup(func() { currentTuning.Store(nil) })
	store, brain := newTestBrain(t)
	old, now := drawnBoard(t, store, "eski"), drawnBoard(t, store, "yeni")
	mustMap(t, brain, mapBoardIn{Board: old, Links: links("stok → besler → satış", "depo → doldurur → stok", "kasa → yazar → fiş")})
	put := func(board string, els ...Element) {
		t.Helper()
		for _, e := range els {
			if _, _, err := store.Apply(board, []Op{{"op": "put", "element": e}}, "c", ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	box := func(id, label string, x float64) Element {
		return Element{"id": id, "type": "rect", "x": x, "y": 300.0, "w": 140.0, "h": 60.0, "label": label, "stroke": "#2f9e44"}
	}
	// an arrow drawn on another board is a source too; "satış" comes first because it comes from two places
	put(old, box("s", "Stok", 0), box("r", "raf", 400), box("v", "Satış", 800),
		Element{"id": "sr", "type": "arrow", "x": 0.0, "y": 0.0, "points": []any{[]any{0.0, 0.0}, []any{1.0, 1.0}}, "from": "s", "to": "r"})
	put(now, box("mine", "STOK", 1000), box("wall", "x", 1300))

	got, err := brain.Suggest(now, "mine")
	if err != nil || len(got) != 3 {
		t.Fatalf("%v %+v", err, got)
	}
	byText := map[string]suggestion{}
	for i, g := range got {
		byText[g.Text] = g
		b := elemBounds(g.Elements[0])
		v, _ := store.Get(now)
		for _, e := range append(v.Elements, func() (o []Element) {
			for _, p := range got[:i] {
				o = append(o, p.Elements[0])
			}
			return
		}()...) {
			if x := elemBounds(e); intersects(b, x[:]) {
				t.Errorf("%s overlaps %v", g.Text, e["id"])
			}
		}
		if str(g.Elements[0], "stroke") != "#2f9e44" || num(g.Elements[1], "x", 0) == 1070 {
			t.Errorf("style or arrow: %+v", g.Elements)
		}
	}
	if out, in := byText["satış"], byText["depo"]; out.Verb != "besler" || !out.Out || num(out.Elements[0], "x", 0) < 1140 || in.Out || num(in.Elements[0], "x", 0) > 1000 || str(in.Elements[1], "to") != "mine" {
		t.Errorf("directions: %+v", byText)
	}
	put(now, byText["satış"].Elements...)
	if got, _ = brain.Suggest(now, "mine"); len(got) != 2 {
		t.Errorf("a drawn concept must not be offered again: %+v", got)
	}
	for text, want := range map[string]int{"stok durumu": 2, "stoklar": 0, "çok uzun bir yazı içinde stok": 0, "★ stok": 2} {
		put(now, box("mine", text, 1000))
		if got, _ = brain.Suggest(now, "mine"); len(got) != want {
			t.Errorf("%q: %d, want %d", text, len(got), want)
		}
	}
	off := defaultTuning()
	off.NoSuggest = true
	setTuning(off)
	put(now, box("mine", "stok", 1000))
	if got, _ = brain.Suggest(now, "mine"); len(got) != 0 {
		t.Error("the setting must switch it off")
	}
}
