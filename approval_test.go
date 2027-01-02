package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// waits: does the map wait in the row of the Review card?
func waits(t *testing.T, b *Brain, board string) bool {
	t.Helper()
	return boardIn2(t, b, board).Approvable
}

// A map joins the row only when "correct" is the one answer it still needs; the number on the card counts the same maps.
func TestMapsThatWaitForApproval(t *testing.T) {
	store, brain := newTestBrain(t)
	board := drawnBoard(t, store, "Stok")
	if waits(t, brain, board) {
		t.Fatal("a board without a map has nothing to approve")
	}
	mustMap(t, brain, mapBoardIn{Board: board, Decisions: []string{"stok tek yerde"}})
	count := func() int { return cardBadges(brain.View(), time.Now())["review"].Count }
	if !waits(t, brain, board) || count() != 1 {
		t.Fatalf("a fresh map waits: %v, badge %d", waits(t, brain, board), count())
	}
	fresh := *brain.data.Boards[board]
	for name, change := range map[string]func(m *BoardMap){
		"confirmed":                   func(m *BoardMap) { m.Confirmed = true },
		"older than the drawing":      func(m *BoardMap) { m.SourceVersion = "another" },
		"answers not worked in":       func(m *BoardMap) { m.Replies = []Reply{{Answer: "hayır"}} },
		"contradiction":               func(m *BoardMap) { m.Reading = []Reading{{Text: "a", Fit: fitConflicts, Against: "b"}} },
		"not sure":                    func(m *BoardMap) { m.Unsure = []string{"bu ok nereye?"} },
		"asks which comes first":      func(m *BoardMap) { m.Order = []OrderQuestion{{Things: []string{"a", "b"}}} },
		"another mapping was ordered": func(*BoardMap) { brain.data.Requests = map[string]time.Time{board: time.Now()} },
		"archived":                    func(*BoardMap) { brain.data.Archived = map[string]time.Time{board: time.Now()} },
	} {
		m := fresh
		brain.data.Boards[board] = &m
		change(&m)
		if waits(t, brain, board) || count() != 0 {
			t.Errorf("%s: the map must not wait for approval", name)
		}
		brain.data.Requests, brain.data.Archived = nil, nil
	}
	if approvable(BrainBoard{BoardInfo: BoardInfo{ID: exampleBoard}, Map: &fresh}) {
		t.Error("the example board is not the user's knowledge")
	}
}

// Taking an approval back undoes that approval only: links confirmed earlier stay, and a slip is not a reaction.
func TestApprovalTakenBack(t *testing.T) {
	store, brain := newTestBrain(t)
	board := drawnBoard(t, store, "Stok")
	m := mustMap(t, brain, mapBoardIn{Board: board, Links: []linkIn{{From: "stok", Verb: "besler", To: "satış"}, {From: "satış", Verb: "doğurur", To: "fatura"}}})
	earlier := time.Now().Add(-time.Hour)
	m.Links[0].Confirmed = &earlier
	api := &API{store: store, brain: brain}
	send := func(h http.HandlerFunc, body any) (int, time.Time) {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(jsonBytes(body))))
		r.SetPathValue("id", board)
		w := httptest.NewRecorder()
		h(w, r)
		var out struct{ Confirmed time.Time }
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out.Confirmed
	}
	code, at := send(api.confirmMap, map[string]any{"mapped": m.Mapped})
	if code != http.StatusOK || at.IsZero() || !brain.data.Boards[board].Confirmed || len(store.signals.newest()) != 1 {
		t.Fatalf("approval: %d %v", code, at)
	}
	if code, _ := send(api.unconfirmMap, map[string]any{"mapped": m.Mapped.Add(time.Second), "confirmed": at}); code != http.StatusConflict {
		t.Fatalf("an approval of another map was taken back: %d", code)
	}
	if code, _ := send(api.unconfirmMap, map[string]any{"mapped": m.Mapped, "confirmed": at}); code != http.StatusNoContent {
		t.Fatalf("taking back: %d", code)
	}
	now := brain.data.Boards[board]
	if now.Confirmed || now.Links[0].Confirmed == nil || now.Links[1].Confirmed != nil {
		t.Fatalf("only this approval must be undone: %+v", now)
	}
	if len(store.signals.newest()) != 0 {
		t.Fatal("a slip was kept as a reaction of the user")
	}
	if !waits(t, brain, board) {
		t.Fatal("the map must wait again")
	}
	if err := brain.UnconfirmMap("none", m.Mapped, at); err == nil || errors.Is(err, ErrStaleMap) {
		t.Fatalf("board without a map: %v", err)
	}
}

// Maps from before source_version: when the program starts, one whose drawing did not change after it can be approved again.
func TestOldMapsGetTheirVersion(t *testing.T) {
	store, brain := newTestBrain(t)
	same, later, known := drawnBoard(t, store, "Stok"), drawnBoard(t, store, "Satış"), drawnBoard(t, store, "Fatura")
	for _, id := range []string{same, later, known} {
		mustMap(t, brain, mapBoardIn{Board: id})
		agoDays(store, brain, id, 3)
	}
	brain.data.Boards[same].SourceVersion, brain.data.Boards[later].SourceVersion = "", ""
	brain.data.Boards[known].SourceVersion = "another"
	store.mu.Lock()
	store.boards[later].Updated = time.Now()
	store.mu.Unlock()
	brain.changedLocked()
	brain.Flush()

	again, err := NewBrain(store.dir, store, NewHub())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(again.Flush)
	if m := again.data.Boards[same]; again.Stale(same) || m.Confirmed || !waits(t, again, same) {
		t.Fatalf("unchanged drawing: the map must wait for approval, not be approved: %+v", m)
	}
	if !again.Stale(later) || again.data.Boards[later].SourceVersion != "" {
		t.Fatal("the drawing changed after the map: it must stay out of date")
	}
	if again.data.Boards[known].SourceVersion != "another" {
		t.Fatal("a map that knows its version was touched")
	}
	again.Flush()
	saved, err := os.ReadFile(again.path)
	if err != nil {
		t.Fatal(err)
	}
	var file brainFile
	if err := json.Unmarshal(saved, &file); err != nil || file.Boards[same].SourceVersion == "" {
		t.Fatalf("the version was not saved: %v", err)
	}
}
