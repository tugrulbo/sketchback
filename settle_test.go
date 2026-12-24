package main

import (
	"strings"
	"testing"
)

func TestSettle(t *testing.T) {
	store, brain := newTestBrain(t)
	first, second := drawnBoard(t, store, "ilk"), drawnBoard(t, store, "ikinci")
	mustMap(t, brain, mapBoardIn{Board: first, Decisions: []string{"Satış hızlı", "Kasa tek"}, Recall: []recallIn{{Question: "Kasa neden tek?", Answer: "yer yok", About: "Kasa tek"}}})
	m := mustMap(t, brain, mapBoardIn{Board: second, Reading: []Reading{
		{Text: "Satış onaylı", Fit: "conflicts", Against: "Satış hızlı", AgainstBoard: first},
		{Text: "İki kasa", Fit: "conflicts", Against: "Kasa tek", AgainstBoard: first},
		{Text: "Mor", Fit: "conflicts", Against: "bir not", AgainstBoard: first}}})
	q := make([]string, 3)
	for i, r := range m.Reading {
		q[i] = conflictQuestion(r)
	}
	if err := brain.AddReplies(second, []Reply{{Question: q[0], Answer: "the new one holds; reason: iade çok"}, {Question: q[1], Answer: "keep the old one"},
		{Question: q[2], Answer: "the new one holds"}, {Answer: "serbest yazı"}}); err != nil {
		t.Fatal(err)
	}
	if rest, ok := brain.Settle(second); rest != 2 || !ok {
		t.Fatalf("only the note conflict and the free text are for Claude: %d %v", rest, ok)
	}
	m, f := brain.data.Boards[second], brain.data.Boards[first]
	if len(m.Decisions) != 1 || m.Decisions[0] != "Satış onaylı" || len(m.openConflicts()) != 1 || len(m.Replies) != 2 {
		t.Fatalf("second: %+v", m)
	}
	if len(f.Decisions) != 1 || f.Decisions[0] != "Kasa tek" || len(f.Changes) != 1 || f.Changes[0].Why != "iade çok" {
		t.Fatalf("first: %+v", f)
	}

	if err := brain.AddReplies(first, []Reply{{Question: recallAsk + "Kasa neden tek?", Answer: notAnymore + "Üç kasa"}}); err != nil {
		t.Fatal(err)
	}
	if rest, ok := brain.Settle(first); rest != 0 || !ok || f == brain.data.Boards[first] {
		t.Fatalf("an updated decision needs no Claude: %d %v", rest, ok)
	}
	if f = brain.data.Boards[first]; len(f.Decisions) != 1 || f.Decisions[0] != "Üç kasa" || len(f.Replies) != 0 {
		t.Fatalf("first: %+v", f)
	}
}

func TestMapKeepsWhatIsNotMentioned(t *testing.T) {
	store, brain := newTestBrain(t)
	id := drawnBoard(t, store, "stok")
	if _, err := mapCurrent(t, brain, mapBoardIn{Board: id}); err == nil {
		t.Fatal("the first map needs a summary")
	}
	mustMap(t, brain, mapBoardIn{Board: id, Summary: "ilk özet", Concepts: []string{"stok"}, Open: []string{"raf kaç cm?", "renk?"}, Links: links("stok → besler → satış"),
		Reading: []Reading{{Text: "kutu", Elements: []string{"a"}}}})
	if err := confirmCurrent(brain, id); err != nil {
		t.Fatal(err)
	}
	if _, err := mapCurrent(t, brain, mapBoardIn{Board: id, Links: links("satış → azaltır → stok"), Remove: []string{"Renk?", "stok -> besler -> satış"}}); err != nil {
		t.Fatal(err)
	}
	m := brain.data.Boards[id]
	if m.Summary != "ilk özet" || len(m.Concepts) != 1 || len(m.Open) != 1 || len(m.Links) != 1 || m.Links[0].Verb != "azaltır" || len(m.Reading) != 1 || m.Confirmed { // a new link asks for confirmation again
		t.Fatalf("%+v", m)
	}
	if _, err := mapCurrent(t, brain, mapBoardIn{Board: id, Decisions: []string{"Raf 40 cm"}}); err != nil || brain.data.Boards[id].Confirmed {
		t.Fatalf("a new decision must be confirmed again: %v", err)
	}
}

func TestListing(t *testing.T) {
	listed.forget("v")
	v := BoardView{Elements: []Element{
		{"id": "a", "type": "rect", "x": 10.4, "y": 20.0, "w": 100.0, "h": 50.0, "label": "stok", "author": "claude", "roughness": 0.0, "seed": 4.0},
		{"id": "b", "type": "ellipse", "x": 300.0, "y": 20.0, "w": 100.0, "h": 50.0, "author": "user", "strokeWidth": 4.0},
		{"id": "ab", "type": "arrow", "x": 110.0, "y": 45.0, "points": []any{[]any{0.0, 0.0}, []any{190.0, 0.0}}, "from": "a", "to": "b", "label": "besler", "author": "claude"},
		{"id": "n", "type": "text", "x": 5.0, "y": 5.0, "w": 10.0, "h": 10.0, "text": "iki\nsatır", "author": "claude"},
	}}
	v.ID = "board"
	list := func(full bool) string {
		var sb strings.Builder
		listElements(&sb, "v", v, nil, full)
		return sb.String()
	}
	got := list(false)
	for _, want := range []string{"a rect 10,20 100x50 \"stok\"\n", "b ellipse 300,20 100x50 strokeWidth=4 by=user\n", "ab arrow a->b \"besler\"\n", "n text 5,5 10x10 \"iki\\nsatır\"\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	v.Elements[3]["w"] = 44.0 // the size measured by the window is not a change
	if got = list(false); !strings.Contains(got, "(no changes)") {
		t.Errorf("unchanged board:\n%s", got)
	}
	v.Elements[1]["x"] = 350.0
	v.Elements = v.Elements[:3]
	if got = list(false); !strings.Contains(got, "b ellipse 350,20") || strings.Contains(got, "a rect") || !strings.Contains(got, "deleted: n") {
		t.Errorf("changes only:\n%s", got)
	}
	if got = list(true); !strings.Contains(got, `"id":"a"`) || !strings.Contains(got, `"id":"ab"`) {
		t.Errorf("full:\n%s", got)
	}
	listed.forget("v")
	if got = list(false); !strings.Contains(got, "a rect") {
		t.Errorf("a new viewer sees everything:\n%s", got)
	}
	for i := range maxListed + 5 {
		listed.swap("v", string(rune('A'+i)), nil)
	}
	if len(listed.m) > maxListed || len(listed.m) != len(listed.order) {
		t.Errorf("tracker must stay bounded: %d %d", len(listed.m), len(listed.order))
	}
	listed.forget("v")
}

func TestUsageCost(t *testing.T) {
	if c := usageCost("claude-opus-5-5", 1e6, 1e6, 1e6, 1e6); c != 4+0.20+5+20 {
		t.Errorf("opus: %v", c)
	}
	if a, b := usageCost("claude-haiku-5-5", 1000, 0, 0, 0), usageCost("claude-haiku-5-5", 0, 200_000, 0, 1000); a != 0.0001 || b != 0.0125 {
		t.Errorf("haiku: %v %v", a, b)
	}
}
