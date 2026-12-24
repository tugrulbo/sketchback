package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSVG(t *testing.T) {
	for name, svg := range map[string]string{
		"betik":           `<svg viewBox="0 0 10 10"><script>alert(1)</script></svg>`,
		"olay":            `<svg viewBox="0 0 10 10" onload="x()"/>`,
		"html":            `<svg viewBox="0 0 10 10"><foreignObject/></svg>`,
		"outside address": `<svg viewBox="0 0 10 10"><image href="https://example.com/a.png"/></svg>`,
		"outside (xlink)": `<svg viewBox="0 0 10 10" xmlns:xlink="http://www.w3.org/1999/xlink"><use xlink:href="//example.com/a#b"/></svg>`,
		"doctype":         `<!DOCTYPE svg [<!ENTITY a "b">]><svg viewBox="0 0 10 10"/>`,
		"half":            `<svg viewBox="0 0 10 10"><g></svg>`,
		"boyutsuz":        `<svg><g/></svg>`,
		"root":            `<g/>`,
		"empty":           `merhaba`,
		"large":           `<svg viewBox="0 0 10 10"><path d="` + strings.Repeat("M 0 0 ", 20000) + `"/></svg>`,
	} {
		if err := fixElement(Element{"type": "rect", "shape": "image", "svg": svg}, "claude"); err == nil {
			t.Errorf("%s: was accepted", name)
		}
	}
	e := Element{"type": "rect", "shape": "image", "w": 100.0, "svg": ` <svg viewBox="0 0 200 100"><use href="#a"/></svg> `}
	if err := fixElement(e, "claude"); err != nil {
		t.Fatal(err)
	}
	if e["h"] != 50.0 || !strings.HasPrefix(str(e, "svg"), `<svg xmlns="http://www.w3.org/2000/svg" viewBox`) {
		t.Fatalf("%v", e)
	}
	before := str(e, "svg")
	if err := fixElement(e, ""); err != nil || str(e, "svg") != before {
		t.Fatalf("the second check changed the text: %v %s", err, str(e, "svg"))
	}
	line := elementLine(e)
	if strings.Contains(line, "viewBox") || !strings.Contains(line, "svg:") {
		t.Errorf("list line: %s", line)
	}
	if err := fixElement(Element{"type": "rect", "shape": "image", "src": "../settings.json"}, ""); err == nil {
		t.Error("src accepted a path")
	}
}

func TestImages(t *testing.T) {
	dir := t.TempDir()
	api := &API{agent: &Agent{dir: dir}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/images", api.addImage)
	mux.HandleFunc("GET /api/images/{name}", api.getImage)
	do := func(method, path, typ string, body []byte) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, bytes.NewReader(body))
		r.Header.Set("Content-Type", typ)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 4, 3)))
	var out struct{ Src string }
	for range 2 { // the same picture twice
		w := do("POST", "/api/images", "image/png", buf.Bytes())
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || !imageName.MatchString(out.Src) {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	if files, _ := os.ReadDir(filepath.Join(dir, "images")); len(files) != 1 {
		t.Errorf("%d files left", len(files))
	}
	if w := do("GET", "/api/images/"+out.Src, "", nil); w.Code != 200 || !bytes.Equal(w.Body.Bytes(), buf.Bytes()) || w.Header().Get("Content-Type") != "image/png" {
		t.Errorf("%d %v", w.Code, w.Header())
	}
	// html sent as a picture is refused, svg is not stored as a file
	if w := do("POST", "/api/images", "image/png", []byte("<html><script>1</script></html>")); w.Code != 400 {
		t.Errorf("html: %d", w.Code)
	}
	if w := do("POST", "/api/images", "image/svg+xml", []byte(`<svg viewBox="0 0 20 10"/>`)); w.Code != 200 || !strings.Contains(w.Body.String(), `"w":20`) {
		t.Errorf("svg: %d %s", w.Code, w.Body)
	}
	if w := do("POST", "/api/images", "image/png", append(buf.Bytes(), make([]byte, maxImage)...)); w.Code != 400 {
		t.Errorf("large: %d", w.Code)
	}
	if files, _ := os.ReadDir(filepath.Join(dir, "images")); len(files) != 1 {
		t.Errorf("%d files after a refused one", len(files))
	}
	if w := do("GET", "/api/images/settings.json", "", nil); w.Code != 404 {
		t.Errorf("another file: %d", w.Code)
	}
}
