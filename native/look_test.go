package main

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"gioui.org/gpu/headless"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
)

// TestLook photographs the window at work with the real renderer, for a person to look at:
// NATIVE_SHOTS=<folder> go test -run Look; NATIVE_LANG=tr in Turkish, NATIVE_SCALE=1.4 as on a small screen
func TestLook(t *testing.T) {
	dir := os.Getenv("NATIVE_SHOTS")
	if dir == "" {
		t.Skip("NATIVE_SHOTS is not set")
	}
	w := window(t, box("a", 100, 200, 160, 80), box("b", 500, 200, 160, 80))
	shoot := w.camera(dir)
	w.key("A", 0)
	w.drag(180, 240, 580, 240, 0)
	w.double(160, 240)
	w.write("Sunucu")
	shoot("label-typing")
	w.key(key.NameEscape, 0)
	shoot("label-done")
	w.key("T", 0)
	w.click(100, 400, 0)
	w.write("Merhaba tuval,\nikinci satır")
	shoot("text-typing")
	w.key(key.NameEscape, 0)
	shoot("text-done")
	w.u.quiet = true
	w.key("N", 0)
	w.click(500, 400, 0)
	w.write("Burası neden böyle?\nBir satır daha")
	shoot("note-typing")
	w.key(key.NameEscape, 0)
	shoot("note-done")
	w.key("R", 0)
	w.u.style["shape"] = "table"
	w.drag(800, 200, 1060, 300, 0)
	w.write("Siparişler\nid int PK\nmüşteri_id int FK")
	shoot("table-typing")
	w.key(key.NameEscape, 0)
	shoot("table-done")
	w.key(key.NameEscape, 0)
	w.mouse(pointer.Press, 60, 160, 0)
	w.mouse(pointer.Move, 700, 500, 0)
	shoot("marquee")
	w.mouse(pointer.Release, 700, 500, 0)
	shoot("many")
	m, _ := parseSTL(cube())
	w.u.keep(map[string]any{"x.stl": m})
	w.u.openModel(newElement(map[string]any{"id": "m", "type": "rect", "shape": "model", "src": "x.stl", "label": "Küp", "size": []any{10.0, 10.0, 10.0}}, w.u.measure))
	shoot("model")
}

// camera photographs the window with the real renderer.
func (w *testWindow) camera(dir string) func(name string) {
	gpu, err := headless.NewWindow(1700, 900)
	if err != nil {
		w.Skip(err)
	}
	w.Cleanup(gpu.Release)
	if s, err := strconv.ParseFloat(os.Getenv("NATIVE_SCALE"), 32); err == nil {
		w.scale = float32(s)
	}
	if lang := os.Getenv("NATIVE_LANG"); lang != "" {
		setLanguage(lang)
		w.Cleanup(func() { setLanguage(langEnglish) })
	}
	return func(name string) {
		w.Helper()
		for range 3 { // the tiles are drawn by other goroutines
			w.settle()
			time.Sleep(60 * time.Millisecond)
		}
		if err := gpu.Frame(&w.ops); err != nil {
			w.Fatal(err)
		}
		img := image.NewRGBA(image.Rect(0, 0, 1700, 900))
		if err := gpu.Screenshot(img); err != nil {
			w.Fatal(err)
		}
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			w.Fatal(err)
		}
		defer f.Close()
		_ = png.Encode(f, img)
	}
}

// TestLookClaude does the same for the chat and the cards.
func TestLookClaude(t *testing.T) {
	dir := os.Getenv("NATIVE_SHOTS")
	if dir == "" {
		t.Skip("NATIVE_SHOTS is not set")
	}
	w := pencilBoard(t)
	shoot := w.camera(dir)
	entry := func(role, text string) map[string]any { return map[string]any{"role": role, "text": text} }
	w.f.chat = map[string]any{"running": true, "display": []any{entry("user", "Stok ekranını iki sütuna böl"), entry("model", "claude-sonnet-5-6 · çizim işi"), entry("tool", "tahtaya baktı"), entry("tool", "çizdi"), entry("tool", "çizdi"),
		entry("assistant", "**İki sütun** oldu: solda liste, sağda ayrıntı.\n\nDosyası `stock_view.go`; istersen genişliği de değiştiririm, şu an ikisi eşit."), entry("error", "Bağlantı koptu, yeniden dene")},
		"permissions": []any{map[string]any{"id": "p1", "tool": "dosya düzenlemek istiyor", "detail": "stock_view.go", "files": true, "diff": []any{"-width := 320", "+width := 480", "+	columns := 2"}}}}
	w.f.work = []any{map[string]any{"board": "b", "title": "Tahta", "step": "çizdi", "permissions": []any{map[string]any{"id": "p1", "tool": "dosya düzenlemek istiyor", "detail": "C:\\proje\\stock_view.go"}}}}
	w.f.brain = brainWith(nil, false, false)
	w.u.loadClaude("b")
	shoot("pencil")
	w.where("suggest:n0")
	shoot("pencil-hover")
	w.push("chat:open")
	shoot("chat")
	help := func(id, kind, model, task, state, step string, steps int) {
		w.u.happened(serverEvent{Type: "chat", Board: "b", Kind: "helper", Text: task, Helper: &helper{ID: id, Kind: kind, Model: model, Task: task, State: state, Step: step, Steps: steps}})
	}
	help("h1", "reader", "haiku", "Stok nerede kullanılıyor", "ok", "", 12)
	help("h2", "builder", "sonnet", "Stok ekranını iki sütuna böl", "run", "✎ stock_view.go +12 −3", 7)
	help("h3", "drawer", "sonnet", "Yeni ekranı tahtaya çiz", "fail", "", 3)
	w.u.happened(serverEvent{Type: "chat", Board: "b", Kind: "permission", ID: "p2", Tool: "komut çalıştırmak istiyor", Text: "go test ./...", Who: "Yapan · Stok ekranını iki sütuna böl"})
	shoot("helpers")
	w.u.update = &updateInfo{Version: "v1.0.0", Latest: "v1.1.0", State: "failed", Note: "GitHub: 503"}
	w.push("side:update")
	shoot("update")
	w.push("update:close")
	w.u.update = nil
	w.push("chat:gear")
	shoot("chat-settings")
	w.push("chat:gear")
	w.push("suggest:all")
	w.u.happened(serverEvent{Type: "gate", Board: "b", Gate: &gate{ID: "g1", Question: "Bu planla başlayayım mı?", Elements: []string{"a", "n"}}})
	w.where("gate:yes")
	shoot("gate")
	w.push("chat:close")
	g := &gate{ID: "g2", Question: "Hangisi?"}
	for _, id := range []string{"a", "n"} {
		g.Options = append(g.Options, struct {
			ID    string `json:"id"`
			Label string `json:"label"`
		}{id, map[string]string{"a": "A · Liste", "n": "B · Tablo"}[id]})
	}
	w.u.gate = nil
	w.u.happened(serverEvent{Type: "gate", Board: "b", Gate: g})
	shoot("choice")
	w.u.gate = nil
	w.f.brain = brainWith(map[string]any{"summary": "Siparişten kargoya giden akış; stok ayrı tutuluyor.", "mapped": "2026-12-24T10:00:00Z", "unsure": []any{"Kargo firması kim?"}, "order": []any{map[string]any{"things": []any{"Stok", "Satış", "Kargo hazırlığı"}}}, "decisions": []any{"Stok her satışta düşer"},
		"reading": []any{map[string]any{"text": "Sipariş yeni kutuya gider", "elements": []any{"a", "n"}, "fit": "new"}, map[string]any{"text": "Satış stoku kendiliğinden düşürür", "fit": "conflicts", "against": "Stok elle düşülür"}},
		"links":   []any{map[string]any{"from": "sipariş", "verb": "besler", "to": "kargo", "elements": []any{"r"}}},
		"changes": []any{map[string]any{"old": "Tek depo", "new": "İki depo", "why": "şube açıldı", "time": "2026-12-20T10:00:00Z"}}}, false, false)
	w.u.loadBrain()
	w.push("map:new0")
	w.where("map:read0")
	shoot("map")
	var charts []map[string]any
	for i, k := range []string{"bar-chart", "row-chart", "stacked-chart", "line-chart", "pie-chart", "scatter-chart"} {
		c := box(k, float64(i%3*460), float64(100+i/3*340), 420, 300)
		c["shape"], c["label"], c["fillStyle"] = k, "Satış\n | Mağaza | Site\nOcak | 40 | 25\nŞubat | 55 | 31\nMart | 48 | 60", "hachure"
		charts = append(charts, c)
	}
	w.u.mapOpen = false
	w.f.Lock()
	w.f.els, w.f.pencil = charts, nil
	w.f.rev++
	w.f.Unlock()
	w.u.work = nil
	w.u.round()
	w.u.doc.els = w.u.doc.els[:0:0] // only the charts
	for _, c := range charts {
		w.u.doc.els = append(w.u.doc.els, newElement(c, w.u.measure))
	}
	w.u.stale, w.u.fitNext = true, true
	shoot("charts")
}

// TestLookBrain does the same for the list of boards, the cards beside it, Anlat, the export menu and talking.
func TestLookBrain(t *testing.T) {
	dir := os.Getenv("NATIVE_SHOTS")
	if dir == "" {
		t.Skip("NATIVE_SHOTS is not set")
	}
	a, b := box("a", 0, 300, 160, 80), box("b", 400, 300, 160, 80)
	a["label"], b["label"] = "Sipariş", "Stok"
	a["code"] = obj{"file": "src/main.go", "lines": []any{3.0, 5.0}}
	w := brainWindow(t, a, b, obj{"id": "r", "type": "arrow", "x": 160.0, "y": 340.0, "points": []any{[]any{0.0, 0.0}, []any{240.0, 0.0}}, "from": "a", "to": "b", "label": "düşürür", "seed": 1.0})
	w.f.Lock()
	w.f.extra["GET /api/boards/b/code"] = obj{"code": obj{"a": obj{"state": "changed", "lines": []any{7, 9}}}}
	w.f.extra["GET /api/boards/b/code/a"] = obj{"file": "src/main.go", "state": "ok", "link": []any{7, 8}, "base": "HEAD", "changed": []any{8}, "removed": []any{obj{"before": 8, "lines": []any{"	eski()"}}}, "parts": []any{obj{"start": 6, "lines": []any{"func main() {", "	run()", "}"}}}}
	w.f.extra["GET /api/boards/b/speech"] = []any{obj{"id": "s1", "text": "bu stok, satışı besliyor", "where": "Stok", "elements": []any{"b"}}}
	w.f.extra["GET /api/boards/b/suggest"] = []any{obj{"elements": []any{box("g1", 800, 300, 160, 80)}}}
	w.f.extra["GET /api/boards/b/why"] = obj{"title": "Sipariş", "rows": []any{obj{"kind": "what", "text": "Kutu: Sipariş"}, obj{"kind": "ask", "text": "sen: siparişi stoktan düşür", "time": time.Now().Add(-2 * time.Hour)},
		obj{"kind": "made", "text": "Claude çizdi: sipariş akışının ilk adımı, uzun bir açıklama da burada iki satıra sığar mı diye duruyor", "time": time.Now().Add(-90 * time.Minute)}, obj{"kind": "source", "text": "Gio belgeleri", "url": "https://gioui.org/doc"}, obj{"kind": "box", "text": "Stok hareketi", "board": "c"}}}
	w.f.Unlock()
	w.u.mu.Lock()
	w.u.loadStates()
	w.u.mu.Unlock()
	shoot := w.camera(dir)
	w.where("board:c")
	shoot("b-side")
	for _, id := range []string{"recall", "review", "rules"} {
		w.push("side:" + id)
		shoot("b-" + id)
		if id == "recall" {
			w.push("recall:show")
			shoot("b-recall-answer")
		}
		w.push("card:close")
	}
	w.click(80, 340, 0)
	w.push("act:ask")
	shoot("b-ask")
	w.push("card:close")
	w.push("act:code")
	shoot("b-code")
	w.push("card:close")
	w.push("cmd:export")
	shoot("b-export")
	w.key(key.NameEscape, 0)
	w.push("talk:open")
	shoot("b-talk")
	w.push("talk:close")
	w.u.mu.Lock()
	w.u.remind("a")
	w.u.mu.Unlock()
	w.soon("the offer", func() bool { return len(w.u.ghosts) > 0 })
	shoot("b-ghost")
	w.key(key.NameEscape, 0)
	w.u.happened(serverEvent{Type: "tour", Board: "b", Tour: &tour{Title: "Sipariş akışı", Steps: []tourStep{{Text: "Genel bakış."}, {Elements: []string{"b"}, Text: "Stok her satışta kendiliğinden düşer. Elle düzeltme yalnızca sayımda yapılır."}}}})
	w.push("tour:play")
	w.key(key.NameRightArrow, 0)
	w.now = w.now.Add(time.Second)
	shoot("b-tour")
	w.key(key.NameEscape, 0)
	w.push("workspace:sidebar")
	shoot("b-side-closed")
}

// TestLookTrial photographs the brain and exports a board of a trial server: NATIVE_TRIAL=<address>#<board>. It only reads.
func TestLookTrial(t *testing.T) {
	dir := os.Getenv("NATIVE_SHOTS")
	base, board, ok := strings.Cut(os.Getenv("NATIVE_TRIAL"), "#")
	if dir == "" || !ok {
		t.Skip("NATIVE_SHOTS or NATIVE_TRIAL is not set")
	}
	w := window(t)
	u, err := newUI(base)
	if err != nil {
		t.Fatal(err)
	}
	u.tiles, u.want, u.quiet = newTiles(func() {}), board, true
	w.u = u
	u.round()
	u.loadBrain()
	shoot := w.camera(dir)
	shoot("t-board")
	if w.has("side:review") { // a new brain has nothing to review
		w.push("side:review")
		shoot("t-review")
	}
	w.push("side:rules")
	shoot("t-rules")
	w.push("card:close")
	start := time.Now()
	w.push("workspace:brain")
	w.soon("the brain", func() bool { return u.brainScene != nil && !u.brainFit })
	t.Log("brain ", time.Since(start), len(u.brainEls), " elements")
	shoot("t-brain")
	w.key(key.NameEscape, 0)
	for _, tab := range devTabs {
		w.developer(tab[0])
		if tab[0] == "context" {
			w.soon("the text of the brain", func() bool { return u.dev.text != "" })
		}
		shoot("t-dev-" + tab[0])
	}
	w.push("dev:close")
	start = time.Now()
	x := u.toExport()
	svg := x.svg()
	t.Log("svg ", time.Since(start), len(svg))
	start = time.Now()
	page := x.page(time.Now())
	t.Log("page ", time.Since(start), len(page))
	start = time.Now()
	f, err := os.Create(filepath.Join(dir, "t-export.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	_ = png.Encode(f, x.picture())
	t.Log("png ", time.Since(start), x.w, x.h)
	for name, s := range map[string]string{"t-export.svg": svg, "t-export.html": page} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestLookPanel takes pictures of the style panel, short and open.
func TestLookPanel(t *testing.T) {
	dir := os.Getenv("NATIVE_SHOTS")
	if dir == "" {
		t.Skip("NATIVE_SHOTS is not set")
	}
	linked := box("a", 300, 300, 200, 100)
	linked["code"] = map[string]any{"file": "main.go", "lines": []any{1.0, 4.0}}
	w := window(t, linked, map[string]any{"id": "p", "type": "pen", "points": []any{[]any{300.0, 500.0}, []any{400.0, 560.0}, []any{480.0, 500.0}}, "seed": 1.0})
	w.u.look.SideClosed = false
	shoot := w.camera(dir)
	for _, s := range []struct {
		name string
		ids  []string
	}{{"box", []string{"a"}}, {"both", []string{"a", "p"}}, {"pen", []string{"p"}}} {
		w.u.sel = map[string]bool{}
		for _, id := range s.ids {
			w.u.sel[id] = true
		}
		shoot("panel-" + s.name)
	}
	w.u.sel = map[string]bool{"a": true}
	w.push("style:more")
	shoot("panel-open")
	w.push("style:more")
	w.u.sel = map[string]bool{}
	w.key("A", 0)
	shoot("panel-arrow")
}
