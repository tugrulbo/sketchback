package main

import (
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"gioui.org/io/pointer"
)

// center is the board point in the middle of the visible part of the board.
func (w *testWindow) center() pt {
	return pt{(float64(w.u.middle()) - w.u.view.x) / w.u.view.z, (float64(w.u.ceiling()+w.u.size.Y)/2 - w.u.view.y) / w.u.view.z}
}

// keepsPlace runs a change of the layout and checks that the zoom and the middle of the board stay.
func (w *testWindow) keepsPlace(what string, change func()) {
	w.Helper()
	before, zoom := w.center(), w.u.view.z
	change()
	w.settle()
	after := w.center()
	if w.u.view.z != zoom || math.Abs(after[0]-before[0]) > 1 || math.Abs(after[1]-before[1]) > 1 {
		w.Errorf("%s: zoom %v at %v became %v at %v", what, zoom, before, w.u.view.z, after)
	}
}

func TestSwitchingModesKeepsPlace(t *testing.T) {
	w := projectWindow(t)
	w.u.view = view{-900, -700, 3}
	w.settle()
	w.keepsPlace("develop to canvas", func() { w.push("workspace:canvas") })
	w.keepsPlace("canvas to develop", func() { w.push("workspace:develop") })
	for _, mode := range []string{"develop", "canvas"} {
		w.push("workspace:" + mode)
		w.settle()
		w.keepsPlace(mode+" to brain and back", func() {
			w.push("workspace:brain")
			w.settle()
			w.push("workspace:" + mode)
		})
	}
	w.keepsPlace("canvas to brain to develop", func() {
		w.push("workspace:brain")
		w.settle()
		w.push("workspace:develop")
	})
}

func TestFoldingTimelineKeepsPlace(t *testing.T) {
	w := projectWindow(t)
	w.u.view = view{-900, -700, 3}
	w.settle()
	w.keepsPlace("folding", func() { w.push("time:fold") })
	w.keepsPlace("unfolding", func() { w.push("time:fold") })
}

func TestBoardSearchKnowsTurkishLetters(t *testing.T) {
	w := window(t)
	for _, c := range []struct {
		title, query string
		found        bool
	}{
		{"Işık planı", "ışık", true}, {"ışık planı", "IŞIK", true}, {"İndirim", "indirim", true}, {"indirim", "İNDİRİM", true},
		{"SİPARİŞ", "sipariş", true}, {"Login", "LOGIN", true}, {"Işık planı", "sipariş", false},
	} {
		w.u.projects = []projectInfo{{ID: "p", Title: "-", Boards: []boardInfo{{ID: "x", Title: c.title}}}, {ID: "q", Title: c.title}}
		w.u.editor("workspace:search").SetText(c.query)
		board, project := false, false
		for _, r := range w.u.sideRows() {
			board = board || r.kind == "board" && r.id == "x"
			project = project || r.kind == "project" && r.id == "q"
		}
		if board != c.found || project != c.found {
			t.Errorf("%q in %q: board %v, project %v, want %v", c.query, c.title, board, project, c.found)
		}
	}
}

func TestBrainDetailsIgnoreCardsPassedOnTheWay(t *testing.T) {
	w := brainWindow(t, box("a", 0, 300, 100, 50))
	w.f.Lock()
	w.f.extra["GET /api/brain/scene"] = []any{box("bb:b", 16, 160, 284, 46), box("bb:c", 316, 160, 284, 46)}
	w.f.Unlock()
	w.push("workspace:brain")
	w.soon("the brain", func() bool { return w.u.brainScene != nil && !w.u.brainFit })
	over := func(id string) {
		for _, e := range w.u.brainEls {
			if e.ID == id {
				r := w.u.onScreen(e.bounds(w.u.measure))
				w.mouse(pointer.Move, float64(r.Min.X+5)-500, float64(r.Min.Y+5), 0)
			}
		}
	}
	rest := func() {
		w.now = w.now.Add(time.Second)
		w.settle()
	}
	over("bb:b")
	rest()
	over("bb:c")
	w.frame()
	w.mouse(pointer.Move, float64(w.u.size.X-20)-500, 400, 0)
	rest()
	if w.u.brainDetails != "b" {
		t.Errorf("passing over a card changed the details to %q", w.u.brainDetails)
	}
	over("bb:c")
	rest()
	if w.u.brainDetails != "c" {
		t.Errorf("resting on a card shows the details of %q", w.u.brainDetails)
	}
}

func TestProjectBarAgreesAboutTheConnection(t *testing.T) {
	w := projectWindow(t)
	w.u.work = nil
	w.u.settings = nil
	if got := w.u.claudeState(); got == tr("ready") {
		t.Errorf("before the settings are known: %q", got)
	}
	s := &settings{Ready: true, Provider: "cli"}
	w.u.settings = s
	if got := w.u.claudeState(); got == tr("ready") {
		t.Errorf("not signed in: %q", got)
	}
	s.CLI.LoggedIn = true
	if got := w.u.claudeState(); got != tr("ready") {
		t.Errorf("signed in: %q", got)
	}
	s.CLI.LoggedIn = false
	w.u.work = []*task{{Board: w.u.doc.id, Step: "main.go"}} // Claude Code may work here without the chat of the window
	if got := w.u.claudeState(); !strings.Contains(got, "main.go") {
		t.Errorf("while Claude works: %q", got)
	}
}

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

// far tells whether two buttons of these sizes (dp) around their middles leave each other free.
func (w *testWindow) far(a, b string, wide, high float32) bool {
	w.Helper()
	p, ok := w.where(a)
	q, yes := w.where(b)
	if !ok || !yes {
		w.Fatalf("no button %q or %q", a, b)
	}
	return max(p.X-q.X, q.X-p.X) >= wide*w.scale || max(p.Y-q.Y, q.Y-p.Y) >= high*w.scale
}

func TestDrawingToolsStayAtTheBottom(t *testing.T) {
	for _, scale := range []float32{1, 1.33, 2} {
		w := projectWindow(t)
		w.scale = scale
		w.settle()
		check := func(what string) {
			t.Helper()
			for _, tool := range tools {
				id := "tool:" + tool.id
				if p, ok := w.where(id); !ok || p.Y < 450 {
					t.Errorf("scale %v, %s: %s is at %v, not at the bottom", scale, what, id, p)
				}
				for _, other := range []string{"cmd:undo", "cmd:zoomReset", "cmd:fit"} {
					if !w.far(id, other, 34, 34) {
						t.Errorf("scale %v, %s: %s lies over %s", scale, what, id, other)
					}
				}
			}
		}
		check("develop")
		w.push("file:src/main.go")
		w.soon("the editor", func() bool { return w.u.area.active != nil && w.u.area.active.sheet != nil })
		check("develop with a file")
		w.push("workspace:canvas")
		check("canvas")
	}
}

func TestEveryPlaceHasOneButton(t *testing.T) {
	w := brainWindow(t, box("a", 0, 300, 100, 50))
	for _, scale := range []float32{1, 2} {
		w.scale = scale
		w.settle()
		for _, id := range []string{"workspace:brain", "workspace:settings", "workspace:sidebar"} {
			if !w.has(id) {
				t.Errorf("scale %v: the header has no %s", scale, id)
			}
		}
		for _, id := range []string{"side:brain", "side:dev", "cmd:side"} {
			if w.has(id) {
				t.Errorf("scale %v: %s repeats a button of the header", scale, id)
			}
		}
	}
}

func TestCodeMarkOpensTheFileFromTheCanvas(t *testing.T) {
	w := projectWindow(t)
	w.push("workspace:canvas")
	w.u.view = view{500, 0, 1}
	w.settle()
	w.click(150, 125, 0)
	w.settle()
	if w.u.workspaceMode() != "canvas" || !w.u.sel["a"] {
		t.Fatal("a click on the box selects it and stays in the canvas")
	}
	w.u.view = view{500, 0, 1}
	w.settle()
	w.at += time.Minute
	w.click(130, 165, 0) // the green name of the file below the box
	w.soon("the file", func() bool {
		return w.u.workspaceMode() == "develop" && w.u.area != nil && w.u.area.active != nil && w.u.area.active.path == "src/main.go"
	})
}

func TestSuggestionsLeaveTheGuideFree(t *testing.T) {
	for _, scale := range []float32{1, 1.75, 2.2} {
		w := exampleWindow(t, cliSettings(true, true))
		w.scale = scale
		w.settle()
		w.settle()
		guide := w.u.startAt
		if guide.Empty() || w.u.pencilAt.Empty() || w.u.toolsAt.Empty() {
			t.Fatalf("scale %v: the guide, the suggestions and the tools must show", scale)
		}
		if guide.Overlaps(w.u.pencilAt) || guide.Overlaps(w.u.toolsAt) {
			t.Errorf("scale %v: the guide %v lies under the suggestions %v or the tools %v", scale, guide, w.u.pencilAt, w.u.toolsAt)
		}
	}
}

func TestPickedMomentLeavesTheToolsFree(t *testing.T) {
	w := projectWindow(t)
	w.u.area.picked = 0
	w.settle()
	if _, ok := w.where("time:now"); !ok || !w.far("time:now", "tool:text", 0, 34) {
		t.Error("the banner of the moment lies over the drawing tools")
	}
}

func TestModeHintsSayMoreThanTheName(t *testing.T) {
	w := brainWindow(t, box("a", 0, 300, 100, 50))
	if got := w.u.modeHint("canvas"); got != "" {
		t.Errorf("canvas: %q", got)
	}
	if got := w.u.modeHint("brain"); !strings.Contains(got, "1") {
		t.Errorf("one board waits to be mapped: %q", got)
	}
	if got := w.u.modeHint("develop"); got != tr("Link a code folder to this project first.") {
		t.Errorf("develop without a folder: %q", got)
	}
}
