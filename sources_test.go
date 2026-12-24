package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestQuoteIn(t *testing.T) {
	page := pageText(`<html><head><style>p{}</style><script>var q = "kaynaksız";</script></head>
<body><p>Go 1.22 &amp; sonrası: <b>for i := range 10</b> artık çalışır.</p><p>Bu “değişiklik” – dilde – küçüktür.</p></body></html>`)
	for q, want := range map[string]bool{
		"for i := range 10 artık çalışır":    true,
		`Bu "değişiklik" - dilde - küçüktür`: true, // kinds of quotes / dashes do not matter
		"Go 1.22 & sonrası … küçüktür":       true, // shortened quote
		"GO 1.22 & SONRASI":                  true,
		"kaynaksız":                          false, // text in a script does not show on the page
		"for i := range 20":                  false,
		"küçüktür … Go 1.22":                 false, // pieces in order
		"…":                                  false,
	} {
		if got := quoteIn(page, q); got != want {
			t.Errorf("%q: %v, want %v", q, got, want)
		}
	}
}

// A claim with a source: ✓ and Claude's colour if the quote is on the page; a claim without one is grey and dashed, its colour is kept and comes back with a source;
// a quote that is not found is told to Claude; a local address is not opened.
func TestCheckSources(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/gone" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(`<p>Skadis panoları 76 cm genişliğindedir.</p>`))
	}))
	defer srv.Close()
	store, _ := newTestBrain(t)
	info, err := store.Create("demo", "research", "Araştırma")
	if err != nil {
		t.Fatal(err)
	}
	board := info.ID

	// first the block on local addresses
	if c := verifySource(srv.URL+"/", "Skadis panoları 76 cm"); c.State != "unreachable" || c.Why != errLocal.Error() {
		t.Fatalf("local must be blocked: %+v", c)
	}
	sourceLocalOK = true
	defer func() { sourceLocalOK = false }()

	ops := []Op{
		{"op": "put", "element": map[string]any{"id": "width", "type": "rect", "x": 0.0, "y": 0.0, "w": 200.0, "h": 60.0, "label": "76 cm", "claim": true,
			"stroke": "#2f9e44", "fill": "#b2f2bb", "sources": []any{map[string]any{"url": srv.URL + "/skadis", "quote": "panoları 76 cm genişliğindedir", "title": "IKEA"}}}},
		{"op": "put", "element": map[string]any{"id": "depth", "type": "rect", "x": 0.0, "y": 100.0, "w": 200.0, "h": 60.0, "label": "12 mm", "claim": true, "stroke": "#1971c2", "fill": "#a5d8ff"}},
	}
	notes := store.checkSources(board, ops)
	if _, err := store.Draw(board, ops); err != nil {
		t.Fatal(err)
	}
	el := func(id string) Element {
		v, _ := store.Get(board)
		for _, e := range v.Elements {
			if str(e, "id") == id {
				return e
			}
		}
		t.Fatalf("no %s", id)
		return nil
	}
	w := el("width")
	src := w["sources"].([]any)[0].(map[string]any)
	if src["check"] != "ok" || str(w, "cite") != "↗ 1 source ✓" || str(w, "stroke") != "#2f9e44" {
		t.Errorf("width: %v", w)
	}
	d := el("depth")
	if str(d, "stroke") != claimGray || str(d, "strokeStyle") != "dashed" || str(d, "cite") != "↗ no source" || len(notes) != 1 || !strings.Contains(notes[0], "depth") {
		t.Errorf("depth: %v notes %v", d, notes)
	}
	// a source comes but the quote is not on the page; the second source does not open: the colour comes back, the tag warns, Claude is told
	upd := []Op{{"op": "update", "id": "depth", "props": map[string]any{"sources": []any{
		map[string]any{"url": srv.URL + "/skadis", "quote": "derinliği 12 mm"},
		map[string]any{"url": srv.URL + "/gone", "quote": "bir şey"}}}}}
	notes = store.checkSources(board, upd)
	if _, err := store.Draw(board, upd); err != nil {
		t.Fatal(err)
	}
	d = el("depth")
	if str(d, "stroke") != "#1971c2" || str(d, "fill") != "#a5d8ff" || d["claimColors"] != nil || str(d, "cite") != "↗ 2 sources · 2 not verified" {
		t.Errorf("depth after: %v", d)
	}
	joined := strings.Join(notes, "\n")
	if !strings.Contains(joined, "was not found") || !strings.Contains(joined, "HTTP 404") {
		t.Errorf("notes: %s", joined)
	}
	// a short tag in the list; the source line on the Why card
	if line := elementLine(el("width")); !strings.Contains(line, "↗1source✓") || strings.Contains(line, "quote") {
		t.Errorf("line: %s", line)
	}
	brain, _ := NewBrain(store.dir, store, store.hub)
	res, err := store.Why(brain, whyIn{Board: board, IDs: []string{"width"}})
	if err != nil || !strings.Contains(res.Text, "source: IKEA — “panoları 76 cm genişliğindedir” ✓ the quote is on the page <"+srv.URL+"/skadis>") {
		t.Errorf("why: %v\n%s", err, res.Text)
	}
	// diagram: research → every node is a claim
	dops, _, _, err := buildDiagram(diagramIn{Research: true, Nodes: []diagramNode{{ID: "a", Label: "A", Sources: []sourceIn{{URL: "https://x.test/", Quote: "q"}}}, {ID: "b", Label: "B"}, {ID: "q", Label: "Neden?"}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	claims := 0
	for _, op := range dops {
		if e, ok := op["element"].(Element); ok && e["claim"] == true {
			claims++
			if str(e, "id") == "a" && len(e["sources"].([]any)) != 1 {
				t.Errorf("a sources: %v", e["sources"])
			}
		}
	}
	if claims != 2 {
		t.Errorf("claims %d", claims)
	}
}
