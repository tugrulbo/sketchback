package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTestBrain(t *testing.T) (*Store, *Brain) {
	t.Helper()
	dir := t.TempDir()
	hub := NewHub()
	store, err := NewStore(dir, hub)
	if err != nil {
		t.Fatal(err)
	}
	brain, err := NewBrain(dir, store, hub)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateProject("demo", "Demo"); err != nil {
		t.Fatal(err)
	}
	// Write delayed saves before TempDir is removed (cleanups run last-in first-out): otherwise a late
	// save lands while the folder is being deleted and cleanup fails with "directory is not empty".
	t.Cleanup(func() {
		store.Flush()
		brain.Flush()
	})
	return store, brain
}

func mapCurrent(t *testing.T, brain *Brain, in mapBoardIn) ([]Reply, error) {
	t.Helper()
	v, err := brain.store.Get(in.Board)
	if err != nil {
		t.Fatal(err)
	}
	in.SourceVersion = v.DrawingVersion
	return brain.MapBoard(in)
}

func confirmCurrent(brain *Brain, board string) error {
	_, err := brain.ConfirmMap(board, brain.data.Boards[board].Mapped)
	return err
}

func TestMappingLoop(t *testing.T) {
	store, brain := newTestBrain(t)
	info, err := store.Create("demo", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if info.Title != defaultBoardTitle || !strings.HasPrefix(info.ID, "untitled-board-") {
		t.Fatalf("unnamed board: %q %q", info.ID, info.Title)
	}
	if err := brain.RequestMap(info.ID); err == nil {
		t.Fatal("empty board must not be mappable")
	}
	if _, _, err := store.Apply(info.ID, []Op{{"op": "put", "element": Element{"id": "star", "type": "text", "x": 1.0, "y": 1.0, "text": "★ hızlı"}}}, "c", ""); err != nil {
		t.Fatal(err)
	}
	if err := brain.AddReplies(info.ID, []Reply{{Answer: "x"}}); err == nil {
		t.Fatal("replies need a map")
	}
	if err := brain.RequestMap(info.ID); err != nil {
		t.Fatal(err)
	}
	if got := brain.RequestedBoards(); len(got) != 1 || got[0] != info.ID {
		t.Fatalf("requested: %v", got)
	}

	v, err := store.Get(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	in := mapBoardIn{Board: info.ID, SourceVersion: v.DrawingVersion, Summary: "özet", Reading: []Reading{{Text: "yıldız", Elements: []string{"star", "missing"}}, {Text: " "}}, Unsure: []string{"★ önemli mi?"}}
	if _, err := brain.MapBoard(in); err != nil {
		t.Fatal(err)
	}
	m, _ := brain.BoardMapFor(info.ID, v.DrawingVersion)
	if len(brain.RequestedBoards()) != 0 || len(m.Reading) != 1 || len(m.Reading[0].Elements) != 1 {
		t.Fatalf("map: %+v, requested %v", m, brain.RequestedBoards())
	}

	if err := confirmCurrent(brain, info.ID); err != nil {
		t.Fatal(err)
	}
	reply := Reply{Question: "★ önemli mi?", Answer: "evet"}
	for range 2 { // the same answer is not added twice
		if err := brain.AddReplies(info.ID, []Reply{reply, {Answer: "  "}}); err != nil {
			t.Fatal(err)
		}
	}
	m, _ = brain.BoardMapFor(info.ID, v.DrawingVersion)
	if m.Confirmed || len(m.Replies) != 1 {
		t.Fatalf("a correction must reopen the map: %+v", m)
	}
	if c := brain.Context("demo", ""); !strings.Contains(c, "→ evet") {
		t.Fatalf("Claude must see the reply:\n%s", c)
	}
	old, err := brain.MapBoard(in)
	if err != nil || len(old) != 1 || old[0].Answer != "evet" {
		t.Fatalf("replaced replies must be handed back: %v %v", old, err)
	}
}

func TestMapUsesReadDrawingVersion(t *testing.T) {
	store, brain := newTestBrain(t)
	board := drawnBoard(t, store, "Stok")
	viewer := withViewer(context.Background(), "chat:"+board)
	bundle := mapBundle(viewer, store, store.hub, brain, board)
	_, rest, found := strings.Cut(bundle.Text, "source_version: ")
	if !found {
		t.Fatalf("map bundle did not identify its drawing: %s", bundle.Text)
	}
	readVersion, _, _ := strings.Cut(rest, "\n")
	in := mapBoardIn{Board: board, SourceVersion: readVersion, Summary: "Stok"}
	var runMap toolDef
	for _, tool := range boardTools(store, store.hub, brain) {
		if tool.Name == "map_board" {
			runMap = tool
		}
	}
	apply := func(text string) {
		t.Helper()
		if _, err := store.Edit(board, []Op{{"op": "update", "id": "a", "props": Element{"text": text}}}, "browser", nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := runMap.Run(viewer, jsonBytes(in)); err != nil {
		t.Fatal(err)
	}
	original, stale := brain.BoardMapFor(board, readVersion)
	if stale || original.SourceVersion != readVersion {
		t.Fatalf("map did not retain the actual read version: %+v", original)
	}
	api := &API{store: store, brain: brain}
	confirm := func(mapped time.Time) int {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/api/boards/"+board+"/map/confirm",
			strings.NewReader(string(jsonBytes(map[string]time.Time{"mapped": mapped}))))
		r.SetPathValue("id", board)
		w := httptest.NewRecorder()
		api.confirmMap(w, r)
		return w.Code
	}

	apply("Satış") // The drawing changes between Claude's reading and the writing of the map.
	in.Summary = "Eskimiş okuma"
	if _, err := runMap.Run(viewer, jsonBytes(in)); !errors.Is(err, ErrStaleMap) {
		t.Fatalf("old reading accepted after edit: %v", err)
	}
	if !brain.Stale(board) || confirm(original.Mapped) != http.StatusConflict {
		t.Fatal("drawing changed, but the old map could still be confirmed")
	}

	apply("Stok") // Even after an undo the first reading belongs to the earlier drawing version.
	v, err := store.Get(board)
	if err != nil {
		t.Fatal(err)
	}
	m, stale := brain.BoardMapFor(board, v.DrawingVersion)
	if !stale || m.Confirmed || m.Summary != original.Summary {
		t.Fatalf("stale write or confirmation changed the previous map: %+v", m)
	}
	in.SourceVersion, in.Summary = v.DrawingVersion, "Yeniden okunan stok"
	if _, err := runMap.Run(viewer, jsonBytes(in)); err != nil {
		t.Fatal(err)
	}
	fresh, stale := brain.BoardMapFor(board, v.DrawingVersion)
	if stale || confirm(original.Mapped) != http.StatusConflict || confirm(fresh.Mapped) != http.StatusOK {
		t.Fatal("only the current displayed map should be confirmable")
	}
}

func TestDrawingVersionSurvivesReload(t *testing.T) {
	store, brain := newTestBrain(t)
	board := drawnBoard(t, store, "Stok")
	m := mustMap(t, brain, mapBoardIn{Board: board})
	measure := []Op{{"op": "update", "id": "a", "props": Element{"w": 80.0, "h": 24.0, "fontSize": 24.0}}}
	if _, err := store.Edit(board, measure, "browser", nil, nil); err != nil {
		t.Fatal(err)
	}
	if brain.Stale(board) {
		t.Fatal("automatic text measurements made the map stale")
	}
	reload := func() BoardView {
		t.Helper()
		reopened, err := NewStore(store.dir, NewHub())
		if err != nil {
			t.Fatal(err)
		}
		view, err := reopened.Get(board)
		if err != nil {
			t.Fatal(err)
		}
		return view
	}
	if v := reload(); m.stale(v.DrawingVersion) {
		t.Fatal("same drawing loaded from disk no longer matches its map")
	}
	path := filepath.Join(store.dir, "projects", "demo", board+".json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(data), `"text":"Stok"`, `"text":"Satış"`, 1)
	if edited == string(data) {
		t.Fatal("test did not edit the drawing")
	}
	if err := os.WriteFile(path, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	if v := reload(); !m.stale(v.DrawingVersion) {
		t.Fatal("direct drawing edit kept the old version")
	}
}
