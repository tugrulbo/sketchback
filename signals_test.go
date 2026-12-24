package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// signalText writes the records in short from old to new: accept[one] edit[one:label,x]
func signalText(s *signalBook) string {
	var out []string
	list := s.newest()
	for i := len(list) - 1; i >= 0; i-- {
		var items []string
		for _, it := range list[i].Items {
			t := it.ID
			for _, k := range []string{"label", "x", "stroke"} {
				if _, ok := it.To[k]; ok {
					t += "." + k
				}
			}
			items = append(items, t)
		}
		out = append(out, fmt.Sprintf("%s[%s]", list[i].Kind, strings.Join(items, " ")))
	}
	return strings.Join(out, " ")
}

func TestSignalsFollowTheUser(t *testing.T) {
	store, brain := newTestBrain(t)
	board := drawnBoard(t, store, "çizim")
	expect := func(step, want string) {
		t.Helper()
		if got := signalText(store.signals); got != want {
			t.Fatalf("%s: %s, want %s", step, got, want)
		}
	}
	edit := func(ops []Op, decided []string, restored []Op) {
		t.Helper()
		if _, err := store.Edit(board, ops, "c", decided, restored); err != nil {
			t.Fatal(err)
		}
	}
	update := func(id string, props map[string]any) []Op { return []Op{{"op": "update", "id": id, "props": props}} }
	box := func(id string, x float64) Element {
		return Element{"id": id, "type": "rect", "x": x, "y": 100.0, "w": 100.0, "h": 50.0, "label": id}
	}

	edit([]Op{put(box("mine", 600))}, nil, nil)
	edit(update("mine", map[string]any{"x": 700.0}), nil, nil)
	mustDraw(t, store, board, put(box("one", 0)), put(box("two", 200)), Op{"op": "update", "id": "mine", "props": map[string]any{"label": "Benim"}})
	expect("own drawing and waiting proposals are no signal", "")

	items := getBoard(t, store, board).Pencil
	mine := items[0]
	if pencilKinds(items) != "update:mine put:one put:two" {
		t.Fatal(pencilKinds(items))
	}
	edit([]Op{put(items[1]["element"].(Element))}, []string{"one"}, nil)
	edit(nil, []string{"mine"}, nil)
	expect("decided", "accept[one] reject[mine.label]")
	if it := store.signals.newest()[0].Items[0]; !it.Yours || it.From["label"] != "mine" || it.To["label"] != "Benim" || it.What != `rect "mine"` || it.Op != "update" {
		t.Fatalf("%+v", it)
	}
	edit(nil, nil, []Op{mine})
	expect("undone", "accept[one]")

	// corrections are joined, one taken back is dropped
	edit(update("one", map[string]any{"x": 40.0}), nil, nil)
	edit(update("one", map[string]any{"x": 80.0, "label": "Bir"}), nil, nil)
	expect("one session", "accept[one] edit[one.label.x]")
	if it := store.signals.newest()[0].Items[0]; it.From["x"] != 0.0 || it.To["x"] != 80.0 {
		t.Fatalf("first and last value: %+v", it)
	}
	edit(update("one", map[string]any{"x": 0.0}), nil, nil)
	expect("moved back", "accept[one] edit[one.label]")
	edit(update("one", map[string]any{"label": "one"}), nil, nil)
	expect("all undone", "accept[one]")
	edit(update("one", map[string]any{"seed": 5.0}), nil, nil)
	edit([]Op{{"op": "order", "ids": []any{"one"}}}, nil, nil)
	expect("not a correction", "accept[one]")

	// a suggestion waiting for a decision does not hide a correction of the same element
	mustDraw(t, store, board, Op{"op": "update", "id": "one", "props": map[string]any{"fill": "#ffffff"}})
	edit(update("one", map[string]any{"stroke": "#e03131"}), nil, nil)
	expect("edited under a proposal", "accept[one] edit[one.stroke]")

	gone := getBoard(t, store, board).Elements
	edit([]Op{{"op": "remove", "ids": []any{"one"}}}, nil, nil)
	expect("removed", "accept[one] remove[one]")
	edit([]Op{put(gone[indexOf(gone, "one")])}, nil, nil)
	expect("brought back", "accept[one]")

	// deleting Claude's note is not a correction
	mustDraw(t, store, board, put(Element{"id": "note", "type": "comment", "x": 0.0, "y": 0.0, "text": "olur mu?"}))
	edit([]Op{{"op": "remove", "id": "note"}}, nil, nil)
	expect("note", "accept[one]")

	// map card
	mustMap(t, brain, mapBoardIn{Board: board})
	if err := brain.AddReplies(board, []Reply{{Question: "★ ne demek?", Answer: "önemli"}, {Question: recallAsk + "x", Answer: "y"}}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := confirmCurrent(brain, board); err != nil {
			t.Fatal(err)
		}
	}
	expect("map card", "accept[one] reply[] confirm[]")

	// deleting all of them is one record; read back from the file, can be deleted one by one
	edit([]Op{{"op": "clear"}}, nil, nil)
	expect("cleared", "accept[one] reply[] confirm[] remove[one]")
	time.Sleep(500 * time.Millisecond)
	again := openSignals(store.dir)
	if signalText(again) != signalText(store.signals) {
		t.Fatalf("saved: %s", signalText(again))
	}
	if id := again.newest()[0].ID; !again.remove(id) || again.remove(id) || len(again.newest()) != 3 {
		t.Fatal("one signal can be deleted")
	}
	time.Sleep(400 * time.Millisecond) // finish writing before the folder is deleted
}

func TestSignalsStaySmall(t *testing.T) {
	s := openSignals(t.TempDir())
	var items []signalItem
	for i := range 80 {
		items = append(items, signalItem{ID: fmt.Sprint(i), What: "rect"})
	}
	for range maxSignals + 20 {
		s.add(signal{Kind: "accept", Items: items})
	}
	list := s.newest()
	if len(list) != maxSignals || len(list[0].Items) != maxSignalItems || list[0].More != 50 {
		t.Fatalf("%d signals, %d items, %d more", len(list), len(list[0].Items), list[0].More)
	}
	time.Sleep(500 * time.Millisecond)
}
