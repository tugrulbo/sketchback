package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSaveRequiresDiskWrite(t *testing.T) {
	store, err := NewStore(t.TempDir(), NewHub())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateProject("demo", "Demo"); err != nil {
		t.Fatal(err)
	}
	board, err := store.Create("demo", "drawing", "Drawing")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(store.dir, "projects", "demo", "drawing.json")
	if err := os.Mkdir(path+".tmp", 0o700); err != nil {
		t.Fatal(err)
	}
	client := &Client{Board: board.ID, ch: make(chan []byte, 4)}
	store.hub.clients[client] = struct{}{}
	api := &API{store: store}
	post := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/boards/drawing/ops", strings.NewReader(
			`{"client":"window","ops":[{"op":"put","element":{"id":"stroke","type":"pen","x":1,"y":1,"points":[[0,0],[4,4]]}}]}`))
		r.SetPathValue("id", board.ID)
		w := httptest.NewRecorder()
		api.ops(w, r)
		return w
	}
	if w := post(); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("failed write returned %d: %s", w.Code, w.Body)
	}
	v, err := store.Get(board.ID)
	if err != nil || v.Rev != board.Rev || len(v.Elements) != 0 || len(client.ch) != 0 {
		t.Fatalf("failed edit was visible: %+v, %v", v, err)
	}
	if err := os.Remove(path + ".tmp"); err != nil {
		t.Fatal(err)
	}
	w := post()
	if w.Code != http.StatusOK {
		t.Fatalf("retry returned %d: %s", w.Code, w.Body)
	}
	var result struct{ Rev int64 }
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || result.Rev != board.Rev+1 {
		t.Fatalf("retry did not commit exactly one revision: %+v, %v", result, err)
	}
	reopened, err := NewStore(store.dir, NewHub())
	if err != nil {
		t.Fatal(err)
	}
	v, err = reopened.Get(board.ID)
	if err != nil || len(v.Elements) != 1 || str(v.Elements[0], "id") != "stroke" || len(client.ch) != 1 {
		t.Fatalf("successful retry was not saved and published: %+v, %v", v, err)
	}
}
