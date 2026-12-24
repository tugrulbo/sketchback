package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestApprovalGate(t *testing.T) {
	defer func(w time.Duration) { gateWait = w }(gateWait)
	gateWait = 300 * time.Millisecond
	store, brain := newTestBrain(t)
	board := drawnBoard(t, store, "plan")
	ctx := context.Background()
	ask := func(q string) string {
		t.Helper()
		out, err := askApproval(ctx, store, store.hub, brain, approvalIn{Board: board, Question: q, Elements: []string{"nope"}})
		if err != nil {
			t.Fatal(err)
		}
		return out.Text
	}
	if _, err := askApproval(ctx, store, store.hub, brain, approvalIn{Board: board}); err == nil {
		t.Fatal("must not wait without a window")
	}
	c := &Client{Board: board, ch: make(chan []byte, 256)}
	store.hub.clients[c] = struct{}{}

	if text := ask("Başlayayım mı?"); !strings.Contains(text, "no answer yet") {
		t.Fatal(text)
	}
	g := pendingGate(board)
	if g == nil || g.Question != "Başlayayım mı?" || len(g.Elements) != 0 {
		t.Fatalf("gate %+v", g)
	}
	api := &API{store: store, hub: store.hub, brain: brain}
	answer := func(id, ans, note string) int {
		r := httptest.NewRequest("POST", "/api/boards/"+board+"/gate", strings.NewReader(`{"id":"`+id+`","answer":"`+ans+`","note":"`+note+`"}`))
		r.SetPathValue("id", board)
		w := httptest.NewRecorder()
		api.answerGate(w, r)
		return w.Code
	}
	if answer("wrong", "approve", "") != http.StatusConflict || answer(g.ID, "maybe", "") != http.StatusConflict {
		t.Fatal("a wrong answer was accepted")
	}
	// the same question is the same gate; a correction comes back with the board
	go func() {
		time.Sleep(100 * time.Millisecond)
		answer(g.ID, "revise", "önce testler")
	}()
	gateWait = 5 * time.Second
	if text := ask("Başlayayım mı?"); !strings.Contains(text, "asked for a correction") || !strings.Contains(text, "önce testler") || !strings.Contains(text, "board: "+board) {
		t.Fatal(text)
	}
	if pendingGate(board) != nil {
		t.Fatal("the answered gate stayed open")
	}
	go func() {
		time.Sleep(100 * time.Millisecond)
		answer(pendingGate(board).ID, "approve", "")
	}()
	if text := ask("Şimdi?"); !strings.Contains(text, "approved the plan") || !strings.Contains(text, "status") {
		t.Fatal(text)
	}
	kinds := ""
	for _, s := range store.signals.newest() {
		kinds += s.Kind + " "
	}
	if !strings.Contains(kinds, "plan_ok") || !strings.Contains(kinds, "plan_fix") {
		t.Fatal(kinds)
	}
	sent := ""
	for len(c.ch) > 0 {
		sent += string(<-c.ch)
	}
	if !strings.Contains(sent, `"type":"gate"`) || !strings.Contains(sent, `"gate":null`) {
		t.Fatal(sent)
	}
}

// A design choice: options must be on the board, the card gets them, and "pick:<id>" comes back with its label.
func TestChoiceGate(t *testing.T) {
	defer func(w time.Duration) { gateWait = w }(gateWait)
	store, brain := newTestBrain(t)
	board := drawnBoard(t, store, "designs")
	if _, _, err := store.Apply(board, []Op{
		{"op": "put", "element": Element{"id": "opt-a", "type": "rect", "shape": "frame", "x": 0.0, "y": 0.0, "w": 300.0, "h": 200.0, "label": "A · Fazlı tahta"}},
		{"op": "put", "element": Element{"id": "opt-b", "type": "rect", "shape": "frame", "x": 400.0, "y": 0.0, "w": 300.0, "h": 200.0, "label": "B · Sağda panel"}},
	}, "c", ""); err != nil {
		t.Fatal(err)
	}
	c := &Client{Board: board, ch: make(chan []byte, 256)}
	store.hub.clients[c] = struct{}{}
	ctx := context.Background()
	opts := []choice{{ID: "opt-a", Label: "A · Fazlı tahta"}, {ID: "opt-b", Label: "B · Sağda panel"}}
	if _, err := askApproval(ctx, store, store.hub, brain, approvalIn{Board: board, Options: []choice{{ID: "opt-a"}, {ID: "missing"}}}); err == nil {
		t.Fatal("an option that is not on the board was accepted")
	}
	if _, err := askApproval(ctx, store, store.hub, brain, approvalIn{Board: board, Options: opts[:1]}); err == nil {
		t.Fatal("a single option was accepted")
	}
	gateWait = 5 * time.Second
	go func() {
		time.Sleep(100 * time.Millisecond)
		g := pendingGate(board)
		if g == nil || g.Question != "Hangisi?" || len(g.Options) != 2 {
			t.Errorf("gate %+v", g)
			return
		}
		if _, err := answerGate(board, g.ID, "pick:nope", ""); err == nil {
			t.Error("an unknown option was picked")
		}
		if _, err := answerGate(board, g.ID, "pick:opt-b", "A'nın zaman şeridiyle"); err != nil {
			t.Error(err)
		}
	}()
	out, err := askApproval(ctx, store, store.hub, brain, approvalIn{Board: board, Options: opts})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Text, "the user picked: B · Sağda panel (opt-b)") || !strings.Contains(out.Text, "A'nın zaman şeridiyle") {
		t.Fatal(out.Text)
	}
	if pendingGate(board) != nil {
		t.Fatal("the answered choice stayed open")
	}
}
