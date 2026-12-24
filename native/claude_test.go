package main

import (
	"fmt"
	"image"
	"image/draw"
	"math"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
)

// push presses the button with this id, wherever it lies.
func (w *testWindow) push(id string) {
	w.Helper()
	w.settle()
	p, ok := w.where(id)
	if !ok {
		w.Fatalf("no button %q in the window", id)
	}
	w.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: p, Time: w.at},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: p, Time: w.at})
	w.at += time.Second
	w.settle()
}

// where puts the mouse on the middle of the button.
func (w *testWindow) where(id string) (f32.Point, bool) {
	for _, n := range w.router.AppendSemantics(nil) {
		if n.Desc.Label == id {
			b := n.Desc.Bounds
			p := f32.Pt(float32(b.Min.X+b.Max.X)/2, float32(b.Min.Y+b.Max.Y)/2)
			w.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: p, Time: w.at})
			w.frame()
			if !w.u.clickable(id).Hovered() {
				w.Errorf("button %q at %v is covered", id, p)
			}
			return p, true
		}
	}
	return f32.Point{}, false
}

// typeIn writes into a text field of a card.
func (w *testWindow) typeIn(id, s string) {
	w.settle()
	w.u.editor(id).SetText(s)
	w.settle()
}

// soon waits for something the background does.
func (w *testWindow) soon(what string, ok func() bool) {
	w.Helper()
	for range 200 {
		w.u.mu.Lock()
		done := ok()
		w.u.mu.Unlock()
		if done {
			return
		}
		time.Sleep(10 * time.Millisecond)
		w.frame()
	}
	w.Fatal("never happened: ", what)
}

func TestChat(t *testing.T) {
	w := window(t, box("a", 100, 100, 100, 50))
	w.f.chat = map[string]any{"display": []any{map[string]any{"role": "user", "text": "Merhaba"}, map[string]any{"role": "tool", "text": "çizdi"}, map[string]any{"role": "tool", "text": "çizdi"},
		map[string]any{"role": "assistant", "text": "**Çizdim**: main.go dosyasına bak"}}, "running": false}
	w.u.loadClaude("b")
	if n := len(w.u.chat.entries); n != 3 || w.u.chat.entries[1].n != 2 {
		t.Fatalf("chat: %+v", w.u.chat.entries)
	}
	w.push("chat:open")
	if w.u.right() != 360 {
		t.Fatal("the panel did not open")
	}
	w.soon("the field has the keys", func() bool { return w.u.keysTaken })
	w.router.Queue(key.EditEvent{Text: "Rengi değiştir"})
	w.settle()
	w.key("R", 0) // writing must not change the tool
	if w.u.tool != "select" {
		t.Error("a letter typed into the chat chose the tool ", w.u.tool)
	}
	w.key(key.NameReturn, 0)
	w.soon("the message is sent", func() bool { return strings.Contains(w.f.said(), `/api/boards/b/chat {"text":"Rengi değiştir"}`) })
	if s := w.u.editor("chat").Text(); s != "" {
		t.Errorf("still in the field: %q", s)
	}
	say := func(kind, text string) { w.u.happened(serverEvent{Type: "chat", Board: "b", Kind: kind, Text: text}) }
	say("user", "Rengi değiştir")
	say("model", "claude-haiku-5-5 · kısa istek")
	say("delta", "Bakı")
	say("delta", "yorum")
	w.settle()
	if !w.u.chat.running || w.u.chat.live != "Bakıyorum" || len(w.u.work) != 1 {
		t.Errorf("while Claude works: %+v, strip %+v", w.u.chat, w.u.work)
	}
	w.push("route:4opus")
	w.soon("the model is taught", func() bool {
		return strings.Contains(w.f.said(), `/api/routes {"model":"opus","text":"Rengi değiştir"}`)
	})
	w.push("chat:send") // stops while Claude works
	w.soon("Claude is stopped", func() bool { return strings.Contains(w.f.said(), "/chat/stop") })
	say("assistant", "Bakıyorum")
	say("done", "")
	if w.u.chat.running || w.u.chat.live != "" || len(w.u.work) != 0 {
		t.Errorf("after Claude finished: %+v, strip %+v", w.u.chat, w.u.work)
	}
	w.push("chat:new")
	w.push("chat:reset")
	w.soon("a new conversation", func() bool { return strings.Contains(w.f.said(), "DELETE /api/boards/b/chat") })
}

func TestPermission(t *testing.T) {
	w := window(t)
	w.f.work = []any{map[string]any{"board": "c", "title": "Öteki", "step": "okudu"}}
	w.u.loadClaude("b")
	w.settle()
	ask := serverEvent{Type: "chat", Board: "b", Kind: "permission", ID: "p1", Tool: "dosya düzenlemek istiyor", Text: "main.go", Files: true, Diff: []string{"-eski", "+yeni"}}
	w.u.happened(ask)
	w.push("strip:yes")
	w.soon("the strip answers", func() bool { return strings.Contains(w.f.said(), `permission/p1 {"allow":true,"always":false}`) })
	w.u.openChat(true)
	w.push("perm:always:p1")
	w.soon("the card answers", func() bool { return strings.Contains(w.f.said(), `permission/p1 {"allow":true,"always":true}`) })
	w.push("perm:no:p1")
	w.soon("the card refuses", func() bool { return strings.Contains(w.f.said(), `permission/p1 {"allow":false,"always":false}`) })
	w.u.happened(serverEvent{Type: "chat", Board: "b", Kind: "permission-done", ID: "p1"})
	if len(w.u.chat.perms) != 0 {
		t.Error("the card stays after the answer")
	}
	w.u.happened(serverEvent{Type: "chat", Board: "b", Kind: "done"})
	w.push("strip:go")
	if w.u.want != "c" {
		t.Error("the strip did not lead to the other board")
	}
}

func TestGate(t *testing.T) {
	w := window(t, box("a", 0, 200, 300, 200), box("b2", 400, 200, 300, 200))
	w.u.happened(serverEvent{Type: "gate", Board: "b", Gate: &gate{ID: "g1", Question: "Başlayayım mı?", Elements: []string{"a"}}})
	w.settle()
	w.where("gate:yes")
	w.settle()
	if !w.u.lit["a"] || w.u.lit["b2"] {
		t.Errorf("over the card the plan must light up: %v", w.u.lit)
	}
	w.typeIn("gate:g1", "Kısalt")
	w.push("gate:revise")
	w.soon("the correction", func() bool {
		return strings.Contains(w.f.said(), `/gate {"answer":"revise","id":"g1","note":"Kısalt"}`)
	})
	if w.u.gate != nil {
		t.Error("the card stays after the answer")
	}
	// a choice, still open on the server when the board is loaded
	w.f.Lock()
	w.f.gate = map[string]any{"id": "g2", "question": "Hangisi?", "options": []any{map[string]any{"id": "a", "label": "A · Liste"}, map[string]any{"id": "b2", "label": "B · Tablo"}}}
	w.f.rev++
	w.f.Unlock()
	w.u.round()
	w.settle()
	if w.u.gate == nil || w.u.gate.ID != "g2" {
		t.Fatal("the open question was not shown")
	}
	for _, id := range []string{"a", "b2"} { // every design is in sight
		r := w.u.onScreen(w.u.doc.find(id).bounds(w.u.measure))
		if r.Min.X < 260 || r.Max.X > 1700 || r.Min.Y < 60 || r.Max.Y > 720 {
			t.Errorf("design %s lies at %v", id, r)
		}
	}
	w.push("gate:badge:b2")
	w.soon("the choice", func() bool { return strings.Contains(w.f.said(), `/gate {"answer":"pick:b2","id":"g2","note":""}`) })
	w.u.round()
	if w.u.gate != nil {
		t.Error("an answered question came back")
	}
}

func brainWith(m map[string]any, stale, asked bool) any {
	b := map[string]any{"id": "b", "stale": stale, "asked": asked}
	if m != nil {
		b["map"] = m
	}
	return map[string]any{"projects": []any{map[string]any{"boards": []any{b}}}}
}

func TestMap(t *testing.T) {
	w := window(t, box("a", 0, 100, 100, 50))
	w.f.brain = brainWith(nil, false, false)
	w.u.loadClaude("b")
	w.push("map:button")
	w.soon("the request", func() bool { return strings.Contains(w.f.said(), `/map {"replies":[]}`) && w.u.sending == "" })
	clash := map[string]any{"text": "Satış stoku düşürür", "fit": "conflicts", "against": "Stok elle düşer"}
	w.f.Lock()
	w.f.brain = brainWith(map[string]any{"summary": "Stok akışı", "mapped": "2026-12-24T10:00:00.1234567+03:00", "unsure": []any{"Kargo kim?"},
		"reading": []any{map[string]any{"text": "Stok satışı besler", "elements": []any{"a"}, "fit": "new"}, clash}}, false, false)
	w.f.Unlock()
	w.u.loadBrain()
	w.settle()
	if !w.u.mapShown() || w.u.mapPhase() != "fresh" {
		t.Fatalf("a new map must open the card: phase %s", w.u.mapPhase())
	}
	w.where("map:read0")
	w.settle()
	if !w.u.lit["a"] {
		t.Error("the elements of a reading do not light up")
	}
	w.push("map:new0")
	w.typeIn("map:Kargo kim?", "Dış firma")
	w.push("map:send")
	w.soon("the answers", func() bool {
		s := w.f.said()
		return strings.Contains(s, `{"question":"Contradiction: new \"Satış stoku düşürür\" ↔ earlier \"Stok elle düşer\"","answer":"the new one holds"}`) && strings.Contains(s, `{"question":"Kargo kim?","answer":"Dış firma"}`) && w.u.sending == ""
	})
	w.f.Lock()
	w.f.brain = brainWith(map[string]any{"summary": "Stok akışı", "mapped": "2026-12-24T10:05:00.7654321+03:00"}, false, false)
	w.f.Unlock()
	w.u.loadBrain()
	if len(w.u.picks) != 0 || w.u.editors["map:Kargo kim?"] != nil {
		t.Error("old answers stay on the new map")
	}
	w.push("map:ok")
	w.soon("the confirmation", func() bool {
		return strings.Contains(w.f.said(), `/map/confirm {"mapped":"2026-12-24T10:05:00.7654321+03:00"}`)
	})
	w.u.round()
	w.click(50, 100, 0)
	w.key(key.NameRightArrow, 0)
	if w.u.mapPhase() != "stale" {
		t.Error("after an edit the map is ", w.u.mapPhase())
	}
}

// Nothing of a trial window reaches Claude.
func TestQuiet(t *testing.T) {
	w := window(t, box("a", 0, 100, 100, 50))
	w.u.quiet = true
	w.f.brain = brainWith(nil, false, false)
	w.u.loadClaude("b")
	w.push("map:button")
	w.soon("the mapping is refused", func() bool { return w.u.mapError != "" })
	w.u.openChat(true)
	w.typeIn("chat", "Merhaba")
	w.push("chat:send")
	w.soon("the chat is refused", func() bool { return len(w.u.chat.entries) == 1 && w.u.chat.entries[0].Role == "error" })
	w.u.happened(serverEvent{Type: "chat", Board: "b", Kind: "permission", ID: "p1", Tool: "komut"})
	w.push("perm:yes:p1")
	w.soon("the permission is refused", func() bool { return len(w.u.chat.entries) == 2 })
	w.u.happened(serverEvent{Type: "gate", Board: "b", Gate: &gate{ID: "g1", Question: "?"}})
	w.push("gate:yes")
	w.soon("the approval is refused", func() bool { return w.u.gateError != "" })
	if s := w.f.said(); s != "" {
		t.Error("sent: ", s)
	}
}

func pencilBoard(t *testing.T) *testWindow {
	w := window(t, box("a", 0, 100, 100, 50), box("old", 0, 300, 100, 50))
	w.f.Lock()
	w.f.pencil = []map[string]any{
		{"op": "put", "element": map[string]any{"id": "n", "type": "rect", "x": 300, "y": 100, "w": 100, "h": 50, "seed": 1, "author": "claude", "label": "Yeni"}},
		{"op": "put", "element": map[string]any{"id": "r", "type": "arrow", "x": 100, "y": 125, "points": []any{[]any{0, 0}, []any{200, 0}}, "from": "a", "to": "n", "seed": 1, "author": "claude"}},
		{"op": "update", "id": "a", "props": map[string]any{"label": "Sipariş"}},
		{"op": "remove", "id": "old"}}
	w.f.rev++
	w.f.Unlock()
	w.u.round()
	w.settle()
	if len(w.u.doc.pencil) != 4 || len(w.u.doc.els) != 2 {
		t.Fatalf("%d suggestions, %d elements", len(w.u.doc.pencil), len(w.u.doc.els))
	}
	return w
}

func TestPencil(t *testing.T) {
	w := pencilBoard(t)
	if p := w.u.pale(); len(p) != 4 || !w.u.layer.faint["a"] || !w.u.layer.faint["old"] {
		t.Fatalf("in pencil: %d, faint %v", len(p), w.u.layer.faint)
	}
	left := func() string { return strings.Join(suggestedIDs(w.u.doc.pencil), " ") }
	w.click(200, 125, 0) // the arrow brings the shape it leads to
	w.key(key.NameReturn, 0)
	if left() != "a old" || w.u.doc.find("n") == nil || w.u.doc.find("r") == nil {
		t.Fatalf("after taking the arrow: left %q", left())
	}
	w.u.round()
	w.f.Lock()
	if len(w.f.pencil) != 2 || len(w.f.els) != 4 {
		t.Errorf("on the server: %d suggestions, %d elements", len(w.f.pencil), len(w.f.els))
	}
	w.f.Unlock()
	w.key("Z", key.ModCtrl)
	if len(w.u.doc.pencil) != 4 || len(w.u.doc.els) != 2 {
		t.Fatalf("undo: left %q, %d elements", left(), len(w.u.doc.els))
	}
	w.u.round()
	w.f.Lock()
	if len(w.f.pencil) != 4 || len(w.f.els) != 2 {
		t.Errorf("undone on the server: %d suggestions, %d elements", len(w.f.pencil), len(w.f.els))
	}
	w.f.Unlock()
	w.push("suggest:old2") // ✕: the element stays
	if w.u.doc.find("old") == nil || strings.Contains(left(), "old") {
		t.Errorf("dropping a removal: left %q", left())
	}
	w.click(350, 100, 0)
	w.key(key.NameDeleteForward, 0) // Delete drops what is selected in pencil; the arrow to it goes along
	if left() != "a" {
		t.Errorf("after dropping the new shape: left %q", left())
	}
	w.push("pencil:yes")
	if left() != "" || w.u.doc.find("a").Label != "Sipariş" || w.u.doc.find("a").raw["claim"] != "kept" {
		t.Errorf("after taking all: left %q, a = %v", left(), w.u.doc.find("a").data())
	}
	w.u.round()
	rev := w.f.rev
	w.u.round()
	if w.f.rev != rev || !w.u.doc.unsent().empty() {
		t.Error("the window keeps saving")
	}
}

// What is in pencil is pale, pictures too, and no card hides another.
func TestPencilLooks(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 10, 10))
	draw.Draw(img, img.Rect, image.Black, image.Point{}, draw.Src)
	for _, c := range []struct {
		alpha float64
		want  uint8
	}{{1, 0}, {0.5, 127}} {
		l := &list{alpha: c.alpha}
		l.add(prim{kind: 'I', img: img, size: 10})
		s := &scene{items: []item{{"i", l.prims, 0, 0, 0, 0, 100, 100}}}
		dst := image.NewRGBA(image.Rect(0, 0, 100, 100))
		draw.Draw(dst, dst.Rect, image.White, image.Point{}, draw.Src)
		s.draw(dst, 1, 0, 0)
		if got := dst.RGBAAt(50, 50).R; got < c.want || got > c.want+2 {
			t.Errorf("a black picture at opacity %v is %d, want %d", c.alpha, got, c.want)
		}
	}
	w := pencilBoard(t)
	w.u.happened(serverEvent{Type: "gate", Board: "b", Gate: &gate{ID: "g1", Question: "?"}})
	w.settle()
	w.where("suggest:all") // fails when it is covered
	w.where("gate:yes")
}

// The event stream: Claude draws, asks for a picture and leads to another board.
func TestEventStream(t *testing.T) {
	w := window(t, box("a", 0, 100, 100, 50))
	go w.u.listen()
	go w.u.link()
	w.soon("the window joins", func() bool { return w.u.live && w.u.settings != nil })
	w.f.Lock()
	w.f.els = append(w.f.els, box("c1", 300, 100, 100, 50))
	w.f.rev++
	rev := w.f.rev
	w.f.Unlock()
	w.f.tell("b", map[string]any{"type": "ops", "board": "b", "origin": "claude", "rev": rev, "ops": []any{map[string]any{"op": "put"}}})
	w.soon("Claude's box appears", func() bool { return w.u.doc.find("c1") != nil })
	w.f.tell("b", map[string]any{"type": "snapshot", "board": "b", "req": "r1", "size": 800, "source_version": fmt.Sprint("v", rev)})
	w.soon("the picture", func() bool { return strings.Contains(w.f.said(), "snapshot r1 800×") })
	w.f.tell("b", map[string]any{"type": "snapshot", "board": "b", "req": "r2", "source_version": "another"})
	w.soon("no picture of another version", func() bool { return strings.Contains(w.f.said(), "snapshot r2 0×0") })
	w.f.tell("b", map[string]any{"type": "focus", "board": "c"})
	w.soon("the other board opens", func() bool { return w.u.doc.id == "c" })
	w.soon("on its own stream", func() bool {
		w.f.Lock()
		defer w.f.Unlock()
		return w.f.streams["c"] != nil
	})
}

func TestSameChartsAsBefore(t *testing.T) {
	labels := []string{"Satış\nOcak | 4\nŞubat | 7\nMart | 5", "Gelir gider\n | Gelir | Gider\nOcak ayı sonu | 1.250 | 900,5\nŞubat | 1.480 | %40\nMart | x | 1.100", "Eksi\nA | -4\nB | 7,25\nC | 0",
		"\nTek 12", "Yalnız başlık", "Nokta\n | Fiyat | Puan\nA | 10 | 3\nB | 12 | 3,2\nC | 40 | 9\nD | 11 | 3,1", "Büyük\nBir | 95000\nİki | 99000,125\nÜç | 97000", "Sıfır\nA | 0\nB | 0", "Boş\nA | yok\nB | yok"}
	r := rand.New(rand.NewPCG(3, 3))
	for range 30 {
		s, n := "Rastgele", 1+r.IntN(3)
		for i := range 1 + r.IntN(14) {
			s += fmt.Sprintf("\nAd %d uzun", i)
			for range n {
				s += fmt.Sprintf(" | %d", r.IntN(4000)-600)
			}
		}
		labels = append(labels, s)
	}
	setLanguage(langTurkish) // the records were made in Turkish: 1.250 is one thousand two hundred and fifty
	defer setLanguage(langEnglish)
	var in []map[string]any
	for _, kind := range []string{"bar-chart", "row-chart", "stacked-chart", "line-chart", "pie-chart", "scatter-chart"} {
		for i, l := range labels {
			stroke := "#1e1e1e"
			if i%2 == 1 {
				stroke = "#e03131"
			}
			in = append(in, map[string]any{"type": "rect", "shape": kind, "x": 0, "y": 0, "w": 300 + 40*(i%5), "h": 280, "label": l, "fontSize": 14, "stroke": stroke, "strokeWidth": 2})
		}
	}
	var js []struct{ Marks, Texts [][]any }
	recorded(t, "charts", &js)
	if len(js) != len(in) {
		t.Fatalf("%d charts, %d records", len(in), len(js))
	}
	near := func(a float64, b any) bool {
		v, ok := b.(float64)
		if b == nil { // JSON has no NaN
			return math.IsNaN(a)
		}
		return ok && math.Abs(a-v) < 0.01
	}
	for i, d := range in {
		got, want := chart(newElement(d, fakeMeasure), fakeMeasure), js[i]
		if len(got.marks) != len(want.Marks) || len(got.texts) != len(want.Texts) {
			t.Errorf("%s %q: %d marks and %d texts, want %d and %d", d["shape"], d["label"], len(got.marks), len(got.texts), len(want.Marks), len(want.Texts))
			continue
		}
		for k, m := range got.marks {
			o := want.Marks[k]
			ps, same := o[1].([]any), m.kind == o[0] && m.stroke == o[2] && m.fill == o[3]
			for j, p := range m.pts {
				same = same && len(ps) == 2*len(m.pts) && near(p[0], ps[2*j]) && near(p[1], ps[2*j+1])
			}
			if !same {
				t.Fatalf("%s %q mark %d: %+v, want %v", d["shape"], d["label"], k, m, o)
			}
		}
		for k, x := range got.texts {
			if o := want.Texts[k]; x.s != o[0] || !near(x.x, o[1]) || !near(x.y, o[2]) || !near(x.size, o[3]) || x.c != o[4] || x.align != o[5] {
				t.Fatalf("%s %q text %d: %+v, want %v", d["shape"], d["label"], k, x, o)
			}
		}
	}
}
