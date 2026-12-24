package main

import (
	"strings"
	"testing"
)

func (w *testWindow) helperEvent(state, step string, steps int) {
	h := &helper{ID: "t2", Kind: "builder", Model: "sonnet", Task: "Write the screen", Box: "a", State: state, Step: step, Steps: steps}
	w.u.happened(serverEvent{Type: "chat", Board: "b", Kind: "helper", Text: "Builder · " + step, Helper: h})
	w.settle()
}

func TestHelperIsOneRow(t *testing.T) {
	w := window(t, box("a", 2000, 2000, 100, 50))
	w.f.chat = map[string]any{"display": []any{}, "running": true}
	w.u.loadClaude("b")
	w.push("chat:open")
	w.helperEvent("run", "", 0)
	w.helperEvent("run", "✎ stock.go +3 −1", 1)
	w.helperEvent("run", "▶ go test ./...", 2)
	if n := len(w.u.chat.entries); n != 1 {
		t.Fatalf("%d rows for one helper: %+v", n, w.u.chat.entries)
	}
	if h := w.u.chat.entries[0].Helper; h == nil || h.Steps != 2 || h.Step != "▶ go test ./..." {
		t.Errorf("the row does not follow the helper: %+v", h)
	}
	if len(w.u.work) != 1 || !strings.Contains(w.u.work[0].Step, "go test") {
		t.Errorf("the strip does not say what is done: %+v", w.u.work)
	}
	before := w.u.view
	w.push("helper:t2")
	if w.u.view == before {
		t.Error("pressing the row does not show its box")
	}
}

func TestHelpersComeBackAfterReload(t *testing.T) {
	w := window(t, box("a", 100, 100, 100, 50))
	h := obj{"id": "t2", "kind": "builder", "model": "sonnet", "task": "Write the screen", "state": "ok", "steps": 7}
	w.f.chat = map[string]any{"display": []any{obj{"role": "tool", "text": "ran a helper", "helper": h}}, "running": false}
	w.u.loadClaude("b")
	if n := len(w.u.chat.entries); n != 1 || w.u.chat.entries[0].Helper == nil || w.u.chat.entries[0].Helper.State != "ok" {
		t.Fatalf("after opening the board again: %+v", w.u.chat.entries)
	}
}

func TestPermissionNamesTheHelper(t *testing.T) {
	w := window(t, box("a", 100, 100, 100, 50))
	w.f.chat = map[string]any{"display": []any{}, "running": true}
	w.u.loadClaude("b")
	w.u.happened(serverEvent{Type: "chat", Board: "b", Kind: "permission", ID: "p1", Tool: "wants to run a command", Text: "go test", Who: "Builder · Write the screen"})
	if p := w.u.chat.perms; len(p) != 1 || p[0].Helper != "Builder · Write the screen" {
		t.Errorf("the card does not say who asks: %+v", p)
	}
}

// The box of a helper's part is selected: the timeline shows the steps of that helper only.
func TestTimelineOfOneHelper(t *testing.T) {
	w := projectWindow(t)
	a := w.u.area
	all := len(a.rows)
	a.events[2].Helper, a.events[2].Kind = "other", "read" // its reading shows too
	w.u.sel = map[string]bool{"other": true}
	w.settle()
	var got []int
	for _, r := range a.rows {
		if r.moment >= 0 {
			got = append(got, r.moment)
		}
	}
	if len(got) != 1 || got[0] != 2 {
		t.Errorf("shown: %v", got)
	}
	w.u.sel = map[string]bool{"a": true} // a box no helper worked on
	w.settle()
	if len(a.rows) != all && len(a.rows) != all-1 {
		t.Errorf("%d rows, there were %d", len(a.rows), all)
	}
}
