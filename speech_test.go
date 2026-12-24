package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func say(t *testing.T, s *Store, board string, in speechIn) Speech {
	t.Helper()
	x, err := s.Speak(board, in)
	if err != nil {
		t.Fatal(err)
	}
	return *x
}

func draws(t *testing.T, s *Store, board string, ops ...Op) {
	t.Helper()
	if _, err := s.Edit(board, ops, "c", nil, nil); err != nil {
		t.Fatal(err)
	}
}

func box(id string, x float64) Element {
	return Element{"id": id, "type": "rect", "x": x, "y": 100.0, "w": 100.0, "h": 50.0, "label": strings.ToUpper(id)}
}

func TestSpeechKnowsWhatThisIs(t *testing.T) {
	store, _ := newTestBrain(t)
	board := drawnBoard(t, store, "stok")
	draws(t, store, board, put(box("old", 0)), put(box("sale", 300)), put(Element{"id": "arr", "type": "arrow", "x": 0.0, "y": 0.0, "points": []any{[]any{0.0, 0.0}, []any{1.0, 1.0}}, "from": "old", "to": "sale"}))
	store.talk.with(board, func(s *talkState) { // these had been drawn long before
		for i := range s.touches {
			s.touches[i].at = time.Now().Add(-20 * time.Second)
		}
	})

	draws(t, store, board, put(box("stock", 600)))
	x := say(t, store, board, speechIn{Text: "  bu   stok ", Ms: 2000, Pointed: []string{"sale", "stock", "nope"}})
	if x.Text != "bu stok" || !slices.Equal(x.Elements, []string{"stock"}) || !slices.Equal(x.Pointed, []string{"sale"}) {
		t.Fatalf("%+v", x)
	}

	// an arrow following a moved box is not "this"
	store.talk.boards[board].touches = nil
	moved := box("old", 50)
	draws(t, store, board, put(moved), put(Element{"id": "arr", "type": "arrow", "x": 9.0, "y": 0.0, "points": []any{[]any{0.0, 0.0}, []any{1.0, 1.0}}, "from": "old", "to": "sale"}))
	if x := say(t, store, board, speechIn{Text: "bunu buraya aldım", Ms: 500}); !slices.Equal(x.Elements, []string{"old"}) {
		t.Fatalf("%+v", x)
	}

	// a drawing finished after the words is tied too, the next one is not
	store.talk.boards[board].touches = nil
	say(t, store, board, speechIn{Text: "şuraya kasa", Ms: 500})
	draws(t, store, board, put(box("till", 900)))
	draws(t, store, board, put(box("other", 1200)))
	v := getBoard(t, store, board)
	if last := v.Speech[len(v.Speech)-1]; !slices.Equal(last.Elements, []string{"till"}) {
		t.Fatalf("%+v", last)
	}

	// without drawing anything it means the selected element
	store.talk.boards[board].touches = nil
	store.SetSelection(board, []string{"sale"})
	if x := say(t, store, board, speechIn{Text: "bunu büyüt", Ms: 500}); !slices.Equal(x.Pointed, []string{"sale"}) || len(x.Elements) != 0 {
		t.Fatalf("%+v", x)
	}

	// written to the file, corrected, deleted
	f, err := parseBoard([]byte(formatBoard(store.boards[board])))
	if err != nil || len(f.Speech) != 4 {
		t.Fatal(err, len(f.Speech))
	}
	if y := say(t, store, board, speechIn{ID: x.ID, Text: "bu stok kutusu"}); y.Text != "bu stok kutusu" || len(y.Elements) != 1 {
		t.Fatalf("%+v", y)
	}
	if out, err := store.Speak(board, speechIn{ID: x.ID}); err != nil || out != nil || len(getBoard(t, store, board).Speech) != 3 {
		t.Fatal("not deleted", err)
	}
}

func TestSpeechReachesClaudeOnce(t *testing.T) {
	store, brain := newTestBrain(t)
	board := drawnBoard(t, store, "stok")
	draws(t, store, board, put(box("stock", 600)))
	say(t, store, board, speechIn{Text: "bu stok, satışı besliyor", Ms: 1000})
	look := func(viewer string) string {
		out, err := readBoard(withViewer(context.Background(), viewer), store, store.hub, brain, getBoardIn{Board: board, Image: new(bool)}, false)
		if err != nil {
			t.Fatal(err)
		}
		return out.Text
	}
	if text := look("one"); !strings.Contains(text, `- "bu stok, satışı besliyor" · drew meanwhile: `) || !strings.Contains(text, `stock "STOCK"`) {
		t.Fatal(text)
	}
	if strings.Contains(look("one"), "SPEECH") {
		t.Fatal("told twice")
	}
	time.Sleep(20 * time.Millisecond)
	say(t, store, board, speechIn{Text: "bir de kasa var", Ms: 1000})
	store.SpeechMapped(board, "one") // it has not heard the second one yet
	if text := look("two"); strings.Contains(text, "besliyor") || !strings.Contains(text, "kasa") {
		t.Fatal("mapped speech is in the map; the late one still waits:", text)
	}
}

func TestInstantSigns(t *testing.T) {
	store, brain := newTestBrain(t)
	old, board := drawnBoard(t, store, "eski"), drawnBoard(t, store, "yeni")
	mustMap(t, brain, mapBoardIn{Board: old, Summary: "x", Concepts: []string{"Stok", "kasa"}, Decisions: []string{"Stok her gece sayılır"}})
	got := brain.KnownIn(board, "Burada stok var, kasaya gidiyor.")
	if len(got) != 1 || got[0].Name != "Stok" || got[0].Boards != 1 || got[0].Decision != "Stok her gece sayılır" {
		t.Fatalf("%+v", got) // "kasaya": a short name matches only as a whole
	}
	if len(brain.KnownIn(old, "stok")) != 0 {
		t.Fatal("known only from this board")
	}
	for text, want := range map[string]bool{"Claude, bunu düzelt": true, "Klod ne dersin": true, "bu Claude kutusu": false} {
		if callsClaude(text) != want {
			t.Fatal(text)
		}
	}
}

func TestListen(t *testing.T) {
	defer func(a, b time.Duration) { listenQuiet, listenMax = a, b }(listenQuiet, listenMax)
	listenQuiet, listenMax = 300*time.Millisecond, 1500*time.Millisecond // leave some room on a busy machine
	store, brain := newTestBrain(t)
	board := drawnBoard(t, store, "stok")
	// every run has a viewer of its own: with -count the second run must not take over the "heard" record of the first
	ctx := withViewer(context.Background(), fmt.Sprintf("listener-%s-%d", t.Name(), time.Now().UnixNano()))
	hear := func(reply string) string {
		t.Helper()
		out, err := listen(ctx, store, store.hub, brain, listenIn{Board: board, Reply: reply})
		if err != nil {
			t.Fatal(err)
		}
		return out.Text
	}
	if _, err := listen(ctx, store, store.hub, brain, listenIn{Board: board}); err == nil {
		t.Fatal("nobody is looking at the board")
	}
	c := &Client{Board: board, ch: make(chan []byte, 256)}
	store.hub.clients[c] = struct{}{}

	// what was said before listening comes at once; the talk does not count as ended
	say(t, store, board, speechIn{Text: "önceden söylenmiş", Ms: 400})
	if text := hear(""); !strings.Contains(text, "önceden") || strings.Contains(text, "ended the talk") {
		t.Fatal(text)
	}

	if text := hear(""); text != "silent: call again" {
		t.Fatal(text)
	}
	go func() {
		time.Sleep(100 * time.Millisecond)
		_, _ = store.Speak(board, speechIn{Speaking: true})
		time.Sleep(450 * time.Millisecond) // do not interrupt
		_, _ = store.Speak(board, speechIn{Text: "bu stok", Ms: 400})
	}()
	listenMax = 5 * time.Second
	if text := hear("Anladım"); !strings.Contains(text, "bu stok") {
		t.Fatal(text)
	}
	sent := ""
	for len(c.ch) > 0 {
		sent += string(<-c.ch)
	}
	if !strings.Contains(sent, `"reply":"Anladım"`) || !strings.Contains(sent, `"listening":true`) {
		t.Fatal(sent)
	}

	listenQuiet = time.Minute // called by its name it does not wait for the pause
	go func() {
		time.Sleep(50 * time.Millisecond)
		_, _ = store.Speak(board, speechIn{Text: "Claude ne dersin", Ms: 400})
	}()
	if text := hear(""); !strings.Contains(text, "ne dersin") {
		t.Fatal(text)
	}
	_, _ = store.Speak(board, speechIn{End: true})
	if text := hear(""); !strings.Contains(text, "ended the talk") {
		t.Fatal(text)
	}
	listenMax = 250 * time.Millisecond
	hear("")
	hear("")
	if text := hear(""); !strings.Contains(text, "stop listening") {
		t.Fatal("third silence should stop the loop:", text)
	}
}
