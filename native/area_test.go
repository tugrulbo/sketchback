package main

import (
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
)

// fakeProject is the code folder of the fake board. Files live only in memory.
type fakeProject struct {
	files  map[string]string
	hash   int
	asked  []string
	events []map[string]any
	at     []map[string]any // the board as it was
	code   any
	steps  any
}

func (p *fakeProject) root() string {
	if p == nil {
		return ""
	}
	return "C:/proje"
}

func (p *fakeProject) serve(w http.ResponseWriter, r *http.Request, in map[string]any, reply func(any)) bool {
	what, ok := strings.CutPrefix(r.URL.Path, "/api/boards/b/")
	q := r.URL.Query()
	if !ok {
		return false
	}
	switch r.Method + " " + what {
	case "GET files":
		var all []string
		for f := range p.files {
			all = append(all, f)
		}
		reply(map[string]any{"name": "proje", "branch": "main", "git": true, "all": all, "linked": []string{"src/main.go"},
			"changed": []any{map[string]any{"file": "src/main.go", "added": 2, "deleted": 1}, map[string]any{"file": "eski.go", "gone": true}}})
	case "GET file":
		text, there := p.files[q.Get("path")]
		if !there {
			http.Error(w, `{"error":"dosya okunamadı"}`, 400)
			return true
		}
		reply(map[string]any{"file": q.Get("path"), "lines": strings.Split(text, "\n"), "hash": fmt.Sprint(p.hash), "changed": []any{[]int{3, 4}},
			"removed": []any{map[string]any{"before": 3, "lines": []string{"	silindi()"}}},
			"blame": []any{map[string]any{"from": 1, "to": 2, "rev": "abc1234", "who": "Ayşe", "time": "2026-12-01T10:00:00Z", "text": "ilk"},
				map[string]any{"from": 3, "to": 4, "who": "Claude", "step": 2, "time": "2026-12-24T10:00:00Z"}, map[string]any{"from": 5, "to": 9999, "rev": "abc1234", "who": "Ayşe", "time": "2026-12-01T10:00:00Z"}}})
	case "PUT file":
		if in["base"] != fmt.Sprint(p.hash) {
			http.Error(w, `{"error":"main.go sen açtıktan sonra değişti"}`, 409)
			return true
		}
		p.hash++
		p.files[q.Get("path")] = in["text"].(string)
		reply(map[string]any{"hash": fmt.Sprint(p.hash)})
	case "GET diff":
		p.asked = append(p.asked, "diff "+q.Get("rev"))
		reply(map[string]any{"text": "diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -1 +1 @@\n-eski\n+yeni\n aynı"})
	case "GET timeline":
		reply(map[string]any{"events": p.events})
	case "GET step/2":
		reply(map[string]any{"title": "✎ src/main.go +1 −1", "tool": "Edit", "file": "src/main.go", "old": "a\n", "new": "b\nc", "out": "tamam"})
	case "GET at":
		p.asked = append(p.asked, "at "+q.Get("t"))
		reply(map[string]any{"elements": p.at, "exact": q.Get("t") != "100"})
	case "GET codemap":
		reply(p.code)
	case "GET trace":
		p.asked = append(p.asked, "trace "+q.Get("from")+" "+q.Get("to"))
		reply(map[string]any{"text": "", "steps": p.steps})
	default:
		return false
	}
	return true
}

func newProject() *fakeProject {
	long := []string{"package main", "", "func main() {", "	run(\"şu\", 12) // başla", "}"}
	for i := range 300 {
		long = append(long, fmt.Sprintf("// satır %d", i+6))
	}
	now := time.Now()
	ago := func(d time.Duration) string { return now.Add(-d).Format(time.RFC3339Nano) }
	node := func(id, kind, col string, more map[string]any) map[string]any {
		n := map[string]any{"id": id, "kind": kind, "col": col, "label": baseName(id)}
		for k, v := range more {
			n[k] = v
		}
		return n
	}
	return &fakeProject{files: map[string]string{"src/main.go": strings.Join(long, "\n"), "src/util/a.go": "package util", "README.md": "# Proje"}, hash: 1,
		events: []map[string]any{{"t": ago(72 * time.Hour), "kind": "commit", "title": "abc1234 ilk", "detail": "Ayşe", "rev": "abc1234", "at": "100"},
			{"t": ago(3 * time.Hour), "kind": "ask", "title": "sen: böl", "step": 1, "at": "200"},
			{"t": ago(2 * time.Hour), "kind": "claude", "title": "✎ src/main.go +1 −1", "file": "src/main.go", "state": "ok", "step": 2, "ids": []string{"a", "yok"}, "at": "300"},
			{"t": ago(time.Hour), "kind": "read", "title": "okudu", "step": 3, "at": "350"},
			{"t": ago(time.Minute), "kind": "claude", "title": "▶ go test", "state": "wait", "detail": "izin bekliyor", "step": 4, "perm": "p1", "at": "400"}},
		at: []map[string]any{box("a", 50, 100, 100, 50), box("yok", 300, 100, 100, 50)},
		code: map[string]any{"ms": 12, "nodes": []any{node("public/app.js", "js", "browser", map[string]any{"lines": 120}), node("src/main.go", "go", "server", map[string]any{"routes": []string{"GET /api/x"}, "changed": "M", "note": "giriş"}),
			node("src/util/a.go", "go", "server", nil), node("ext:api.anthropic.com", "ext", "external", nil)},
			"edges": []any{map[string]any{"from": "public/app.js", "to": "src/main.go", "kind": "route", "n": 3, "names": []string{"GET /api/x"}},
				map[string]any{"from": "src/main.go", "to": "src/util/a.go", "kind": "uses", "n": 1}, map[string]any{"from": "src/util/a.go", "to": "ext:api.anthropic.com", "kind": "ext", "n": 1}}},
		steps: []any{map[string]any{"kind": "func", "file": "public/app.js", "name": "start", "from": 4, "to": 9}, map[string]any{"kind": "route", "name": "GET /api/x"}, map[string]any{"kind": "claude"},
			map[string]any{"kind": "func", "file": "src/main.go", "name": "main", "from": 3, "to": 5}}}
}

// projectWindow opens the fake board with a code folder.
func projectWindow(t *testing.T) *testWindow {
	t.Helper()
	linked := box("a", 100, 100, 100, 50)
	linked["code"] = map[string]any{"file": "src/main.go", "lines": []any{200.0, 204.0}}
	w := window(t, linked, box("other", 100, 300, 100, 50))
	w.f.Lock()
	w.f.project = newProject()
	w.f.rev++
	w.f.Unlock()
	w.u.round()
	w.soon("the project is loaded", func() bool {
		a := w.u.area
		return a != nil && a.files != nil && len(a.events) == 5
	})
	w.u.view = view{500, 0, 1}
	w.settle()
	return w
}

func (w *testWindow) sheet() *sheet {
	w.Helper()
	t := w.u.area.active
	if t == nil {
		w.Fatal("no tab is open")
	}
	if t.draft != nil {
		return t.draft
	}
	if t.sheet == nil {
		w.Fatal("the tab shows nothing: ", t.note)
	}
	return t.sheet
}

// letters writes where the caret is, the way Windows sends letters.
func (w *testWindow) letters(s string) {
	for _, r := range s {
		n := w.sheet().offset(w.sheet().caret)
		w.router.Queue(key.EditEvent{Range: key.Range{Start: n, End: w.sheet().offset(w.sheet().other)}, Text: string(r)})
		w.settle()
	}
}

func TestExplorerAndEditor(t *testing.T) {
	w := projectWindow(t)
	names := func() (out []string) {
		for _, r := range w.u.area.tree {
			out = append(out, r.path)
		}
		return
	}
	if got := strings.Join(names(), " "); got != "src src/util src/main.go README.md eski.go" {
		t.Error("the tree: ", got)
	}
	w.push("file:src/util")
	if !slices.Contains(names(), "src/util/a.go") {
		t.Error("the folder did not open: ", names())
	}
	w.push("file:eski.go")
	if w.u.area.active != nil {
		t.Error("a deleted file was opened")
	}
	w.push("file:src/main.go")
	w.soon("the file is open", func() bool { return w.u.area.active != nil && w.u.area.active.sheet != nil })
	w.settle()
	s := w.sheet()
	if len(s.rows) != len(s.lines)+1 || s.rows[2].line != -1 || !s.added[4] {
		t.Errorf("%d rows for %d lines: the deleted line is missing; added %v", len(s.rows), len(s.lines), s.added)
	}
	w.push("pane:edit")
	w.soon("the draft has the keys", func() bool { return w.u.keysTaken })
	s = w.sheet()
	s.goTo(place{0, 12}, false)
	w.letters("_r2")
	if s.lines[0] != "package main_r2" || w.u.tool != "select" || !w.u.area.active.dirty() {
		t.Errorf("typed: %q, tool %s", s.lines[0], w.u.tool)
	}
	w.key("Z", key.ModCtrl)
	w.key(key.NameReturn, 0)
	w.letters("x")
	w.key("S", key.ModCtrl)
	w.soon("saved", func() bool { return w.u.area.active.draft == nil })
	w.f.Lock()
	text := w.f.project.files["src/main.go"]
	w.f.Unlock()
	if !strings.HasPrefix(text, "package main\nx\n\nfunc main() {\n\trun(") {
		t.Errorf("on the disk: %.60q", text)
	}
	w.soon("the new text is shown", func() bool { t := w.u.area.active; return t.sheet != nil && t.sheet.lines[1] == "x" })

	// someone else wrote the file meanwhile: nothing is lost on either side
	w.push("pane:edit")
	w.letters("y")
	w.f.Lock()
	w.f.project.hash++
	w.f.Unlock()
	w.push("pane:save")
	w.soon("the refusal", func() bool { return w.u.area.active.bad })
	if tab := w.u.area.active; !tab.dirty() || !strings.Contains(tab.note, "sonra değişti") {
		t.Errorf("after the refusal: draft kept %v, %q", tab.dirty(), tab.note)
	}
	w.push("close:f:src/main.go")
	if len(w.u.area.tabs) != 1 {
		t.Fatal("a tab with unsaved text was closed without asking")
	}
	w.push("draft:stay")
	w.push("pane:cancel")
	w.push("draft:drop")
	if len(w.u.area.tabs) != 0 || w.u.paneWidth() != 0 {
		t.Error("the tab is still there")
	}
}

func TestSheetMouse(t *testing.T) {
	w := projectWindow(t)
	w.u.look.Wrap = false
	w.push("file:src/main.go")
	w.soon("the file is open", func() bool { return w.u.area.active.sheet != nil })
	w.settle()
	s := w.sheet()
	s.y = 0
	w.settle()
	// where the letter at line, col lies in the window
	spot := func(line, col int) f32.Point {
		c := w.u.cellSizes[13]
		i, cell := s.cellAt(w.u, place{line, col})
		return f32.Pt(float32(float64(w.u.size.X)-w.u.right()+1+float64(int(3*c.w+0.99999)+20)+cell*c.w), float32(w.u.ceiling()+34+34)+float32(float64(i)*float64(c.h)-s.y+float64(c.h)/2))
	}
	send := func(kind pointer.Kind, p f32.Point, d time.Duration) {
		w.at += d
		b := pointer.ButtonPrimary
		if kind == pointer.Release {
			b = 0
		}
		w.router.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Buttons: b, Position: p, Time: w.at})
		w.frame()
	}
	send(pointer.Press, spot(0, 3), time.Second)
	send(pointer.Move, spot(3, 7), 0)
	send(pointer.Release, spot(3, 7), 0)
	if got := s.selected(); got != "kage main\n\nfunc main() {\n\trun(\"ş" {
		t.Errorf("dragged over: %q", got)
	}
	w.key("C", key.ModCtrl)
	if _, content, ok := w.router.WriteClipboard(); !ok || string(content) != s.selected() {
		t.Errorf("copied: %v %q", ok, content)
	}
	p := spot(4+100, 5)
	s.y = 1500
	p = spot(104, 5)
	for i := range 2 {
		send(pointer.Press, p, []time.Duration{time.Second, 100 * time.Millisecond}[i])
		send(pointer.Release, p, 0)
	}
	if got := s.selected(); got != "satır" {
		t.Errorf("double click: %q", got)
	}
	w.key(key.NameEnd, key.ModCtrl)
	if last := float64(len(s.rows)*s.rowHigh) - s.y; last > float64(w.u.size.Y) || s.caret.line != len(s.lines)-1 {
		t.Errorf("Ctrl+End: caret %v, the end lies at %v", s.caret, last)
	}
	w.key("R", 0) // reading must not change the tool, nor the text
	if w.u.tool != "select" || s.undo != nil {
		t.Error("a letter over the code did something")
	}
	w.u.look.Blame = true
	s.y = 0
	w.settle()
	p = spot(0, 0)
	p.X = float32(float64(w.u.size.X)-w.u.right()) + 40
	send(pointer.Press, p, time.Second)
	send(pointer.Release, p, 0)
	w.soon("the commit of the line", func() bool { return w.u.area.active.key == "d:abc1234" && w.u.area.active.sheet != nil })
	if k := string(w.sheet().kinds); k != "hhh@-+ " {
		t.Errorf("kinds of the difference: %q", k)
	}
}

func TestSelectionOpensCode(t *testing.T) {
	w := projectWindow(t)
	w.click(150, 125, 0)
	w.soon("the code of the box", func() bool { return w.u.area.active != nil && w.u.area.active.sheet != nil })
	w.settle()
	s := w.sheet()
	if i := int(s.y) / s.rowHigh; s.rows[i].line+1 < 190 || s.rows[i].line+1 > 200 || s.link != [2]int{200, 204} {
		t.Errorf("at the top is line %d, marked %v", s.rows[i].line+1, s.link)
	}
	if r := w.u.onScreen(w.u.doc.find("a").bounds(w.u.measure)); r.Max.X > w.u.size.X-int(w.u.right()) {
		t.Error("the editor covers the box")
	}
	w.push("pane:hide")
	w.settle()
	if w.u.area.active != nil {
		t.Error("the closed editor came back")
	}
	w.push("area:claude")
	if !w.u.chatOpen || w.u.paneWidth() == 0 {
		t.Error("the chat did not open in the place of the editor")
	}
	w.push("file:README.md")
	if w.u.chatOpen {
		t.Error("the chat covers the editor")
	}
	// a draft survives a visit to another board
	w.soon("the file is open", func() bool { return w.u.area.active.sheet != nil })
	w.push("pane:edit")
	w.letters("Z")
	w.u.goTo("c")
	w.u.round()
	w.settle()
	if w.u.area != nil || w.u.right() != 0 {
		t.Error("a board without a code folder shows the project")
	}
	w.u.goTo("b")
	w.u.round()
	w.settle()
	if tab := w.u.area.active; tab == nil || tab.draft == nil || !strings.Contains(tab.draft.text(), "Z") {
		t.Error("the draft is lost")
	}
}

func TestTimeline(t *testing.T) {
	w := projectWindow(t)
	a := w.u.area
	var shown []string
	for _, r := range a.rows {
		shown = append(shown, fmt.Sprint(r.moment))
	}
	if got := strings.Join(shown, " "); !strings.HasPrefix(got, "-2 -1 4 ") || strings.Contains(got, " 3") {
		t.Error("rows: ", got)
	}
	w.push("time:read")
	if !slices.ContainsFunc(a.rows, func(r timeRow) bool { return r.moment == 3 }) {
		t.Error("the chip does not show what was read")
	}
	w.push("moment:" + a.events[2].key())
	w.soon("the board of that moment", func() bool { return w.u.pastOn() })
	w.soon("the step", func() bool { return a.active != nil && a.active.sheet != nil })
	if k := string(w.sheet().kinds); k != "h-++h " {
		t.Errorf("the step shows %q", k)
	}
	if len(a.past.items) != 2 {
		t.Errorf("%d elements at that moment", len(a.past.items))
	}
	before := len(w.u.doc.els)
	w.key("R", 0)
	w.drag(100, 300, 200, 400, 0) // pans
	w.key(key.NameDeleteForward, 0)
	if len(w.u.doc.els) != before || w.u.tool != "select" || w.u.view.x == 500 {
		t.Error("the past must be read only, and move with the mouse")
	}
	w.key(key.NameDownArrow, 0)
	w.key(key.NameDownArrow, 0)
	w.soon("the commit", func() bool {
		return a.picked == 0 && strings.HasPrefix(a.note, "the board as it was then (roughly") && a.active.key == "d:abc1234"
	})
	w.f.Lock()
	w.f.project.events = w.f.project.events[1:]
	w.f.Unlock()
	w.u.happened(serverEvent{Type: "timeline", Board: "b"})
	w.soon("the picked moment is gone", func() bool { return a.picked < 0 && a.past == nil })
	i := slices.IndexFunc(a.events, func(m moment) bool { return m.Perm != "" })
	w.push("moment:" + a.events[i].key())
	if !w.u.chatOpen {
		t.Error("the step that waits must lead to its card in the chat")
	}
	w.key(key.NameEscape, 0)
	if a.picked >= 0 || w.u.boardHidden() {
		t.Error("Esc must lead back to now")
	}
	w.push("time:fold")
	if w.u.timeWidth() != timeClosed {
		t.Error("the timeline did not fold")
	}
}

func TestCodeMap(t *testing.T) {
	w := projectWindow(t)
	w.push("area:map")
	w.soon("the map", func() bool { return w.u.area.code.data != nil })
	w.settle()
	c := w.u.area.code
	if len(c.heads) != 3 || c.spots["src/util/a.go"].x != c.spots["src/main.go"].x || c.spots["public/app.js"].x >= c.spots["src/main.go"].x {
		t.Errorf("columns: %+v", c.heads)
	}
	click := func(id string, mods key.Modifiers) {
		s := c.spots[id]
		p := f32.Pt(float32(w.u.side()+float64(s.x-c.x+50)), float32(float64(w.u.ceiling()+64)+s.y-c.y+10))
		w.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: p, Time: w.at, Modifiers: mods}, pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: p, Time: w.at, Modifiers: mods})
		w.settle()
	}
	click("public/app.js", 0)
	if c.sel != "public/app.js" || w.u.area.active == nil || w.u.area.active.path != "public/app.js" {
		t.Errorf("chosen %q, open %+v", c.sel, w.u.area.active)
	}
	click("src/main.go", key.ModShift)
	w.soon("the way", func() bool { return c.trace != nil && !c.trace.waiting })
	order, hops, claude := c.trace.hops()
	if len(order) != 2 || len(hops) != 1 || !claude[0] {
		t.Errorf("way: %v %v %v", order, hops, claude)
	}
	w.push("code:step3")
	if tab := w.u.area.active; tab.path != "src/main.go" || tab.lines != [2]int{3, 5} {
		t.Errorf("the step opened %+v", tab)
	}
	n := len(w.u.doc.els)
	w.u.choose("other")
	w.key(key.NameDeleteForward, 0)
	if len(w.u.doc.els) != n {
		t.Error("Delete reached the hidden board")
	}
	w.key(key.NameEscape, 0)
	w.key(key.NameEscape, 0)
	if c.trace != nil || c.sel != "" {
		t.Error("Esc must leave the way, then the file")
	}
	w.push("area:board")
	if w.u.boardHidden() || w.u.area.active != nil {
		t.Error("the board did not come back")
	}
	w.push("area:diff")
	w.soon("the changes", func() bool { return w.u.area.active != nil && w.u.area.active.sheet != nil })
}

// TestLookProject photographs the project area; with NATIVE_TRIAL=<address>#<board> a real one (nothing is written).
func TestLookProject(t *testing.T) {
	dir := os.Getenv("NATIVE_SHOTS")
	if dir == "" {
		t.Skip("NATIVE_SHOTS is not set")
	}
	w := projectWindow(t)
	file, node := "src/main.go", "src/main.go"
	if base, board, ok := strings.Cut(os.Getenv("NATIVE_TRIAL"), "#"); ok {
		u, err := newUI(base)
		if err != nil {
			t.Fatal(err)
		}
		u.tiles, u.want, u.quiet = newTiles(func() {}), board, true
		w.u, file, node = u, "native/sheet.go", "project.go"
		u.round()
		w.soon("the project is loaded", func() bool { return u.area != nil && u.area.files != nil && len(u.area.events) > 0 })
		if f := os.Getenv("NATIVE_FILE"); f != "" {
			file = f
		}
	}
	a, shoot := w.u.area, w.camera(dir)
	loaded := func() {
		w.soon("the tab is loaded", func() bool { return a.active.sheet != nil && a.active.note == "" })
	}
	shoot("project")
	w.u.openFile(file, [2]int{})
	loaded()
	shoot("project-file")
	w.push("pane:edit")
	s := w.sheet()
	s.goTo(place{s.topLine() + 2, 4}, false)
	s.goTo(place{s.topLine() + 5, 12}, true)
	shoot("project-edit")
	w.push("pane:cancel")
	w.u.look.Blame, w.u.look.wide = true, true
	loaded()
	shoot("project-blame-wide")
	w.u.look.Blame, w.u.look.wide = false, false
	w.push("area:diff")
	loaded()
	shoot("project-diff")
	w.push("area:map")
	w.soon("the map", func() bool { return a.code.data != nil })
	shoot("project-map")
	a.code.choose(node)
	shoot("project-map-file")
	w.push("area:board")
	w.u.openChat(true)
	shoot("project-chat")
	w.u.openChat(false)
	i := slices.IndexFunc(a.events, func(m moment) bool { return len(m.IDs) > 0 })
	if i >= 0 {
		w.u.pick(i)
		w.soon("the past", func() bool { return w.u.pastOn() })
		w.settle()
		shoot("project-past")
	}
}
