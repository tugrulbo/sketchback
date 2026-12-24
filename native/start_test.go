package main

import (
	"strings"
	"testing"
)

func exampleWindow(t *testing.T, settings obj) *testWindow {
	t.Helper()
	was := exampleBoard
	exampleBoard = "b"
	t.Cleanup(func() { exampleBoard = was })
	w := pencilBoard(t)
	w.f.Lock()
	w.f.extra = obj{"GET /api/settings": settings, "POST /api/boards": obj{"id": "mine"}, "POST /api/boards/b/archive": obj{}}
	w.f.Unlock()
	w.u.loadSettings()
	w.settle()
	return w
}

func cliSettings(found, signedIn bool) obj {
	return obj{"provider": "cli", "ready": found, "cli": obj{"found": found, "logged_in": signedIn, "note": "how to get it"}}
}

func TestStartCardTicksWhatIsDone(t *testing.T) {
	w := exampleWindow(t, cliSettings(true, true))
	if decided, mapped := w.u.startSteps(); decided || mapped {
		t.Error("something is done before the user did anything")
	}
	w.push("pencil:yes")
	if decided, _ := w.u.startSteps(); !decided {
		t.Error("the suggestions are decided, the step is open")
	}
	w.f.Lock()
	w.f.brain = obj{"projects": []any{obj{"id": "p", "title": "Proje", "boards": []any{obj{"id": "b", "title": "Tahta", "map": obj{"summary": "Stok", "mapped": longAgo}}}}}}
	w.f.Unlock()
	w.u.loadBrain()
	if _, mapped := w.u.startSteps(); !mapped {
		t.Error("the board is mapped, the step is open")
	}
}

func TestStartCardOnlyOnTheExample(t *testing.T) {
	w := exampleWindow(t, cliSettings(true, true))
	if !w.has("start:own") {
		t.Fatal("no card on the example")
	}
	exampleBoard = "another"
	w.settle()
	if w.has("start:own") {
		t.Error("the card lies on a board of the user")
	}
}

func TestStartCardMakesRoom(t *testing.T) {
	w := exampleWindow(t, cliSettings(true, true))
	w.u.fit()
	w.settle()
	if x := w.u.onScreen(w.u.doc.find("a").bounds(w.u.measure)).Min.X; x < w.u.startEnd() {
		t.Errorf("the drawing starts at %d below the card, which ends at %d", x, w.u.startEnd())
	}
	w.push("start:close")
	if w.has("start:own") {
		t.Error("× does not close it")
	}
	w.u.fit()
	if x := w.u.onScreen(w.u.doc.find("a").bounds(w.u.measure)).Min.X; w.u.startEnd() != 0 || x < int(w.u.side()) {
		t.Error("the place of the closed card stays empty")
	}
}

func TestOwnBoardPutsTheExampleAway(t *testing.T) {
	w := exampleWindow(t, cliSettings(true, true))
	w.push("start:own")
	w.soon("the example goes into the archive", func() bool { return strings.Contains(w.f.said(), `POST /api/boards/b/archive {"archived":true}`) })
	w.soon("the new board opens", func() bool { return w.u.want == "mine" && w.u.tool == "pen" })
}

func TestStartCardHelpsToGetClaude(t *testing.T) {
	w := exampleWindow(t, cliSettings(false, false))
	copied := make(chan string, 1)
	w.u.out.text = func(s string) { copied <- s }
	w.push("start:copy")
	if s := <-copied; s != "irm https://claude.ai/install.ps1 | iex" {
		t.Errorf("copied %q", s)
	}
	w.f.Lock()
	w.f.extra["GET /api/settings"] = cliSettings(true, false)
	w.f.Unlock()
	w.push("start:again")
	w.soon("Claude Code was found", func() bool { return w.u.settings.CLI.Found })
	w.settle()
	if w.has("start:copy") || !w.has("start:again") {
		t.Error("installed but not signed in: nothing to install, but to look again")
	}
	w.f.Lock()
	w.f.extra["GET /api/settings"] = cliSettings(true, true)
	w.f.Unlock()
	w.push("start:again")
	w.soon("Claude is ready", func() bool { return w.u.settings.CLI.LoggedIn })
	w.settle()
	if w.has("start:again") {
		t.Error("Claude is ready, the card still asks for it")
	}
}

func TestExampleShowsTheDrawingFirst(t *testing.T) {
	w := exampleWindow(t, cliSettings(true, true))
	w.u.want = "c"
	w.u.round()
	w.u.want = "b"
	w.u.round()
	if w.has("suggest:close") {
		t.Error("the list of suggestions lies on the example; the card and the bar tell the same")
	}
	exampleBoard = "another"
	w.u.want = "c"
	w.u.round()
	w.u.want = "b"
	w.u.round()
	if !w.has("suggest:close") {
		t.Error("the list is missing on a board of the user")
	}
}

func TestStartCardMakesRoomInASmallWindow(t *testing.T) {
	w := exampleWindow(t, cliSettings(true, true))
	w.scale = 1.7 // 1700 pixels are a window of 1000
	w.settle()
	w.u.fit()
	w.settle()
	if x := w.u.onScreen(w.u.doc.find("a").bounds(w.u.measure)).Min.X; w.u.startEnd() == 0 || x < w.u.startEnd() {
		t.Errorf("the drawing starts at %d, the card ends at %d", x, w.u.startEnd())
	}
}
