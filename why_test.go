package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Select and ask: for a box of Claude tied to code who drew it and on which request, tied arrow, commit of the code, definition, callers and
// callees; an uncommitted line; the message to Claude carries the question together with the evidence.
func TestWhy(t *testing.T) {
	store, dir := codeRepo(t)
	brain, err := NewBrain(store.dir, store, store.hub)
	if err != nil {
		t.Fatal(err)
	}
	// chat: the user's request, then Claude draws the box
	os.MkdirAll(filepath.Join(store.dir, "chats"), 0o755)
	chat, _ := json.Marshal(map[string]any{"display": []ChatEntry{{Role: "user", Text: "satın alma akışını çiz", Time: time.Now().Add(-time.Minute)}}})
	os.WriteFile(filepath.Join(store.dir, "chats", "shop.json"), chat, 0o644)

	box := []Op{{"op": "put", "element": map[string]any{"id": "buy-box", "type": "rect", "x": 0.0, "y": 0.0, "w": 200.0, "h": 60.0,
		"label": "Satın al", "author": "claude", "code": filepath.Join(dir, "items.go") + ":12"}}}
	if err := store.linkCode("shop", box); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Apply("shop", box, "test", "claude"); err != nil {
		t.Fatal(err)
	}
	user := []Op{
		{"op": "put", "element": map[string]any{"id": "cart", "type": "rect", "x": 300.0, "y": 0.0, "w": 100.0, "h": 60.0, "label": "Sepet"}},
		{"op": "put", "element": map[string]any{"id": "cart-buy", "type": "arrow", "x": 300.0, "y": 30.0, "points": []any{[]any{0.0, 0.0}, []any{-100.0, 0.0}}, "from": "cart", "to": "buy-box", "label": "öde"}},
	}
	if _, _, err := store.Apply("shop", user, "browser", "user"); err != nil {
		t.Fatal(err)
	}

	res, err := store.Why(brain, whyIn{Board: "shop", IDs: []string{"buy-box"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"“Satın al”", "Claude added it", "your request: satın alma akışını çiz", "← “Sepet” (öde)", "items.go:12",
		"first", "API.buy", "called by: POST /api/items/{id}/buy", "calls: DB.query"} {
		if !strings.Contains(res.Text, w) {
			t.Errorf("no %q in\n%s", w, res.Text)
		}
	}
	// an uncommitted line: close() was added after the commit
	res, err = store.Why(brain, whyIn{Board: "shop", File: "db.go", Lines: "8-9"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Text, "not committed yet") || !strings.Contains(res.Text, "DB.close") || res.Title != "db.go:8-9" {
		t.Errorf("db.go:\n%s", res.Text)
	}
	// without a selection an error; an element that is not on the board is named
	if _, err := store.Why(brain, whyIn{Board: "shop"}); err == nil {
		t.Error("empty selection must fail")
	}
	res, _ = store.Why(brain, whyIn{Board: "shop", IDs: []string{"gone"}})
	if !strings.Contains(res.Text, "not on the board") {
		t.Errorf("gone:\n%s", res.Text)
	}
	text, shown := askMessage("shop", "  bu ne?  ", whyResult{Title: "“Satın al”", Text: "SELECTION: x\n", Rows: []whyRow{{Kind: "what", ID: "buy-box"}}})
	if !strings.HasPrefix(text, "bu ne?\n\n[selection") || !strings.Contains(text, "SELECTION: x") || shown != "bu ne?\n↳ selection: “Satın al”" ||
		!strings.Contains(text, `add_comment(board:"shop", target:"buy-box")`) {
		t.Errorf("ask message:\n%s\n---\n%s", text, shown)
	}
}

// The user's note goes to Claude as a question / request; the answer is asked for as a note beside it, the chat shows only the note.
func TestNoteMessage(t *testing.T) {
	text, shown := noteMessage("trial", "n1", "  python hello world yaz  ")
	if !strings.HasPrefix(text, "python hello world yaz\n\n[note") || !strings.Contains(text, `add_comment(board:"trial", target:"n1")`) ||
		shown != "python hello world yaz\n↳ note on the board" {
		t.Fatalf("%q\n%q", text, shown)
	}
}
