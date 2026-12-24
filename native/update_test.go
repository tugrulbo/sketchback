package main

import (
	"strings"
	"testing"
)

func updateWindow(t *testing.T, v obj) *testWindow {
	t.Helper()
	w := window(t, box("a", 600, 300, 100, 50))
	w.f.Lock()
	w.f.extra = obj{"GET /api/update": v, "POST /api/update": obj{}}
	w.f.Unlock()
	w.u.loadUpdate()
	w.settle()
	return w
}

func TestNewVersionShowsInTheSidebar(t *testing.T) {
	w := updateWindow(t, obj{"version": "v1.0.0"})
	if w.has("side:update") {
		t.Fatal("news without a new version")
	}
	w.u.happened(serverEvent{Type: "update", Update: &updateInfo{Version: "v1.0.0", Latest: "v1.1.0"}})
	w.settle()
	if !w.has("side:update") {
		t.Fatal("the new version is not shown")
	}
	if w.has("update:run") {
		t.Error("the card opened by itself")
	}
	w.push("side:update")
	w.push("update:run")
	w.soon("the update", func() bool { return strings.Contains(w.f.said(), "POST /api/update") })
	w.u.happened(serverEvent{Type: "update", Update: &updateInfo{Version: "v1.0.0", Latest: "v1.1.0", State: "loading"}})
	w.settle()
	if w.has("update:run") {
		t.Error("it can be pressed twice")
	}
	w.u.happened(serverEvent{Type: "update", Update: &updateInfo{Version: "v1.0.0", Latest: "v1.1.0", State: "failed", Note: "no network"}})
	w.settle()
	if !w.has("update:run") {
		t.Error("no second try after a failure")
	}
	w.push("update:close")
	if w.has("update:run") || !w.has("side:update") {
		t.Error("closing the card must leave the row")
	}
}

func TestVersionInSettings(t *testing.T) {
	for v, want := range map[string]string{"v1.0.0": "Version 1.0.0", "": "Built by hand: it does not look for new versions"} {
		if got := (&updateInfo{Version: v}).line(); got != want {
			t.Errorf("%q: %q", v, got)
		}
	}
}

// The strip that says what Claude does lies above the cards on the left, not on them.
func TestStripLeavesTheLeftCardsFree(t *testing.T) {
	w := updateWindow(t, obj{"version": "v1.0.0", "latest": "v1.1.0"})
	w.u.openChat(true)
	w.push("side:update")
	w.f.Lock()
	w.f.work = []any{obj{"board": "b", "title": "Tahta", "step": "s", "permissions": []any{obj{"id": "p1", "tool": "wants to edit a file", "detail": "a_very_long_name_of_a_file_in_the_project.go"}}}}
	w.f.Unlock()
	w.u.loadWork(true)
	w.settle()
	w.push("update:close") // fails when the strip covers it
}
