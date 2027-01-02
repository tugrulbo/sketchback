package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"
)

// measured is a server with something in every tab of the page.
func measured(w *testWindow) {
	now := time.Now().Format(time.RFC3339)
	day := dayOf(0)
	tuning := obj{"fade_days": 30, "archive_days": 90, "recall_days": []any{1, 3, 7}, "recall_round": 3, "recall_invite": true, "no_suggest": false, "no_pencil": false, "no_flow": true, "no_source_check": true}
	set := obj{"ready": true, "provider": "cli", "key_source": "file", "language": "en", "languages": []any{"en", "tr"}, "model": "auto", "effort": "high", "models": []any{"auto", "claude-haiku-5-5", "claude-opus-5-6"}, "efforts": []any{"low", "medium", "high"},
		"tuning": tuning, "defaults": obj{"fade_days": 40, "archive_days": 120, "recall_days": []any{1, 5}, "recall_round": 4, "recall_invite": false}}
	call := obj{"time": now, "viewer": "mcp:1", "tool": "get_board", "target": "b", "input": `{"board":"b"}`, "result": "Tahta: 3 öğe", "in": 13, "out": 48210, "image": 90000, "ms": 12}
	bad := obj{"time": longAgo, "viewer": "chat:b", "tool": "apply_ops", "target": "b", "input": "{}", "result": "öğe yok", "in": 2, "out": 7, "ms": 3, "failed": true}
	answers := obj{
		"GET /api/settings": set, "PUT /api/settings": set,
		"GET /api/dev": obj{"ram": 3 << 20, "ram_budget": 20 << 20, "heap": 2 << 20, "goroutines": 14, "started": longAgo, "go": "go1.27.5", "data_dir": `C:\veri`, "tabs": 1, "open": []any{"b"}, "sessions": 2, "projects": 2, "boards": 12, "elements": 1234,
			"pending": []any{obj{"kind": "map", "id": "b"}}, "calls": []any{call, bad},
			"runs":  []any{obj{"time": now, "board": "b", "request": "Stoku ikiye böl", "model": "claude-opus-5-6", "effort": "high", "rounds": 3, "input": 1200, "cache_read": 50000, "cache_write": 900, "output": 800, "cost": 0.0342, "ms": 8300, "error": "bağlantı koptu"}},
			"usage": []any{obj{"day": "2026-01-02", "model": "claude-haiku-5-5", "runs": 1, "input": 10, "output": 5, "cost": 1.5}, obj{"day": day, "model": "claude-opus-5-6", "runs": 2, "input": 1000, "cache_read": 3000, "output": 100, "cost": 0.05}}},
		"GET /api/dev/signals": obj{"corrections": 3, "boards": 1, "needed": 5, "signals": []any{
			obj{"id": "s1", "time": longAgo, "kind": "edit", "board": "b", "items": []any{obj{"id": "a", "what": `rect "Stok"`, "from": obj{"w": 100.0, "fill": ""}, "to": obj{"w": 160.5, "fill": "#fff"}}}, "more": 2}, obj{"id": "s2", "time": longAgo, "kind": "accept", "board": "c"}},
			"skills": []any{obj{"id": "k1", "home": "p", "name": "Akış düzeni", "when": "akış çizerken", "steps": []any{"Soldan sağa çiz", "Okları düz tut"}, "evidence": []any{"iki tahtada genişlettin"}, "confirmed": longAgo, "uses": []any{obj{}}, "good": 4, "bad": 1}}},
		"GET /api/dev/harness": obj{"days": []any{obj{"day": day, "drew": 4, "brain_first": 3, "mapped": 2, "wasted": 1, "tools": obj{"get_board": obj{"calls": 10, "failed": 1, "ms": 120, "max_ms": 40, "in": 100, "out": 5200}, "apply_ops": obj{"calls": 20, "ms": 80, "max_ms": 9}}},
			obj{"day": "2025-01-01", "drew": 100, "tools": obj{"old": obj{"calls": 1}}}}, "texts": []any{obj{"name": "talimat", "chars": 4000, "limit": 4096}}, "schemas": 41000, "tools": 24, "brain": 3000, "brain_max": 6000},
		"GET /api/dev/prompt":  obj{"mcp": "MCP talimatı", "chat": "Sohbet talimatı\nikinci satır", "map": "harita", "review": "gözden geçir", "tools": []any{obj{"name": "get_board", "desc": "Tahtayı oku", "schema": obj{"type": "object"}}}},
		"GET /api/dev/context": obj{"text": "# Beyin\nProje: Stok"}, "DELETE /api/dev/pending/map/b": nil, "DELETE /api/dev/signals/s1": nil, "POST /api/projects/p/facts/k1": obj{"ok": true},
	}
	w.f.Lock()
	defer w.f.Unlock()
	if w.f.extra == nil {
		w.f.extra = obj{}
	}
	for k, v := range answers {
		w.f.extra[k] = v
	}
}

func (w *testWindow) developer(tab string) {
	w.Helper()
	if w.u.dev == nil {
		w.push("workspace:settings")
	}
	if tab != "settings" {
		w.push("dev:tab:" + tab)
	}
	w.soon(tab, func() bool { return len(w.u.developerRows(w.u.dev)) > 0 })
	w.settle()
}

func TestSettingsPage(t *testing.T) {
	w := brainWindow(t, box("a", 0, 300, 100, 50))
	measured(w)
	w.developer("settings")
	if d := w.u.dev; !d.suggest || !d.pencil || d.flow || !d.visit || d.effort != "high" || w.u.editor("dev:days").Text() != "1, 3, 7" || w.u.editor("dev:fade").Text() != "30" {
		t.Fatalf("shown: %+v", d)
	}
	w.push("dev:model:claude-opus-5-6")
	w.push("dev:suggest")
	w.push("dev:helpers")
	w.typeIn("dev:days", "1, üç")
	saves := func() string {
		w.f.Lock()
		defer w.f.Unlock()
		return strings.Join(w.f.posts, "\n")
	}
	w.u.listOf("dev:settings").Position.BeforeEnd, w.u.listOf("dev:settings").Position.Offset = true, 400
	w.push("dev:save")
	if d := w.u.dev; !d.bad || !strings.Contains(d.note, "1, 3, 7") || strings.Contains(saves(), "PUT /api/settings") {
		t.Fatalf("a word was taken as a number: %q", d.note)
	}
	w.typeIn("dev:days", "1 4;9")
	w.typeIn("dev:fade", "12")
	w.push("dev:save")
	w.soon("saved", func() bool { return w.u.dev.note == "Saved, it holds at once." })
	for _, want := range []string{`"model":"claude-opus-5-6"`, `"effort":"high"`, `"no_suggest":true`, `"no_helpers":true`, `"no_flow":true`, `"no_source_check":true`, `"recall_days":[1,4,9]`, `"fade_days":12`, `"archive_days":90`, `"recall_invite":true`} {
		if !strings.Contains(saves(), want) {
			t.Errorf("%s was not sent: %s", want, saves())
		}
	}
	w.push("dev:defaults")
	if d := w.u.dev; w.u.editor("dev:days").Text() != "1, 5" || w.u.editor("dev:archive").Text() != "120" || d.visit || !strings.Contains(d.note, "Save") {
		t.Errorf("defaults: %q %+v", w.u.editor("dev:days").Text(), d)
	}
}

// The page covers the board: what is typed or clicked there must not change the drawing under it.
func TestDeveloperPageCoversTheBoard(t *testing.T) {
	w := brainWindow(t, box("a", 0, 300, 100, 50))
	measured(w)
	w.click(50, 325, 0)
	if !w.u.sel["a"] {
		t.Fatal("the box was not selected")
	}
	w.developer("status")
	w.key(key.NameDeleteForward, 0)
	w.key("R", 0)
	w.drag(300, 500, 500, 600, 0)
	if len(w.u.doc.els) != 1 || w.u.tool != "select" {
		t.Errorf("%d elements, tool %q", len(w.u.doc.els), w.u.tool)
	}
	w.key(key.NameEscape, 0)
	if w.u.dev != nil {
		t.Fatal("Esc did not close the page")
	}
	for id := range w.u.clicks {
		if strings.HasPrefix(id, "dev:") {
			t.Errorf("%s stayed in memory", id)
		}
	}
	w.developer("status")
	w.push("board:b")
	if w.u.dev != nil {
		t.Error("choosing a board left the page open")
	}
}

func TestDeveloperTabs(t *testing.T) {
	w := brainWindow(t)
	measured(w)
	w.developer("status")
	w.push("dev:pending:mapb")
	w.sent("DELETE /api/dev/pending/map/b")
	w.developer("signals")
	w.push("dev:signal:s1")
	w.sent("DELETE /api/dev/signals/s1")
	w.push("dev:skill:k1")
	w.push("dev:skill:k1:no")
	w.push("dev:skill:k1")
	w.push("dev:skill:k1:yes")
	w.sent(`POST /api/projects/p/facts/k1 {"action":"delete"}`)
	w.developer("harness")
	w.developer("tokens")
	w.developer("log")
	id := ""
	for k := range w.u.clicks {
		if strings.HasPrefix(k, "dev:call:") && strings.HasSuffix(k, "apply_ops") {
			id = k
		}
	}
	w.push(id)
	if !w.u.dev.open[id] {
		t.Error("the call did not open")
	}
	w.developer("context")
	w.soon("the text of the brain", func() bool { return strings.HasPrefix(w.u.dev.text, "# Beyin") })
	w.push("dev:project:p")
	w.typeIn("dev:task", "stok & kargo")
	w.soon("the text for the task", func() bool {
		return strings.Contains(w.u.dev.shown, "project=p") && strings.Contains(w.u.dev.shown, "task=stok+%26+kargo")
	})
	w.push("dev:source:tools")
	w.push("dev:tool:get_board")
	if !w.u.dev.open["dev:tool:get_board"] {
		t.Error("the tool did not open")
	}
}

// The page says that the server is gone, and is right again when it is back.
func TestDeveloperPageWithoutServer(t *testing.T) {
	w := brainWindow(t)
	measured(w)
	down := func(v bool) {
		w.f.Lock()
		w.f.down = v
		w.f.Unlock()
	}
	w.developer("settings")
	w.typeIn("dev:fade", "77")
	down(true)
	w.push("dev:tab:status")
	w.soon("the page tells it", func() bool { return w.u.dev.problem != "" })
	w.push("dev:tab:settings")
	down(false)
	w.u.dev.poke()
	w.soon("it is back", func() bool { return w.u.dev.problem == "" })
	if s := w.u.editor("dev:fade").Text(); s != "77" {
		t.Errorf("what was typed is lost: %q", s)
	}
}

func TestDeveloperWords(t *testing.T) {
	check := func(words map[string]string) {
		for got, want := range words {
			if got != want {
				t.Errorf("%q, want %q", got, want)
			}
		}
	}
	defer setLanguage(langEnglish)
	setLanguage(langTurkish)
	check(map[string]string{amount(1234567.27): "1.234.567,3", amount(-1234): "-1.234", money(0.0342): "$0,0342", money(1234.5): "$1.234,50", percent(1, 3): "%33,3", sized(48210): "48,2 KB",
		lasted(90 * time.Minute): "1 sa 30 dk", dayText("2026-12-24"): "24 Aralık", decimal(12.54): "12,5"})
	setLanguage(langEnglish)
	check(map[string]string{
		amount(1234567.27): "1,234,567.3", amount(12): "12", amount(-1234): "-1,234", amount(0.04): "0", money(0.0342): "$0.0342", money(1234.5): "$1,234.50", money(0): "$0.00", decimal(12.54): "12.5",
		percent(1, 3): "33.3%", percent(1, 0): "–", sized(999): "999 B", sized(48210): "48.2 KB", mebibytes(3 << 20): "3 MB",
		lasted(90 * time.Minute): "1 h 30 min", dayText("2026-12-24"): "24 December",
		changedText(devChanged{What: `rect "Stok"`, Op: "update", Yours: true, From: map[string]any{"w": 100.0}, To: map[string]any{"w": 160.5, "fill": nil}}): `change box "Stok" (your drawing) · fill: none → none, width: 100 → 160.5`,
	})
}

// TestLookDeveloper photographs every tab (see TestLook).
func TestLookDeveloper(t *testing.T) {
	dir := os.Getenv("NATIVE_SHOTS")
	if dir == "" {
		t.Skip("NATIVE_SHOTS is not set")
	}
	w := brainWindow(t, box("a", 0, 300, 100, 50))
	measured(w)
	shoot := w.camera(dir)
	for i, tab := range devTabs {
		w.developer(tab[0])
		if tab[0] == "log" {
			for id := range w.u.clicks {
				if strings.HasSuffix(id, "apply_ops") {
					w.push(id)
				}
			}
		}
		if tab[0] == "context" {
			w.soon("the text", func() bool { return w.u.dev.text != "" })
		}
		shoot(fmt.Sprintf("dev%d-%s", i, tab[0]))
	}
}
