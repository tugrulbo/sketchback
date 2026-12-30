package main

import (
	"os"
	"testing"
)

func TestWorkspaceModesKeepProjectTabs(t *testing.T) {
	w := projectWindow(t)
	w.push("file:src/main.go")
	w.soon("the editor", func() bool { return w.u.area.active != nil && w.u.area.active.sheet != nil })
	a, tab := w.u.area, w.u.area.active
	w.push("workspace:canvas")
	if w.u.area != nil || w.u.workspaceMode() != "canvas" {
		t.Fatal("canvas mode still has developer panels")
	}
	w.push("workspace:develop")
	w.soon("developer mode", func() bool { return w.u.area != nil })
	if w.u.area != a || w.u.area.active != tab {
		t.Fatal("switching modes lost the open file")
	}
}

func TestWorkspaceSearchFiltersBoards(t *testing.T) {
	w := window(t)
	w.u.editor("workspace:search").SetText("not-a-board")
	for _, r := range w.u.sideRows() {
		if r.kind == "board" || r.kind == "project" {
			t.Fatal("unmatched board or project remains in search results")
		}
	}
	w.u.editor("workspace:search").SetText("")
	for _, r := range w.u.sideRows() {
		if r.kind == "board" {
			return
		}
	}
	t.Fatal("clearing the search did not restore boards")
}

func TestCompactTimelineKeepsEditorDraft(t *testing.T) {
	w := projectWindow(t)
	w.push("file:src/main.go")
	w.soon("the editor", func() bool { return w.u.area.active != nil && w.u.area.active.sheet != nil })
	w.push("pane:edit")
	tab := w.u.area.active
	draft := tab.draft
	w.scale = 1.4
	w.settle()
	if !w.u.timelineFolded() || w.u.paneWidth() <= 0 {
		t.Fatal("compact layout must show the editor and fold the timeline")
	}
	w.push("time:fold")
	if w.u.timelineFolded() || w.u.paneWidth() != 0 || w.u.area.active != tab || tab.draft != draft {
		t.Fatal("opening activity should preserve the editor draft")
	}
	w.push("time:fold")
	if !w.u.timelineFolded() || w.u.paneWidth() <= 0 || tab.draft != draft {
		t.Fatal("closing activity should restore the draft")
	}
}

func TestEmptyWorkspaceActions(t *testing.T) {
	w := window(t)
	w.u.setTool("select")
	w.settle()
	w.push("empty:shape")
	if w.u.tool != "rect" || w.has("empty:shape") {
		t.Fatal("quick start must select the rectangle tool and dismiss the prompt")
	}
	w.u.setTool("select")
	w.settle()
	w.push("empty:chat")
	if !w.has("chat:starter:0") {
		t.Fatal("missing starter prompts")
	}
	w.push("chat:starter:0")
	if w.u.editor("chat").Text() != tr("Explain my drawing") || w.u.chat.running {
		t.Fatal("starter must fill the composer, not send an AI request")
	}
}

func TestLookWorkspace(t *testing.T) {
	dir := os.Getenv("NATIVE_SHOTS")
	if dir == "" {
		t.Skip("NATIVE_SHOTS is not set")
	}
	w := projectWindow(t)
	shoot := w.camera(dir)
	w.push("workspace:canvas")
	w.u.fit()
	shoot("hybrid-canvas")
	w.push("workspace:develop")
	w.push("file:src/main.go")
	w.soon("the editor", func() bool { return w.u.area.active != nil && w.u.area.active.sheet != nil })
	shoot("hybrid-develop")
	w.scale = 1.4
	shoot("hybrid-develop-compact")
}

func TestLookHybridExtras(t *testing.T) {
	dir := os.Getenv("NATIVE_SHOTS")
	if dir == "" {
		t.Skip("NATIVE_SHOTS is not set")
	}
	w := brainWindow(t, box("a", 0, 300, 100, 50))
	w.f.Lock()
	card := func(id, label, stroke, fill string, x, y, width, height float64) obj {
		e := box(id, x, y, width, height)
		e["label"], e["stroke"], e["labelColor"], e["fill"], e["fillStyle"], e["roughness"], e["round"] = label, stroke, stroke, fill, "solid", 0, true
		return e
	}
	w.f.extra["GET /api/brain/scene"] = []any{
		obj{"id": "heading", "type": "text", "x": 0.0, "y": 0.0, "fontSize": 40.0, "text": "Beyin", "stroke": "#202333"},
		card("project", "Proje", "#7255d9", "#eee9fc", 0, 80, 300, 56),
		card("bb:b", "Tahta", "#7255d9", "#f6f4ff", 16, 160, 284, 46),
		obj{"id": "summary", "type": "text", "x": 20.0, "y": 216.0, "fontSize": 14.0, "text": "Stok", "stroke": "#202333"},
		card("bb:c", "Öteki", "#737887", "#f1f3f5", 16, 250, 284, 46),
		card("project-2", "Diğer", "#7255d9", "#eee9fc", 360, 80, 300, 56),
	}
	w.f.Unlock()
	w.push("workspace:brain")
	w.soon("the brain", func() bool { return w.u.brainScene != nil && !w.u.brainFit })
	w.camera(dir)("hybrid-brain")
	was := exampleBoard
	start := exampleWindow(t, cliSettings(true, true))
	start.u.fit()
	start.camera(dir)("hybrid-onboarding")
	exampleBoard = was
	empty := window(t)
	empty.u.setTool("select")
	empty.settle()
	shoot := empty.camera(dir)
	shoot("hybrid-empty")
	empty.push("empty:chat")
	shoot("hybrid-chat-empty")
}
