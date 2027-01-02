package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

// fakeServer keeps one board the way the real server does. Nothing leaves this process.
type fakeServer struct {
	extra map[string]any // more answers: METHOD path → JSON
	sync.Mutex
	els    []map[string]any
	rev    int
	chats  []map[string]any
	sel    []any
	down   bool
	images int

	pencil  []map[string]any
	posts   []string // everything about Claude: path and body
	gate    any
	brain   any
	chat    any
	work    any
	streams map[string]chan string // open event streams by board

	project *fakeProject
}

// tell sends an event to the windows on the board.
func (f *fakeServer) tell(board string, ev map[string]any) {
	b, _ := json.Marshal(ev)
	f.Lock()
	c := f.streams[board]
	f.Unlock()
	if c != nil {
		c <- string(b)
	}
}

func (f *fakeServer) stream(w http.ResponseWriter, r *http.Request) {
	c := make(chan string, 16)
	f.Lock()
	if f.streams == nil {
		f.streams = map[string]chan string{}
	}
	f.streams[r.URL.Query().Get("board")] = c
	f.Unlock()
	fmt.Fprint(w, "retry: 1500\n\n")
	w.(http.Flusher).Flush()
	for {
		select {
		case <-r.Context().Done():
			return
		case s := <-c:
			fmt.Fprintf(w, "data: %s\n\n", s)
			w.(http.Flusher).Flush()
		}
	}
}

func (f *fakeServer) said() string {
	f.Lock()
	defer f.Unlock()
	return strings.Join(f.posts, "\n")
}

func (f *fakeServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/events" {
		f.stream(w, r)
		return
	}
	f.Lock()
	defer f.Unlock()
	if f.down {
		http.Error(w, `{"error":"kapalı"}`, 503)
		return
	}
	reply := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	body, _ := io.ReadAll(r.Body)
	var in map[string]any
	_ = json.Unmarshal(body, &in)
	if r.Method == "PUT" && strings.HasSuffix(r.URL.Path, "/snapshot") {
		size, _, _ := image.DecodeConfig(bytes.NewReader(body))
		f.posts = append(f.posts, fmt.Sprintf("snapshot %s %d×%d", r.URL.Query().Get("req"), size.Width, size.Height))
		return
	}
	if r.Method != "GET" && (strings.Contains(r.URL.Path, "/chat") || strings.Contains(r.URL.Path, "/map") || strings.HasSuffix(r.URL.Path, "/gate") || r.URL.Path == "/api/settings" || r.URL.Path == "/api/routes") {
		f.posts = append(f.posts, r.Method+" "+r.URL.Path+" "+string(body))
	}
	if v, ok := f.extra[r.Method+" "+r.URL.Path]; ok {
		if r.Method != "GET" {
			f.posts = append(f.posts, r.Method+" "+r.URL.Path+" "+string(body))
		}
		if answer, ok := v.(func() (int, any)); ok { // one that changes the server
			code, v := answer()
			if w.WriteHeader(code); v != nil {
				reply(v)
			}
			return
		}
		reply(v)
		return
	}
	if f.project != nil && f.project.serve(w, r, in, reply) {
		return
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /api/boards/b/chat":
		reply(f.chat)
	case "GET /api/brain":
		reply(f.brain)
	case "GET /api/activity":
		reply(f.work)
	case "GET /api/settings":
		reply(map[string]any{"ready": true, "provider": "cli", "model": "auto", "models": []string{"auto", "claude-haiku-5-5", "claude-opus-5-6"}, "cli": map[string]any{"note": "Claude Code kurulu ve giriş yapılmış."}})
	case "POST /api/boards/b/gate", "PUT /api/settings", "POST /api/routes", "POST /api/boards/b/map", "POST /api/boards/b/map/confirm", "POST /api/boards/b/chat/stop", "DELETE /api/boards/b/chat",
		"POST /api/boards/b/chat/permission/p1":
		reply(map[string]any{"ok": true})
	case "GET /api/projects":
		reply([]any{map[string]any{"id": "p", "title": "Proje", "boards": []any{map[string]any{"id": "b", "title": "Tahta", "rev": f.rev}, map[string]any{"id": "c", "title": "Öteki", "rev": 1}}}})
	case "GET /api/boards/b":
		reply(map[string]any{"id": "b", "title": "Tahta", "project": "p", "rev": f.rev, "elements": f.els, "pencil": f.pencil, "drawing_version": fmt.Sprint("v", f.rev), "gate": f.gate, "root": f.project.root()})
	case "GET /api/boards/c":
		reply(map[string]any{"id": "c", "title": "Öteki", "project": "p", "rev": 1, "elements": []any{}})
	case "POST /api/boards/b/ops":
		for _, o := range in["ops"].([]any) {
			f.apply(o.(map[string]any))
		}
		if ids, ok := in["decided"].([]any); ok {
			f.pencil = slices.DeleteFunc(f.pencil, func(s map[string]any) bool {
				e, _ := s["element"].(map[string]any)
				return slices.Contains(ids, s["id"]) || e != nil && slices.Contains(ids, e["id"])
			})
			for _, s := range in["restored"].([]any) {
				f.pencil = append(f.pencil, s.(map[string]any))
			}
		}
		f.rev++
		reply(map[string]any{"rev": f.rev})
	case "POST /api/boards/b/chat":
		f.chats = append(f.chats, in)
		w.WriteHeader(http.StatusAccepted)
	case "POST /api/boards/b/selection":
		f.sel, _ = in["ids"].([]any)
	case "POST /api/images":
		if strings.HasPrefix(r.Header.Get("Content-Type"), "image/svg") {
			reply(map[string]any{"svg": string(body), "w": 200, "h": 100})
			return
		}
		f.images++
		reply(map[string]any{"src": fmt.Sprintf("pic%d.png", f.images)})
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeServer) apply(o map[string]any) {
	at := func(id any) int {
		return slices.IndexFunc(f.els, func(e map[string]any) bool { return e["id"] == id })
	}
	switch o["op"] {
	case "put":
		e := o["element"].(map[string]any)
		if i := at(e["id"]); i >= 0 {
			f.els[i] = e
		} else {
			f.els = append(f.els, e)
		}
	case "remove":
		for _, id := range o["ids"].([]any) {
			if i := at(id); i >= 0 {
				f.els = slices.Delete(f.els, i, i+1)
			}
		}
	case "order":
		var next []map[string]any
		for _, id := range o["ids"].([]any) {
			next = append(next, f.els[at(id)])
		}
		f.els = next
	}
}

func (f *fakeServer) get(id string) map[string]any {
	f.Lock()
	defer f.Unlock()
	for _, e := range f.els {
		if e["id"] == id {
			return e
		}
	}
	return nil
}

type testWindow struct {
	*testing.T
	u      *ui
	f      *fakeServer
	router input.Router
	ops    op.Ops
	now    time.Time
	at     time.Duration
	scale  float32
}

// window opens the fake board at 100 %: board point x, y is window pixel x+500, y: right of the style panel.
func window(t *testing.T, els ...map[string]any) *testWindow {
	t.Helper()
	f := &fakeServer{els: els, rev: 1}
	s := httptest.NewServer(f)
	t.Cleanup(func() {
		s.CloseClientConnections() // an open event stream would hold Close
		s.Close()
	})
	u, err := newUI(s.URL)
	if err != nil {
		t.Skip(err)
	}
	u.tiles = newTiles(func() {})
	w := &testWindow{T: t, u: u, f: f, now: time.Now(), at: time.Hour, scale: 1}
	u.round()
	w.frame()
	u.view = view{500, 0, 1}
	w.frame()
	if u.doc == nil {
		t.Fatal("the board did not open: ", u.trouble)
	}
	return w
}

func (w *testWindow) frame() {
	w.now = w.now.Add(10 * time.Millisecond)
	w.ops.Reset()
	w.u.frame(layout.Context{Ops: &w.ops, Now: w.now, Source: w.router.Source(), Metric: unit.Metric{PxPerDp: w.scale, PxPerSp: w.scale}, Constraints: layout.Exact(image.Pt(1700, 900))})
	w.router.Frame(&w.ops)
}

func (w *testWindow) settle() {
	w.frame()
	w.frame()
	w.frame()
}

func (w *testWindow) mouse(kind pointer.Kind, x, y float64, mods key.Modifiers) {
	w.at += time.Second
	b := pointer.ButtonPrimary
	if kind == pointer.Release {
		b = 0
	}
	w.router.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Buttons: b, Position: f32.Pt(float32(x+500), float32(y)), Modifiers: mods, Time: w.at})
	w.frame()
}

func (w *testWindow) drag(x0, y0, x1, y1 float64, mods key.Modifiers) {
	w.mouse(pointer.Press, x0, y0, mods)
	w.mouse(pointer.Move, (x0+x1)/2, (y0+y1)/2, mods)
	w.mouse(pointer.Move, x1, y1, mods)
	w.mouse(pointer.Release, x1, y1, mods)
	w.settle()
}

func (w *testWindow) click(x, y float64, mods key.Modifiers) {
	w.mouse(pointer.Press, x, y, mods)
	w.mouse(pointer.Release, x, y, mods)
	w.settle()
}

func (w *testWindow) double(x, y float64) {
	w.mouse(pointer.Press, x, y, 0)
	w.mouse(pointer.Release, x, y, 0)
	w.at -= 1900 * time.Millisecond
	w.mouse(pointer.Press, x, y, 0)
	w.mouse(pointer.Release, x, y, 0)
	w.settle()
}

func (w *testWindow) key(n key.Name, mods key.Modifiers) {
	w.router.Queue(key.Event{Name: n, Modifiers: mods, State: key.Press}, key.Event{Name: n, Modifiers: mods, State: key.Release})
	w.settle()
}

func (w *testWindow) write(s string) {
	w.settle()
	n := len([]rune(w.u.typing.ed.Text()))
	w.router.Queue(key.EditEvent{Range: key.Range{Start: 0, End: n}, Text: s})
	w.settle()
}

func (w *testWindow) last() *element {
	w.Helper()
	if len(w.u.doc.els) == 0 {
		w.Fatal("the board is empty")
	}
	return w.u.doc.els[len(w.u.doc.els)-1]
}

func box(id string, x, y, wide, high float64) map[string]any {
	return map[string]any{"id": id, "type": "rect", "x": x, "y": y, "w": wide, "h": high, "seed": 1.0, "fill": "#ffffff", "claim": "kept"}
}

func TestDrawEditUndoSave(t *testing.T) {
	w := window(t)
	w.key("R", 0)
	w.drag(200, 200, 350, 300, 0)
	e := w.last()
	if e.Type != "rect" || e.X != 200 || e.Y != 200 || e.W != 150 || e.H != 100 || e.Author != "user" || !e.Round || w.u.tool != "select" || !w.u.sel[e.ID] {
		t.Fatalf("drawn: %+v, tool %s", e.data(), w.u.tool)
	}
	w.u.round()
	if got := w.f.get(e.ID); got == nil || got["w"] != 150.0 || len(w.f.sel) != 1 {
		t.Fatalf("saved: %v, selection %v", got, w.f.sel)
	}
	rev := w.f.rev
	w.u.round()
	if w.f.rev != rev || len(w.u.doc.undo) != 1 {
		t.Errorf("nothing changed, but revision %d → %d and %d undo steps", rev, w.f.rev, len(w.u.doc.undo))
	}
	w.drag(354, 304, 400, 350, 0) // the corner
	if e = w.last(); e.W != 200 || e.H != 150 {
		t.Errorf("resized to %v × %v", e.W, e.H)
	}
	w.key("Z", key.ModCtrl)
	w.key("Z", key.ModCtrl)
	if len(w.u.doc.els) != 0 {
		t.Error("undo left ", len(w.u.doc.els))
	}
	w.key("Y", key.ModCtrl)
	w.key("Z", key.ModCtrl|key.ModShift)
	if w.last().W != 200 {
		t.Error("redo did not bring the size back")
	}
	w.key(key.NameDeleteForward, 0) // nothing is selected after undo
	if len(w.u.doc.els) != 1 {
		t.Error("Delete without a selection removed something")
	}
	w.drag(200, 250, 210, 260, 0)
	if e = w.last(); e.X != 210 || e.Y != 210 {
		t.Errorf("an empty box is taken by its edge: at %v, %v", e.X, e.Y)
	}
	w.key(key.NameRightArrow, key.ModShift)
	w.key("D", key.ModCtrl)
	if len(w.u.doc.els) != 2 || w.last().X != 240 {
		t.Errorf("Ctrl+D: %d elements, last at %v", len(w.u.doc.els), w.last().X)
	}
	w.key(key.NameDeleteBackward, 0)
	w.u.round()
	if len(w.f.els) != 1 || w.f.els[0]["x"] != 220.0 {
		t.Errorf("the server has %v", w.f.els)
	}
}

func TestArrowsFollowShapes(t *testing.T) {
	w := window(t, box("a", 100, 200, 100, 60), box("b", 500, 200, 100, 60))
	w.key("A", 0)
	w.drag(150, 230, 550, 230, 0)
	a := w.last()
	if a.From != "a" || a.To != "b" || a.X != 206 {
		t.Fatalf("arrow: %v", a.data())
	}
	w.click(900, 700, 0)
	w.drag(150, 230, 150, 430, 0)
	if got := w.u.doc.find("a"); got.Y != 400 || w.last().Points[1][1] >= 0 {
		t.Errorf("box at %v, arrow %v", got.Y, w.last().data())
	}
	if w.u.doc.find("a").data()["claim"] != "kept" {
		t.Error("a field this window does not know is lost")
	}
	// the free end belongs to nothing
	w.click(900, 700, 0)
	e := w.last()
	w.click(e.X+e.Points[1][0]/2, e.Y+e.Points[1][1]/2, 0)
	w.drag(e.X+e.Points[1][0], e.Y+e.Points[1][1], 800, 500, 0)
	if e = w.last(); e.To != "" || e.From != "a" {
		t.Errorf("released arrow: %v", e.data())
	}
	w.key(key.NameEscape, 0)
	w.drag(80, 380, 480, 600, 0) // marquee
	if !w.u.sel["a"] || w.u.sel["b"] {
		t.Errorf("marquee chose %v", w.u.sel)
	}
	w.drag(150, 420, 180, 420, key.ModAlt)
	if len(w.u.doc.els) != 4 || w.u.doc.find("a").X != 100 {
		t.Errorf("Alt + drag: %d elements", len(w.u.doc.els))
	}
	w.key("E", 0)
	w.click(w.last().X+50, 420, 0)
	if len(w.u.doc.els) != 2 { // both copies of the box lie there
		t.Errorf("eraser left %d elements", len(w.u.doc.els))
	}
}

func TestPenBecomesShape(t *testing.T) {
	w := window(t)
	w.key("P", 0)
	ring := []f32.Point{{X: 200, Y: 200}, {X: 260, Y: 200}, {X: 330, Y: 201}, {X: 400, Y: 200}, {X: 400, Y: 250}, {X: 401, Y: 300}, {X: 330, Y: 300}, {X: 260, Y: 299}, {X: 200, Y: 300}, {X: 200, Y: 250}, {X: 201, Y: 203}}
	w.mouse(pointer.Press, 200, 200, 0)
	for _, p := range ring {
		w.mouse(pointer.Move, float64(p.X), float64(p.Y), 0)
	}
	w.now = w.now.Add(600 * time.Millisecond)
	w.frame()
	w.mouse(pointer.Release, 201, 203, 0)
	w.settle()
	if e := w.last(); e.Type != "rect" || e.W < 195 || len(w.u.doc.els) != 1 {
		t.Fatalf("the pen became %v", e.data())
	}
	w.key("Z", key.ModCtrl)
	if e := w.last(); e.Type != "pen" {
		t.Errorf("undo brings the line back, got %s", e.Type)
	}
	w.key("A", key.ModCtrl)
	w.u.command("shape")
	if e := w.last(); e.Type != "rect" || !w.u.sel[e.ID] {
		t.Errorf("into a shape: %v", e.data())
	}
}

func TestWriteTextLabelsAndNotes(t *testing.T) {
	w := window(t, box("a", 100, 200, 160, 80))
	w.key("T", 0)
	w.click(500, 300, 0)
	w.write("Merhaba\ndünya")
	w.key("V", 0) // a letter, not the tool
	w.key(key.NameEscape, 0)
	if e := w.last(); e.Type != "text" || e.text() != "Merhaba\ndünya" || e.W < 60 || w.u.typing != nil {
		t.Fatalf("text: %v", e.data())
	}
	w.double(180, 240)
	if w.u.typing == nil || w.u.typing.mode != "label" {
		t.Fatal("double click does not edit the label")
	}
	w.write("Sunucu")
	w.click(900, 700, 0) // a click elsewhere finishes
	if e := w.u.doc.find("a"); e.Label != "Sunucu" || e.FontSize != 24 {
		t.Errorf("label: %v", e.data())
	}
	w.key("N", 0)
	w.click(500, 500, 0)
	w.write("Burası neden böyle?")
	w.key(key.NameReturn, key.ModCtrl)
	note := w.last()
	if note.Type != "comment" || note.text() != "Burası neden böyle?" {
		t.Fatalf("note: %v", note.data())
	}
	w.u.round()
	for range 100 {
		w.f.Lock()
		n := len(w.f.chats)
		w.f.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(w.f.chats) != 1 || w.f.chats[0]["note"] != note.ID || w.f.get(note.ID) == nil {
		t.Errorf("Claude got %v", w.f.chats)
	}
	w.u.quiet = true
	w.double(note.X+20, note.Y+20)
	w.write("")
	w.key(key.NameEscape, 0)
	if w.u.doc.find(note.ID) != nil {
		t.Error("an emptied note stays")
	}
	if len(w.f.chats) != 1 {
		t.Error("a quiet window wrote to Claude")
	}
}

// Claude draws while the user has something that is not saved: both stay.
func TestTwoSidesDraw(t *testing.T) {
	w := window(t, box("a", 100, 200, 100, 60), box("b", 500, 200, 100, 60))
	w.f.Lock()
	w.f.down = true
	w.f.Unlock()
	w.drag(150, 230, 150, 330, 0)
	w.u.round()
	if !strings.Contains(w.u.trouble, "waiting to be saved") {
		t.Errorf("offline message: %q", w.u.trouble)
	}
	w.f.Lock()
	w.f.down = false
	w.f.els = append(w.f.els, box("c", 700, 600, 50, 50))
	w.f.els[1] = box("b", 520, 200, 100, 60)
	w.f.rev = 9
	w.f.Unlock()
	was := w.u.doc.find("a")
	w.u.round()
	w.settle()
	if w.u.trouble != "" || w.u.doc.find("a") != was || w.u.doc.find("b").X != 520 || w.u.doc.find("c") == nil || w.f.get("a")["y"] != 300.0 {
		t.Errorf("after: trouble %q, a %v, b %v, c %v, server a %v", w.u.trouble, w.u.doc.find("a").data(), w.u.doc.find("b").data(), w.u.doc.find("c"), w.f.get("a"))
	}
	n := len(w.f.els)
	w.key("Z", key.ModCtrl) // takes back what came last, like the browser
	w.u.round()
	if len(w.f.els) != n-1 || w.f.get("b")["x"] != 500.0 {
		t.Errorf("undo of the other side's drawing: %v", w.f.els)
	}
	// a change that arrives while the mouse is down waits
	w.mouse(pointer.Press, 150, 330, 0)
	w.mouse(pointer.Move, 160, 340, 0)
	w.f.Lock()
	w.f.els, w.f.rev = append(w.f.els, box("d", 0, 0, 10, 10)), w.f.rev+1
	w.f.Unlock()
	w.u.round()
	if w.u.doc.find("d") != nil {
		t.Error("the board changed under a dragging mouse")
	}
	w.mouse(pointer.Release, 160, 340, 0)
	w.u.round()
	w.u.round()
	if w.u.doc.find("d") == nil || w.f.get("a")["x"] != 110.0 {
		t.Error("the waiting change is lost")
	}
}

func TestButtonsAndBoards(t *testing.T) {
	w := window(t, box("a", 300, 400, 100, 60))
	w.click(350, 430, 0)
	press := func(id string) {
		t.Helper()
		if w.u.clicks[id] == nil {
			t.Fatalf("no button %q", id)
		}
		w.u.clicks[id].Click()
		w.settle()
	}
	press("style:stroke:Line colour:#e03131")
	press("style:more")
	press("style:shape:Shape:cylinder")
	press("style:strokeStyle:Line style:dashed")
	if e := w.u.doc.find("a"); e.Stroke != "#e03131" || e.Shape != "cylinder" || e.StrokeStyle != "dashed" || w.u.style["shape"] != nil {
		t.Errorf("styled: %v, next drawing %v", e.data(), w.u.style)
	}
	n := len(w.u.doc.els)
	w.key("R", 0)
	w.drag(-480, 700, -400, 800, 0) // over the board list
	if len(w.u.doc.els) != n {
		t.Error("the board list let the mouse through")
	}
	// the toolbar's fourth button, by mouse
	w.push("tool:diamond")
	if w.u.tool != "diamond" || len(w.u.doc.els) != n {
		t.Errorf("toolbar: tool %s", w.u.tool)
	}
	w.key("V", 0)
	w.click(350, 430, 0)
	press("act:duplicate")
	press("board:c") // saves first
	w.u.round()
	w.settle()
	if w.u.doc.id != "c" || len(w.f.els) != 2 {
		t.Errorf("board %s, %d elements saved", w.u.doc.id, len(w.f.els))
	}
}

func TestPhaseFrames(t *testing.T) {
	frame := map[string]any{"id": "f", "type": "rect", "shape": "frame", "label": "Faz 1", "x": 100.0, "y": 200.0, "w": 400.0, "h": 300.0, "fontSize": 22.0, "seed": 1.0}
	w := window(t, frame, box("a", 150, 250, 100, 60), box("out", 700, 250, 100, 60))
	w.drag(300, 185, 320, 205, 0) // by the title
	if w.u.doc.find("a").X != 170 || w.u.doc.find("out").X != 700 {
		t.Error("what is inside does not move with the frame")
	}
	w.click(130, 205, 0) // ▾
	if !w.u.doc.find("f").Folded || len(w.u.scene.items) != 2 {
		t.Errorf("folded: %v, %d things drawn", w.u.doc.find("f").Folded, len(w.u.scene.items))
	}
	w.click(130, 205, 0)
	if w.u.doc.find("f").Folded || len(w.u.scene.items) != 3 {
		t.Error("does not unfold")
	}
}

func TestPicturesArrive(t *testing.T) {
	slot := map[string]any{"id": "slot", "type": "rect", "shape": "image", "x": 600.0, "y": 300.0, "w": 200.0, "h": 200.0, "seed": 1.0}
	w := window(t, slot)
	pic := image.NewRGBA(image.Rect(0, 0, 3000, 1500))
	pic.Set(5, 5, color.White)
	var b bytes.Buffer
	_ = png.Encode(&b, pic)
	add := func(at *pt, s ...source) {
		t.Helper()
		n := len(w.u.doc.undo)
		w.u.mu.Lock()
		w.u.addPictures(s, at)
		w.u.mu.Unlock()
		for range 300 {
			time.Sleep(20 * time.Millisecond)
			w.u.mu.Lock()
			done := len(w.u.doc.undo) > n
			w.u.mu.Unlock()
			if done {
				w.settle()
				return
			}
		}
		t.Fatal("the picture never came: ", w.u.toast)
	}
	add(&pt{650, 350}, source{name: "foto.png", data: b.Bytes()})
	e := w.u.doc.find("slot")
	if e.Src != "pic1.png" || e.W != 200 || e.H != 100 || e.Y != 350 || w.u.images["pic1.png"].Bounds().Dx() != longestSide {
		t.Errorf("placeholder: %v", e.data())
	}
	add(&pt{300, 300}, source{img: pic}, source{name: "a.svg", data: []byte(`<?xml version="1.0"?><svg viewBox="0 0 200 100" onload="x()"><script>x</script><a href="http://x"/><rect width="9" height="9"/></svg>`)})
	if s := w.last().SVG; !strings.HasPrefix(s, "<svg") || strings.Contains(s, "script") || strings.Contains(s, "http") || strings.Contains(s, "onload") || !strings.Contains(s, "<rect") {
		t.Errorf("SVG on the board: %s", s)
	}
	if len(w.u.doc.els) != 3 || len(w.u.p.missing) != 0 {
		t.Errorf("%d elements, not drawn: %v", len(w.u.doc.els), w.u.p.missing)
	}
}

// Closing the window while something is being written keeps it.
func TestClosingSaves(t *testing.T) {
	w := window(t, box("a", 100, 200, 160, 80))
	w.double(120, 200)
	w.write("yarım kaldı")
	w.u.flush()
	if got := w.f.get("a")["label"]; got != "yarım kaldı" {
		t.Errorf("saved label: %v", got)
	}
}

func TestTurnModel(t *testing.T) {
	w := window(t, map[string]any{"id": "m", "type": "rect", "shape": "model", "src": "x.stl", "label": "ayak", "x": 100.0, "y": 200.0, "w": 200.0, "h": 150.0, "seed": 1.0, "size": []any{10.0, 10.0, 10.0}})
	m, _ := parseSTL(cube())
	w.u.keep(map[string]any{"x.stl": m})
	w.u.touch()
	w.settle()
	w.double(200, 275)
	if w.u.turning == nil {
		t.Fatal("double click does not open the model")
	}
	at := w.u.turning.view[0]
	w.drag(400, 450, 440, 450, 0)
	if w.u.turning.view[0] == at || w.u.doc.find("m").X != 100 {
		t.Errorf("turned to %v, model at %v", w.u.turning.view, w.u.doc.find("m").X)
	}
	w.u.clicks["model:Top"].Click()
	w.settle()
	w.u.clicks["model:Put it on the board at this angle"].Click()
	w.settle()
	if e := w.u.doc.find("m"); w.u.turning != nil || len(e.View) != 2 || e.View[1] != 90 {
		t.Errorf("kept view: %v", e.View)
	}
}
