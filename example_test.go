package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"
)

func emptyStore(t *testing.T) (*Store, *Brain) {
	t.Helper()
	dir, hub := t.TempDir(), NewHub()
	store, err := NewStore(dir, hub)
	if err != nil {
		t.Fatal(err)
	}
	brain, err := NewBrain(dir, store, hub)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Flush(); brain.Flush() })
	return store, brain
}

func TestNewUserStartsWithAnExample(t *testing.T) {
	store, _ := emptyStore(t)
	startExample(store)
	v := getBoard(t, store, exampleBoard)
	if len(v.Elements) == 0 || slices.ContainsFunc(v.Elements, func(e Element) bool { return str(e, "author") == "claude" }) {
		t.Fatalf("the drawing must look like the user's own: %v", v.Elements)
	}
	if got := pencilKinds(v.Pencil); got != "put:stock put:reserves put:another put:none-left" {
		t.Errorf("suggestions of Claude: %s", got)
	}
	if v.Tour == nil {
		t.Fatal("no walkthrough")
	}
	for _, s := range v.Tour.Steps {
		if len(existing(v.Elements, s.Elements)) != len(s.Elements) {
			t.Errorf("step %q shows elements that are not there: %v", s.Text, s.Elements)
		}
		if runes(s.Text) > maxTourText {
			t.Errorf("step %q is too long", s.Text)
		}
	}
}

func TestExampleOnlyWithoutProjects(t *testing.T) {
	store, _ := newTestBrain(t)
	startExample(store)
	if _, err := store.Get(exampleBoard); err == nil {
		t.Error("somebody who has projects got the example")
	}
}

func TestExampleTeachesNothing(t *testing.T) {
	store, brain := emptyStore(t)
	startExample(store)
	v := getBoard(t, store, exampleBoard)
	if _, err := store.Edit(exampleBoard, []Op{put(v.Pencil[0]["element"].(Element))}, "c", []string{"stock"}, nil); err != nil {
		t.Fatal(err)
	}
	if len(getBoard(t, store, exampleBoard).Pencil) != 3 {
		t.Fatal("the suggestion was not decided")
	}
	if list := store.signals.newest(); len(list) != 0 {
		t.Errorf("a reaction to the example became a signal: %+v", list)
	}

	brain.mu.Lock()
	brain.data.Boards[exampleBoard] = &BoardMap{Summary: "web shop", Mapped: time.Now()}
	brain.mu.Unlock()
	if err := brain.Archive(exampleBoard, true); err != nil {
		t.Fatal(err)
	}
	brain.mu.Lock()
	defer brain.mu.Unlock()
	if brain.data.Boards[exampleBoard] != nil {
		t.Error("what was read from the example stays in the brain")
	}
}

// The user installs Claude Code while the window is open and presses "Look again".
func TestLookAgainForClaude(t *testing.T) {
	bin := t.TempDir()
	for _, name := range []string{"USERPROFILE", "HOME", "LOCALAPPDATA", "APPDATA"} {
		t.Setenv(name, t.TempDir())
	}
	t.Setenv("PATH", bin)
	t.Cleanup(refreshCLI)
	refreshCLI()
	api := &API{agent: &Agent{}}
	found := func(path string) bool {
		api.getSettings(httptest.NewRecorder(), httptest.NewRequest("GET", path, nil))
		return cliInfo().Found
	}
	if found("/api/settings") {
		t.Fatal("Claude Code is found where there is none")
	}
	name, body := "claude", "#!/bin/sh\nexit 1\n"
	if runtime.GOOS == "windows" {
		name, body = "claude.cmd", "@exit /b 1\r\n"
	}
	if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	if !found("/api/settings?check=1") {
		t.Error("the new Claude Code was not noticed")
	}
}
