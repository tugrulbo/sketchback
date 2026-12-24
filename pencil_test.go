package main

import (
	"context"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"
)

func mustDraw(t *testing.T, s *Store, board string, ops ...Op) drawResult {
	t.Helper()
	d, err := s.Draw(board, ops)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func getBoard(t *testing.T, s *Store, id string) BoardView {
	t.Helper()
	v, err := s.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func pencilKinds(items []Op) string {
	var out []string
	for _, it := range items {
		out = append(out, fmt.Sprintf("%s:%s", it["op"], pencilID(it)))
	}
	return strings.Join(out, " ")
}

func put(e Element) Op { return Op{"op": "put", "element": e} }

func TestPencilKeepsTheUsersBoard(t *testing.T) {
	store, _ := newTestBrain(t)
	board := drawnBoard(t, store, "çizim")
	putAll(t, store, board, drawnPair("user")...)
	before := getBoard(t, store, board)

	box := Element{"id": "k", "type": "rect", "x": 0.0, "y": 500.0, "w": 140.0, "h": 60.0, "label": "Kasa"}
	link := Element{"id": "sk", "type": "arrow", "x": 0.0, "y": 0.0, "points": []any{[]any{0.0, 0.0}, []any{0.0, 0.0}}, "from": "s", "to": "k"}
	d := mustDraw(t, store, board, put(box), put(link),
		Op{"op": "update", "id": "s", "props": map[string]any{"x": 50.0}},
		Op{"op": "remove", "ids": []any{"a"}},
		put(Element{"id": "note", "type": "comment", "x": 0.0, "y": 0.0, "text": "olur mu?"}))
	v := getBoard(t, store, board)
	// the arrow of a moved box is not a suggestion of its own; Claude's note goes straight to the board
	if got := pencilKinds(v.Pencil); got != "update:s put:k put:sk remove:a" {
		t.Fatalf("pencil: %s", got)
	}
	if len(v.Elements) != len(before.Elements)+1 || num(v.Elements[indexOf(v.Elements, "s")], "x", 0) != 0 {
		t.Fatalf("the drawing must stay as it was: %v", v.Elements)
	}
	if indexOf(d.Elements, "a") >= 0 || num(d.Elements[indexOf(d.Elements, "s")], "x", 0) != 50 || !strings.Contains(d.Note, "2 new, 1 changed, 1 deleted") {
		t.Fatalf("claude works on the sketch: %s", d.Note)
	}
	if v.UserRev != before.UserRev {
		t.Fatal("a proposal is not a user edit")
	}

	// corrects its own suggestion: the layer does not pile up, a change taken back is dropped
	mustDraw(t, store, board, Op{"op": "update", "id": "k", "props": map[string]any{"label": "Para"}}, Op{"op": "update", "id": "s", "props": map[string]any{"x": 0.0}})
	v = getBoard(t, store, board)
	if got := pencilKinds(v.Pencil); got != "put:k put:sk remove:a" || str(v.Pencil[0]["element"].(Element), "label") != "Para" {
		t.Fatalf("redrawn: %s", got)
	}

	// if the user deletes the element the suggestion is dropped too
	if _, _, err := store.Apply(board, []Op{{"op": "remove", "ids": []any{"a"}}}, "c", ""); err != nil {
		t.Fatal(err)
	}
	if got := pencilKinds(getBoard(t, store, board).Pencil); got != "put:k put:sk" {
		t.Fatalf("pruned: %s", got)
	}
}

func TestPencilDecisions(t *testing.T) {
	t.Cleanup(func() { currentTuning.Store(nil) })
	store, brain := newTestBrain(t)
	board := drawnBoard(t, store, "çizim")
	look := func() string {
		out, err := readBoard(withViewer(context.Background(), "v"), store, store.hub, brain, getBoardIn{Board: board, Image: new(bool)}, false)
		if err != nil {
			t.Fatal(err)
		}
		return out.Text
	}
	one, two := Element{"id": "one", "type": "rect", "x": 0.0, "y": 100.0, "w": 100.0, "h": 50.0, "label": "Bir"}, Element{"id": "two", "type": "rect", "x": 200.0, "y": 100.0, "w": 100.0, "h": 50.0, "label": "İki"}
	mustDraw(t, store, board, put(one), put(two))
	if s := look(); !strings.Contains(s, "has not decided yet") || !strings.Contains(s, `+ one rect 0,100 100x50 "Bir"`) {
		t.Fatalf("claude must see what waits:\n%s", s)
	}
	if s := look(); !strings.Contains(s, "waiting unchanged (2 new)") || strings.Contains(s, "+ one") {
		t.Fatalf("the same list is not repeated:\n%s", s)
	}
	v := getBoard(t, store, board)
	items := v.Pencil

	// one accepted, the other thrown away
	time.Sleep(20 * time.Millisecond) // saat ilerlesin
	if _, err := store.Edit(board, []Op{put(items[0]["element"].(Element))}, "c", []string{"one", "two"}, nil); err != nil {
		t.Fatal(err)
	}
	after := getBoard(t, store, board)
	i := indexOf(after.Elements, "one")
	if i < 0 || str(after.Elements[i], "author") != "claude" || indexOf(after.Elements, "two") >= 0 || len(after.Pencil) != 0 {
		t.Fatalf("decided: %+v %+v", after.Elements, after.Pencil)
	}
	if after.UserRev != v.UserRev || !after.Updated.After(v.Updated) {
		t.Fatalf("accepting changes the board but needs no new picture: %d %d, %v %v", v.UserRev, after.UserRev, v.Updated, after.Updated)
	}
	if s := look(); !strings.Contains(s, "suggestions the user threw away") || !strings.Contains(s, `rect two "İki"`) || strings.Contains(s, `rect one "Bir" ·`) {
		t.Fatalf("claude must learn what was refused:\n%s", s)
	}

	// read back from the file
	f, err := parseBoard([]byte(formatBoard(store.boards[board])))
	if err != nil || len(f.Rejected) != 1 || f.Rejected[0].ID != "two" {
		t.Fatalf("%v %+v", err, f)
	}

	// Ctrl+Z: throwing away and accepting are undone
	if _, err := store.Edit(board, []Op{{"op": "remove", "ids": []any{"one"}}}, "c", nil, items); err != nil {
		t.Fatal(err)
	}
	back := getBoard(t, store, board)
	if got := pencilKinds(back.Pencil); got != "put:one put:two" || len(back.Rejected) != 0 || indexOf(back.Elements, "one") >= 0 {
		t.Fatalf("undone: %s %+v", got, back.Rejected)
	}
	f, err = parseBoard([]byte(formatBoard(store.boards[board])))
	if err != nil || pencilKinds(f.Pencil) != "put:one put:two" {
		t.Fatalf("%v %+v", err, f)
	}

	// Claude gives up; on a board the user did not draw, and with the setting off, it draws directly
	if mustDraw(t, store, board, Op{"op": "remove", "ids": []any{"one", "two"}}); len(getBoard(t, store, board).Pencil) != 0 {
		t.Fatal("claude can take its own proposal back")
	}
	own, _ := store.Create("demo", "", "claude'un")
	mustDraw(t, store, own.ID, put(one))
	off := defaultTuning()
	off.NoPencil = true
	setTuning(off)
	mustDraw(t, store, board, put(one))
	for _, id := range []string{own.ID, board} {
		if v := getBoard(t, store, id); indexOf(v.Elements, "one") < 0 || len(v.Pencil) != 0 {
			t.Fatalf("%s must be inked: %+v", id, v.Pencil)
		}
	}
}

// Random drawing + random operations of Claude: accepting all items gives exactly the state Claude wanted.
func TestPencilDiffIsExact(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 9))
	shape := func(id string) Element {
		e := Element{"id": id, "type": []string{"rect", "ellipse", "text"}[r.IntN(3)], "x": float64(r.IntN(900)), "y": float64(r.IntN(900)), "author": "user"}
		if e["type"] == "text" {
			e["text"] = "yazı " + id
		} else {
			e["w"], e["h"], e["label"] = float64(60+r.IntN(200)), float64(40+r.IntN(90)), id
		}
		return e
	}
	for round := range 400 {
		var ink []Element
		n := 2 + r.IntN(6)
		for i := range n {
			ink = append(ink, shape(fmt.Sprintf("u%d", i)))
		}
		pick := func() string { return fmt.Sprintf("u%d", r.IntN(n)) }
		arrow := func(id string) Element {
			return Element{"id": id, "type": "arrow", "x": 0.0, "y": 0.0, "points": []any{[]any{0.0, 0.0}, []any{50.0, 50.0}}, "from": pick(), "to": pick(), "elbow": r.IntN(2) == 0}
		}
		ink = append(ink, arrow("ua"), arrow("ub"))
		routeArrows(ink)
		ink, _, _, err := runOps(ink, nil, "")
		if err != nil {
			t.Fatal(err)
		}
		var ops []Op
		gone := map[string]bool{}
		for i := range 1 + r.IntN(6) {
			id := pick()
			switch r.IntN(5) {
			case 0:
				ops = append(ops, put(shape(fmt.Sprintf("c%d", i))))
			case 1:
				ops = append(ops, put(arrow(fmt.Sprintf("c%d", i))))
			case 2:
				ops, gone[id] = append(ops, Op{"op": "remove", "ids": []any{id}}), true
			case 3:
				if !gone[id] {
					ops = append(ops, Op{"op": "update", "id": id, "props": map[string]any{"x": float64(r.IntN(900)), "stroke": "#e03131"}})
				}
			case 4:
				ops = append(ops, Op{"op": "order", "ids": []any{fmt.Sprintf("c%d", max(0, i-1))}})
			}
		}
		want, _, _, err := runOps(ink, ops, "claude")
		if err != nil {
			t.Fatal(err)
		}
		routeArrows(want)
		got := withPencil(ink, pencilDiff(ink, want))
		if len(got) != len(want) {
			t.Fatalf("round %d: %d elements, want %d", round, len(got), len(want))
		}
		for i, e := range want {
			if j := indexOf(got, str(e, "id")); j != i || len(changedProps(got[j], e)) > 0 {
				t.Fatalf("round %d: %s at %d, want %d: %v\n%v\nops %v", round, e["id"], j, i, got[max(j, 0)], e, ops)
			}
		}
	}
}
