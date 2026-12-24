package main

import (
	"strings"
	"testing"
)

func (w *testWindow) asksOrder(things ...any) {
	w.f.brain = brainWith(nil, false, false)
	w.u.loadClaude("b")
	w.push("map:button")
	w.soon("the request", func() bool { return strings.Contains(w.f.said(), `/map {"replies":[]}`) && w.u.sending == "" })
	w.f.Lock()
	w.f.brain = brainWith(map[string]any{"summary": "Akış", "mapped": "2026-12-24T10:00:00Z", "order": []any{map[string]any{"things": things, "elements": []any{"a"}}}}, false, false)
	w.f.Unlock()
	w.u.loadBrain()
	w.settle()
}

func TestWhichFirstOfTwoIsOnePress(t *testing.T) {
	w := window(t, box("a", 100, 100, 100, 50))
	w.asksOrder("Stok", "Satış")
	w.push("map:order0:1")
	w.push("map:send")
	w.soon("the answer", func() bool {
		return strings.Contains(w.f.said(), `{"question":"Which comes first: Stok / Satış","answer":"Satış → Stok"}`)
	})
}

func TestWhichFirstOfThree(t *testing.T) {
	w := window(t, box("a", 100, 100, 100, 50))
	w.asksOrder("Stok", "Satış", "Kargo")
	w.push("map:order0:2")
	if n := len(w.u.collect(w.u.info().Map)); n != 0 {
		t.Error("half an order was taken as an answer")
	}
	w.push("map:order0:2") // taken back
	w.push("map:order0:1")
	w.push("map:order0:0")
	if got := w.u.collect(w.u.info().Map); len(got) != 1 || got[0].Answer != "Satış → Stok → Kargo" {
		t.Errorf("the order: %+v", got)
	}
	w.push("map:order0:any")
	if got := w.u.collect(w.u.info().Map); len(got) != 1 || got[0].Answer != "the order does not matter" {
		t.Errorf("no order: %+v", got)
	}
}

func TestShownOrderReply(t *testing.T) {
	setLanguage(langTurkish)
	defer setLanguage(langEnglish)
	if s := shownReply("Which comes first: Stok / Satış") + " → " + shownReply("the order does not matter"); s != "Önce hangisi: Stok / Satış → sıra fark etmez" {
		t.Error(s)
	}
}
