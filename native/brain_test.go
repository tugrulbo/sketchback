package main

import (
	"image"
	"image/draw"
	"math"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
)

type obj = map[string]any

const longAgo = "2026-01-02T10:00:00+03:00"

// knows is a brain with something in every card.
func knows() obj {
	return obj{
		"tuning": obj{"recall_round": 3},
		"badges": obj{"recall": obj{"show": true, "count": 2}, "review": obj{"show": true, "count": 3}},
		"projects": []any{
			obj{"id": "p", "title": "Proje", "boards": []any{
				obj{"id": "b", "title": "Tahta", "count": 2, "map": obj{"summary": "Stok", "mapped": longAgo, "recall": []any{
					obj{"id": "q1", "question": "Stok ne zaman düşer?", "answer": "Satışta", "elements": []any{"a"}, "due": longAgo},
					obj{"id": "q2", "question": "Kargo kimin?", "answer": "Dış firma", "due": longAgo}, obj{"id": "q3", "question": "?", "answer": "!", "due": longAgo, "off": true}}}},
				obj{"id": "c", "title": "Öteki", "count": 3, "idle": 40, "archivable": true}},
				"facts": []any{obj{"id": "f1", "text": "Fiyatlar KDV dahil", "boards": []any{"b", "c"}}, obj{"id": "f2", "text": "Önce çiz", "confirmed": longAgo},
					obj{"id": "f3", "text": "Tek depo", "confirmed": longAgo, "changed": obj{"old": "Tek depo", "new": "İki depo", "why": "şube", "time": longAgo}}}},
			obj{"id": "p2", "title": "Diğer", "boards": []any{}, "facts": []any{}}},
		"rules":    []any{obj{"id": "r1", "kind": "work", "text": "Kısa yaz", "why": "üç kez istedin"}, obj{"id": "r2", "kind": "work", "text": "Önce çiz", "confirmed": longAgo}},
		"glossary": []any{obj{"id": "t1", "term": "zaman damgası", "means": "zaman şeridi", "forms": []any{"damga"}}, obj{"id": "t2", "term": "beyin", "means": "ortak bellek", "confirmed": longAgo}},
	}
}

func brainWindow(t *testing.T, els ...obj) *testWindow {
	w := window(t, els...)
	w.f.Lock()
	w.f.brain = knows()
	w.f.extra = obj{
		"GET /api/projects": []any{obj{"id": "p", "title": "Proje", "boards": []any{obj{"id": "b", "title": "Tahta", "rev": 1}, obj{"id": "c", "title": "Öteki", "rev": 1}}}, obj{"id": "p2", "title": "Diğer", "boards": []any{}}},
	}
	for _, p := range []string{"POST /api/boards/b/recall/q1", "POST /api/boards/b/recall/q2", "POST /api/projects/p/facts/f1", "POST /api/projects/p/facts/f2", "POST /api/projects/p/facts/f3", "POST /api/boards/c/archive",
		"POST /api/projects/p/review", "POST /api/rules", "POST /api/rules/r1", "POST /api/rules/r2", "POST /api/glossary", "POST /api/glossary/t1", "POST /api/glossary/t2", "PATCH /api/projects/p", "PATCH /api/boards/b", "PATCH /api/boards/c"} {
		w.f.extra[p] = obj{"ok": true}
	}
	w.f.Unlock()
	w.u.round()
	w.u.loadBrain()
	w.settle()
	return w
}

func (w *testWindow) sent(what string) {
	w.Helper()
	w.soon(what, func() bool { return strings.Contains(w.f.said(), what) })
	w.soon("the answer", func() bool { return !w.u.cardBusy })
}

func (w *testWindow) has(id string) bool {
	w.settle()
	for _, n := range w.router.AppendSemantics(nil) {
		if n.Desc.Label == id {
			return true
		}
	}
	return false
}

func TestAsk(t *testing.T) {
	w := window(t, box("a", 0, 300, 100, 50), box("b", 200, 300, 100, 50))
	w.f.extra = obj{"GET /api/boards/b/why": obj{"title": "Kutu a", "rows": []any{obj{"kind": "what", "text": "a"}, obj{"kind": "made", "text": "Claude çizdi", "time": time.Now().Add(-2 * time.Hour), "id": "b"},
		obj{"kind": "box", "text": "öteki tahtada", "board": "c"}}}}
	w.click(50, 325, 0)
	w.push("act:ask")
	w.soon("the evidence", func() bool { return w.u.ask != nil && w.u.ask.loaded })
	w.settle()
	if _, ok := w.where("why:1"); !ok {
		t.Fatal("the evidence is not on the card")
	}
	w.settle()
	if !w.u.lit["b"] {
		t.Error("a line about an element does not light it up")
	}
	w.typeIn("card:ask", "Neden iki tane?")
	w.push("ask:send")
	w.sent(`/api/boards/b/chat {"ask":{"ids":["a"]},"text":"Neden iki tane?"}`)
	if w.u.card != "" || !w.u.chatOpen {
		t.Error("after sending, the answer comes in the chat")
	}
	w.u.openChat(false)
	w.settle()
	w.push("act:ask")
	w.soon("the evidence", func() bool { return w.u.ask != nil && w.u.ask.loaded })
	w.push("why:2")
	if w.u.want != "c" {
		t.Error("the line did not open its board")
	}
	if s := since(time.Now().Add(-3*time.Minute), time.Now()); s != "3 min ago" {
		t.Error(s)
	}
}

func TestAskAboutCode(t *testing.T) {
	w := projectWindow(t)
	w.f.Lock()
	w.f.extra = obj{"GET /api/boards/b/why": obj{"title": "main.go", "rows": []any{obj{"kind": "def", "text": "main", "file": "src/util/a.go", "from": 3, "to": 5}}}}
	w.f.Unlock()
	w.push("file:src/main.go")
	w.soon("the file is open", func() bool { return w.u.area.active != nil && w.u.area.active.sheet != nil })
	if w.has("pane:ask") {
		t.Error("nothing is selected yet")
	}
	s := w.sheet()
	s.caret, s.other = place{4, 1}, place{2, 0}
	w.push("pane:ask")
	w.soon("the evidence", func() bool { return w.u.ask != nil && w.u.ask.loaded })
	if a := w.u.ask; a.file != "src/main.go" || a.lines != "3-5" {
		t.Errorf("asked about %s %s", a.file, a.lines)
	}
	w.push("why:0")
	if w.u.area.active.path != "src/util/a.go" {
		t.Error("the line did not open its file")
	}
}

func TestRecall(t *testing.T) {
	w := brainWindow(t, box("a", 0, 300, 100, 50))
	w.u.mapOpen = true
	w.push("side:recall")
	if !w.u.quizzing() || w.u.mapShown() && w.has("map:ok") {
		t.Fatal("the board and its map must not show the answer")
	}
	n := len(w.u.doc.els)
	w.key("R", 0)
	w.drag(200, 500, 300, 600, 0)
	if len(w.u.doc.els) != n {
		t.Error("the hidden board can be drawn on")
	}
	w.typeIn("card:mine", "satınca")
	w.push("recall:show")
	if w.u.quizzing() || w.u.quiz.mine != "satınca" {
		t.Error("the answer is not shown")
	}
	w.push("recall:yes")
	w.sent(`/api/boards/b/recall/q1 {"result":"remembered"}`)
	w.push("recall:show")
	w.typeIn("card:changed", "Kendi kargomuz")
	w.push("recall:fix")
	w.sent(`/api/boards/b/map {"replies":[{"question":"Recall question: Kargo kimin?","answer":"not so any more: Kendi kargomuz"}]}`)
	w.sent(`/api/boards/b/recall/q2 {"result":"later"}`)
	w.push("recall:done")
	if w.u.card != "" {
		t.Error("the card is still open")
	}
}

func TestInvitationOnceADay(t *testing.T) {
	w := window(t, box("a", 0, 300, 100, 50))
	k := knows()
	k["tuning"] = obj{"recall_round": 1, "recall_invite": true}
	w.f.brain = k
	w.u.loadBrain()
	w.settle()
	if w.u.card != "recall" || !w.u.quiz.invite || w.u.quizzing() || len(w.u.quiz.list) != 1 {
		t.Fatalf("no invitation: card %q", w.u.card)
	}
	w.push("recall:later")
	w.u.inviteOn = "b"
	w.settle()
	if w.u.card != "" {
		t.Error("asked twice on one day")
	}
}

func TestReview(t *testing.T) {
	w := brainWindow(t, box("a", 0, 300, 100, 50))
	w.push("side:review")
	if got := w.u.editor("card:f3").Text(); got != "İki depo" {
		t.Errorf("a fact whose decision changed is offered as %q", got)
	}
	w.push("fact:yes:f3")
	w.sent(`/facts/f3 {"action":"accept","text":"İki depo"}`)
	w.typeIn("card:f1", "Bütün fiyatlar KDV dahil")
	w.push("fact:yes:f1")
	w.sent(`/facts/f1 {"action":"accept","text":"Bütün fiyatlar KDV dahil"}`)
	w.push("idle:yes:c")
	w.sent(`/api/boards/c/archive {"archived":true}`)
	w.push("known:f2:x")
	if strings.Contains(w.f.said(), "facts/f2") {
		t.Error("removed without asking")
	}
	w.push("known:f2:yes")
	w.sent(`/facts/f2 {"action":"dismiss"}`)
}

func TestRulesAndGlossary(t *testing.T) {
	w := brainWindow(t, box("a", 0, 300, 100, 50))
	w.push("side:rules")
	w.typeIn("card:r1", "Çok kısa yaz")
	w.push("rule:yes:r1")
	w.sent(`/api/rules/r1 {"action":"accept","rule":{"text":"Çok kısa yaz"}}`)
	w.push("rule:r2")
	w.typeIn("card:r2", "Önce hep çiz")
	w.push("edit:save")
	w.sent(`/api/rules/r2 {"action":"edit","rule":{"text":"Önce hep çiz"}}`)
	w.push("rule:r2:x")
	w.push("rule:r2:yes")
	w.sent(`/api/rules/r2 {"action":"delete"}`)
	w.push("newrule:mark")
	w.push("color:blue")
	w.typeIn("card:meaning", "önemli")
	w.push("newrule:add")
	w.sent(`/api/rules {"kind":"mark","mark":{"color":"blue","meaning":"önemli","symbol":""},"text":"When you draw in blue: önemli"}`)
	w.u.listOf("card:rules").Position.BeforeEnd = true
	w.u.listOf("card:rules").ScrollBy(100)
	w.push("term:yes:t1")
	w.sent(`/api/glossary/t1 {"action":"accept","means":"zaman şeridi"}`)
	w.key(key.NameEscape, 0)
	if w.u.card != "" {
		t.Error("Esc does not close the card")
	}
}

func TestBrainBoard(t *testing.T) {
	w := brainWindow(t, box("a", 0, 300, 100, 50))
	card := func(id string, x, y float64, more obj) obj {
		e := box(id, x, y, 200, 100)
		for k, v := range more {
			e[k] = v
		}
		return e
	}
	w.f.extra["GET /api/brain/scene"] = []any{card("bb:c", 0, 0, nil), card("bk:p:1", 0, 2000, nil), card("bg:p", 300, 0, nil), card("x", 600, 0, obj{"tip": "kanıt", "proof": obj{"board": "b", "elements": []any{"a"}}})}
	before := w.u.view
	open := func() {
		w.push("workspace:brain")
		w.soon("the brain", func() bool { return w.u.brainScene != nil && !w.u.brainFit })
	}
	open()
	n := len(w.u.doc.els)
	w.key("A", key.ModCtrl)
	w.key(key.NameDeleteBackward, 0)
	w.key("R", 0)
	if len(w.u.doc.els) != n || w.u.tool != "select" {
		t.Error("the board behind the brain can be edited")
	}
	click := func(id string) {
		t.Helper()
		b := w.u.brainEls[indexOf(w.u.brainEls, id)].bounds(w.u.measure)
		p := w.u.onScreen(b)
		w.click(float64((p.Min.X+p.Max.X)/2-500), float64((p.Min.Y+p.Max.Y)/2), 0)
	}
	click("bg:p")
	if p := w.u.onScreen(w.u.brainEls[1].bounds(w.u.measure)); !p.In(image.Rect(260, 0, 1700, 900)) {
		t.Error("the button does not show its project: ", p)
	}
	w.key(key.NameEscape, 0)
	if w.u.brainOn || w.u.view != before {
		t.Errorf("Esc: view %v, before %v", w.u.view, before)
	}
	open()
	click("x")
	if w.u.brainOn || !w.u.lit["a"] {
		t.Error("the proof is not shown on its board")
	}
	w.click(400, 700, 0)
	if w.u.lit["a"] {
		t.Error("the mark stays after a click")
	}
	open()
	click("bb:c")
	if w.u.brainOn || w.u.want != "c" {
		t.Error("the card did not open its board")
	}
}

func TestSidebar(t *testing.T) {
	w := brainWindow(t, box("a", 0, 300, 100, 50))
	right := func(id string) {
		p, _ := w.where(id)
		w.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonSecondary, Position: p, Time: w.at}, pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: p, Time: w.at})
		w.settle()
	}
	right("board:c")
	w.soon("the field has the keys", func() bool { return w.u.keysTaken })
	w.u.editor("rename").SetText("Yeni ad")
	w.key(key.NameReturn, 0)
	w.sent(`PATCH /api/boards/c {"title":"Yeni ad"}`)
	if w.u.want != "b" {
		t.Error("the right button opened the board")
	}
	// drag a board onto another project
	a, _ := w.where("board:c")
	b, _ := w.where("project:p2")
	send := func(k pointer.Kind, p f32.Point, bs pointer.Buttons) {
		w.router.Queue(pointer.Event{Kind: k, Source: pointer.Mouse, Buttons: bs, Position: p, Time: w.at})
		w.settle()
	}
	send(pointer.Press, a, pointer.ButtonPrimary)
	send(pointer.Move, a.Add(b).Mul(0.5), pointer.ButtonPrimary)
	send(pointer.Move, b, pointer.ButtonPrimary)
	send(pointer.Release, b, 0)
	w.sent(`PATCH /api/boards/c {"project":"p2"}`)
	if w.u.want != "b" {
		t.Error("dragging opened the board")
	}
	// Esc keeps the old name
	right("project:p")
	w.soon("the field has the keys", func() bool { return w.u.keysTaken })
	w.key(key.NameEscape, 0)
	if w.u.renaming != "" || strings.Contains(w.f.said(), "PATCH /api/projects") {
		t.Error("Esc renamed the project, or the field is still there")
	}
	w.push("project:p")
	if !w.has("board:b") {
		t.Error("the project of the open board hides it")
	}
	w.key("B", key.ModCtrl)
	if w.u.side() != 0 || w.has("board:b") {
		t.Error("Ctrl+B does not close the list")
	}
	w.push("workspace:sidebar")
	if !w.has("board:b") {
		t.Error("the button does not open the list")
	}
}

func TestTour(t *testing.T) {
	w := window(t, box("a", 0, 100, 100, 50), box("b", 300, 100, 100, 50), obj{"id": "r", "type": "arrow", "x": 100.0, "y": 125.0, "points": []any{[]any{0.0, 0.0}, []any{200.0, 0.0}}, "from": "a", "to": "b", "seed": 1.0}, box("c", 3000, 2000, 100, 50))
	w.u.happened(serverEvent{Type: "tour", Board: "b", Tour: &tour{Title: "Akış", Steps: []tourStep{{Text: "Genel"}, {Elements: []string{"a", "b"}, Text: "Soldan sağa"}, {Elements: []string{"c"}, Text: "Uzaktaki"}}}})
	w.push("tour:play")
	p := w.u.play
	if p == nil || p.only != nil {
		t.Fatal("the first step shows the whole board")
	}
	w.key(key.NameRightArrow, 0)
	if p.at != 1 || !p.only["r"] || p.only["c"] {
		t.Errorf("step %d shows %v: the arrow between two of them belongs to it", p.at, p.only)
	}
	wait := func(d time.Duration) { w.now = w.now.Add(d); w.settle() }
	wait(time.Second)
	if r := w.u.onScreen(w.u.doc.find("a").bounds(w.u.measure)).Union(w.u.onScreen(w.u.doc.find("b").bounds(w.u.measure))); !r.In(image.Rect(260, 0, 1700, 900-p.high)) || p.moving {
		t.Error("the step is not in view: ", r)
	}
	if x := w.u.view.z; math.Abs(x-1.25) > 0.001 {
		t.Error("zoom ", x)
	}
	n := len(w.u.doc.els)
	w.key("R", 0)
	w.click(100, 125, 0)
	if len(w.u.doc.els) != n || len(w.u.sel) != 0 || w.u.tool != "select" {
		t.Error("the board can be edited while it is told")
	}
	wait(4 * time.Second)
	if p.at != 2 {
		t.Error("the next step did not come by itself: ", p.at)
	}
	wait(time.Minute)
	if w.u.play == nil || p.at != 2 {
		t.Error("the last step stays")
	}
	w.key(key.NameSpace, 0)
	w.key(key.NameLeftArrow, 0)
	wait(time.Minute)
	if p.at != 1 || p.auto {
		t.Errorf("paused at %d", p.at)
	}
	w.key(key.NameEscape, 0)
	if w.u.play != nil {
		t.Error("Esc does not end it")
	}
}

func TestTourOfTheWholeBoardShowsSuggestions(t *testing.T) {
	w := pencilBoard(t)
	w.f.Lock()
	w.f.pencil = append(w.f.pencil, map[string]any{"op": "put", "element": map[string]any{"id": "far", "type": "rect", "x": 0, "y": 3000, "w": 100, "h": 50, "seed": 1, "author": "claude"}})
	w.f.rev++
	w.f.Unlock()
	w.u.round()
	w.u.happened(serverEvent{Type: "tour", Board: "b", Tour: &tour{Title: "Akış", Steps: []tourStep{{Text: "Genel"}}}})
	w.push("tour:play")
	w.now = w.now.Add(time.Second)
	w.settle()
	_, _, _, bottom := w.u.tourPlace()
	if y := 3050*w.u.view.z + w.u.view.y; y > bottom {
		t.Errorf("the suggestion ends at %.0f, below the card at %.0f", y, bottom)
	}
}

func TestArrivals(t *testing.T) {
	w := window(t, box("a", 0, 300, 100, 50))
	w.f.Lock()
	w.f.els = append(w.f.els, box("n1", 200, 300, 50, 50), obj{"id": "n2", "type": "arrow", "x": 100.0, "y": 125.0, "points": []any{[]any{0.0, 0.0}, []any{100.0, 0.0}}, "seed": 1.0}, box("n3", 300, 300, 50, 50))
	w.f.rev++
	w.f.Unlock()
	w.u.happened(serverEvent{Type: "ops", Board: "b", Origin: "claude"})
	w.u.round()
	w.frame()
	if n := len(w.u.scene.items); len(w.u.doc.els) != 4 || n != 2 {
		t.Fatalf("%d elements, %d of them drawn at once", len(w.u.doc.els), n)
	}
	if !w.u.coming("n2") || !w.u.coming("n3") {
		t.Error("arrows come after the shapes")
	}
	w.now = w.now.Add(3 * time.Second)
	w.settle()
	if len(w.u.scene.items) != 4 {
		t.Error("not all have arrived: ", len(w.u.scene.items))
	}
}

func TestGhosts(t *testing.T) {
	w := window(t, box("a", 0, 300, 100, 50))
	w.f.extra = obj{"GET /api/boards/b/suggest": []any{obj{"elements": []any{box("g1", 200, 300, 100, 50)}}, obj{"elements": []any{box("g2", 200, 400, 100, 50)}}}}
	w.double(50, 325)
	w.write("Stok")
	w.click(400, 700, 0)
	w.u.round()
	w.soon("the offers", func() bool { return len(w.u.ghosts) == 2 })
	w.settle()
	if len(w.u.doc.els) != 1 || len(w.u.scene.items) != 3 {
		t.Error("the offers are not only drawn")
	}
	w.key(key.NameTab, 0)
	if w.u.doc.find("g1") == nil || !w.u.sel["g1"] {
		t.Fatal("Tab does not take the first offer")
	}
	w.u.round()
	w.soon("more offers", func() bool { return len(w.u.ghosts) == 2 })
	w.settle()
	w.click(250, 425, 0)
	if w.u.doc.find("g2") == nil {
		t.Error("a click does not take the offer")
	}
	w.u.round()
	w.soon("more offers", func() bool { return len(w.u.ghosts) == 2 })
	w.settle()
	w.key(key.NameEscape, 0)
	if len(w.u.ghosts) != 0 || !w.u.sel["g2"] {
		t.Error("Esc only drops the offers")
	}
}

func TestCodeStates(t *testing.T) {
	a := box("a", 0, 300, 100, 50)
	a["code"] = obj{"file": "src/main.go", "lines": []any{3.0, 5.0}}
	w := window(t, a)
	w.f.Lock()
	w.f.extra = obj{"GET /api/boards/b/code": obj{"code": obj{"a": obj{"state": "changed", "lines": []any{7, 9}}}},
		"GET /api/boards/b/code/a": obj{"file": "src/main.go", "state": "ok", "link": []any{7, 8}, "base": "HEAD", "changed": []any{8}, "removed": []any{obj{"before": 8, "lines": []any{"	eski"}}}, "parts": []any{obj{"start": 6, "lines": []any{"func main() {", "	run()", "}"}}}}}
	w.f.Unlock()
	was := &w.u.doc.els[0].prims[0]
	w.u.mu.Lock()
	w.u.loadStates()
	w.u.mu.Unlock()
	w.soon("the state", func() bool { return w.u.p.states["a"].State == "changed" })
	w.settle()
	if &w.u.doc.els[0].prims[0] == was {
		t.Error("the mark was not drawn again")
	}
	w.click(50, 325, 0)
	w.push("act:code")
	w.soon("the code", func() bool { return w.u.linkOpen != nil })
	w.push("card:close")
}

func TestTalk(t *testing.T) {
	w := window(t, box("a", 0, 300, 100, 50))
	w.f.extra = obj{"GET /api/boards/b/speech": []any{}, "POST /api/boards/b/speech": obj{"speech": obj{"id": "s1", "text": "bu stok", "elements": []any{"a"}}, "where": "Stok", "known": []any{obj{"name": "stok", "boards": 2}}}}
	w.push("talk:open")
	w.soon("the field has the keys", func() bool { return w.u.keysTaken })
	w.router.Queue(key.EditEvent{Text: "bu stok"})
	w.settle()
	w.sent(`/speech {"speaking":true}`)
	w.mouse(pointer.Move, 50, 325, 0)
	w.now = w.now.Add(time.Second)
	w.settle()
	w.key(key.NameReturn, 0)
	w.soon("the sentence", func() bool { return len(w.u.talk.lines) == 1 })
	if s := w.f.said(); !strings.Contains(s, `"pointed":["a"]`) || !strings.Contains(s, `"text":"bu stok"`) {
		t.Error("sent: ", s)
	}
	w.u.happened(serverEvent{Type: "speech", Board: "b", Reply: "Anladım"})
	w.push("talk:line0:fix")
	w.typeIn("talk:edit", "")
	w.push("talk:save")
	w.sent(`/speech {"id":"s1","text":""}`)
	w.soon("only the answer is left", func() bool { return len(w.u.talk.lines) == 1 && w.u.talk.lines[0].reply == "Anladım" })
	w.push("talk:close")
	w.sent(`/speech {"end":true}`)
}

func TestTalkStaysHereInTrials(t *testing.T) {
	w := window(t, box("a", 0, 300, 100, 50))
	w.f.extra = obj{"POST /api/boards/b/speech": obj{}}
	w.u.quiet = true
	w.push("talk:open")
	w.typeIn("talk", "Claude, bunu çiz")
	w.u.mu.Lock()
	w.u.sayIt()
	w.u.mu.Unlock()
	w.soon("the refusal", func() bool { return w.u.talk.trouble != "" })
	if strings.Contains(w.f.said(), "/speech") {
		t.Error("a trial sent a sentence to the server")
	}
}

// what is exported must look like the board
func TestExport(t *testing.T) {
	a := box("a", 0, 100, 160, 80)
	a["label"], a["fill"], a["fillStyle"] = "Sipariş & stok", "#a5d8ff", "solid"
	w := window(t, a, obj{"id": "e", "type": "ellipse", "x": 300.0, "y": 90.0, "w": 120.0, "h": 90.0, "seed": 3.0, "stroke": "#e03131", "opacity": 0.5}, box("far", 2000, 100, 100, 50))
	w.f.extra = obj{"POST /api/mermaid": obj{"text": "flowchart LR", "kind": "flowchart"}}
	w.u.doc.tour = &tour{Title: "Akış", Steps: []tourStep{{Elements: []string{"a"}, Text: "Önce </script> sipariş"}}}
	w.u.doc.title = `Tahta <1>`
	w.u.choose("a", "e")
	w.settle()
	x := w.u.toExport()
	if len(x.els) != 2 || x.w != 420+48 {
		t.Fatalf("%d elements, %v wide", len(x.els), x.w)
	}
	png := x.picture()
	if png.Rect.Dx() != 936 {
		t.Error("the picture is ", png.Rect.Dx(), " wide: twice the board")
	}
	again := &list{alpha: 1}
	if !w.u.p.svg(again, x.svg(), x.w, x.h) {
		t.Fatal("the SVG cannot be read")
	}
	other := image.NewRGBA(png.Rect)
	draw.Draw(other, other.Rect, image.White, image.Point{}, draw.Src)
	(&scene{items: []item{{prims: again.prims, x1: 1e6, y1: 1e6}}}).draw(other, 2, 0, 0)
	bad := 0
	for i := range png.Pix {
		if d := int(png.Pix[i]) - int(other.Pix[i]); d > 40 || d < -40 {
			bad++
		}
	}
	if share := float64(bad) / float64(len(png.Pix)); share > 0.002 {
		t.Errorf("%.2f %% of the SVG differs from the picture", share*100)
	}
	page := x.page(time.Date(2026, 12, 24, 10, 0, 0, 0, time.Local))
	for _, s := range []string{"<title>Tahta &lt;1&gt;", "24 December 2026", "▶ Walkthrough", `\u003c/script\u003e`} {
		if !strings.Contains(page, s) {
			t.Error("the page lacks ", s)
		}
	}
	if strings.Contains(page, "{{") {
		t.Error("a place in the page was not filled in")
	}
	dir, text := t.TempDir(), ""
	w.u.out = outlets{file: func(_ uintptr, name, ext, _ string) string { return filepath.Join(dir, name+"."+ext) }, text: func(s string) { text = s }, picture: func(image.Image) { text = "picture" }}
	for id, done := range map[string]func() bool{"copy": func() bool { return text == "picture" }, "mermaid": func() bool { return text == "flowchart LR" },
		"svg": func() bool { _, err := os.Stat(filepath.Join(dir, "Tahta -1-.svg")); return err == nil }} {
		w.push("cmd:export")
		w.push("export:" + id)
		w.soon(id, done)
	}
}

func TestPictureForClipboard(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 3, 2))
	for i := range img.Pix {
		img.Pix[i] = uint8(i * 9)
		if i%4 == 3 {
			img.Pix[i] = 255
		}
	}
	got, _ := decodeDIB(encodeDIB(img)).(*image.RGBA)
	if got == nil || string(got.Pix) != string(img.Pix) {
		t.Error("the bitmap reads back differently")
	}
}

// A computer without a sound device or with a broken voice: say tells it, so that a tour gives the time to read instead.
func TestVoiceThatCannotSpeak(t *testing.T) {
	v := &voice{looked: true, id: `HKEY_LOCAL_MACHINE\SOFTWARE\Sketchback\No such voice`}
	spoken := make(chan bool, 1)
	v.say("one two three", func(ok bool) { spoken <- ok })
	select {
	case ok := <-spoken:
		if ok {
			t.Error("a voice that is not there has spoken")
		}
	case <-time.After(10 * time.Second):
		t.Error("it does not say that it cannot speak")
	}

	w := window(t, box("a", 0, 100, 100, 50))
	w.u.happened(serverEvent{Type: "tour", Board: "b", Tour: &tour{Title: "Akış", Steps: []tourStep{{Text: "Genel"}, {Text: "Son"}}}})
	w.u.look.ReadAloud, w.u.voice.looked, w.u.voice.id = true, true, v.id
	start := time.Now()
	w.push("tour:play")
	w.soon("the time of the next step", func() bool { return w.u.play != nil && (w.u.play.at > 0 || !w.u.play.next.IsZero()) })
	if p := w.u.play; p.at > 0 || p.next.Sub(start) < 3*time.Second {
		t.Error("nobody can read the step: the next one comes after ", p.next.Sub(start))
	}
}

// Speaks without a sound; the machine may lack a voice of the language, any will do here.
func TestVoice(t *testing.T) {
	id := voiceNamed("enus")
	if id == "" {
		id = voiceNamed("trtr")
	}
	if id == "" {
		t.Skip("no voice is installed")
	}
	if n, _, _ := syscall.NewLazyDLL("winmm.dll").NewProc("waveOutGetNumDevs").Call(); n == 0 { // the machines of GitHub
		t.Skip("no sound device")
	}
	start := time.Now()
	if err := speakText(id, "one two three", 0, func() bool { return true }); err != nil {
		t.Fatal("the voice does not speak: ", err)
	}
	full := time.Since(start)
	if full < 200*time.Millisecond {
		t.Error("it did not wait until everything was said: ", full)
	}
	start = time.Now()
	_ = speakText(id, strings.Repeat("one two three ", 30), 0, func() bool { return time.Since(start) < 200*time.Millisecond })
	if d := time.Since(start); d > 2*time.Second {
		t.Error("it does not stop: ", d)
	}
}
