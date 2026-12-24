package main

import (
	"strings"
	"testing"
)

func TestOrderQuestion(t *testing.T) {
	store, brain := newTestBrain(t)
	info, err := store.Create("demo", "", "")
	if err != nil {
		t.Fatal(err)
	}
	id := info.ID
	mustDraw(t, store, id, put(Element{"id": "stock", "type": "rect", "x": 0.0, "y": 0.0, "w": 100.0, "h": 50.0}))
	v, _ := store.Get(id)
	in := mapBoardIn{Board: id, SourceVersion: v.DrawingVersion, Summary: "akış", Order: []OrderQuestion{
		{Things: []string{" stok ", "satış", "stok"}, Elements: []string{"stock", "missing"}},
		{Things: []string{"tek"}},
	}}
	if _, err := brain.MapBoard(in); err != nil {
		t.Fatal(err)
	}
	m, _ := brain.BoardMapFor(id, v.DrawingVersion)
	if len(m.Order) != 1 || strings.Join(m.Order[0].Things, ",") != "stok,satış" || len(m.Order[0].Elements) != 1 {
		t.Fatalf("a question needs two different things: %+v", m.Order)
	}
	if c := brain.Context("demo", ""); !strings.Contains(c, "stok / satış") {
		t.Errorf("Claude does not see what it asked:\n%s", c)
	}

	// answered once: the question does not come again, in whatever order the things are named
	if err := brain.AddReplies(id, []Reply{{Question: m.Order[0].question(), Answer: "stok → satış"}}); err != nil {
		t.Fatal(err)
	}
	for range 2 { // the replies are gone after the first mapping
		in.Order = []OrderQuestion{{Things: []string{"Satış", "stok"}}, {Things: []string{"satış", "kargo"}}}
		if _, err := brain.MapBoard(in); err != nil {
			t.Fatal(err)
		}
		m, _ = brain.BoardMapFor(id, v.DrawingVersion)
		if len(m.Order) != 1 || m.Order[0].Things[1] != "kargo" {
			t.Errorf("what is known is asked again: %+v", m.Order)
		}
	}
}

func TestMapRequestAsksForTheOrder(t *testing.T) {
	r := mapRequest("b")
	for _, want := range []string{"order:", "comes first", "does not matter"} {
		if !strings.Contains(r, want) {
			t.Errorf("Map does not mention %q", want)
		}
	}
}
