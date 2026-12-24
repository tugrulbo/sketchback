package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// codeRepo is a small web application: Go server (two files, routes, SQL, data file, outside service), browser (HTML, two JS, CSS),
// SQL schema, Node script.
func codeRepo(t *testing.T) (*Store, string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	files := map[string]string{
		"go.mod": "module shop\n\ngo 1.22\n",
		"main.go": `package main

import "net/http"

func main() {
	api := &API{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/items", api.list)
	mux.HandleFunc("POST /api/items/{id}/buy", api.buy)
	mux.HandleFunc("GET /api/items/{id}/photo/{name}", photo)
}
`,
		"items.go": `package main

import (
	"net/http"
	"os"
)

type API struct{ db *DB }
type Item struct{ ID int }

func (a *API) list(w http.ResponseWriter, r *http.Request) { load(); _ = Item{ID: 1} }
func (a *API) buy(w http.ResponseWriter, r *http.Request)  { a.db.query("SELECT id FROM items JOIN orders ON 1=1") }
func photo(w http.ResponseWriter, r *http.Request)          { http.Get("https://images.example-cdn.io/x") }
func load()                                                 { os.ReadFile("data/stock.json") }
`,
		"db.go": `package main

type DB struct{}

// list is here too but a method of another type: the route handler must go to API.list
func (d *DB) list() {}
func (d *DB) query(q string) {}
`,
		"schema.sql":     "CREATE TABLE items (id int primary key);\nCREATE TABLE orders (id int, item_id int REFERENCES items(id));\n",
		"web/index.html": `<html><link rel="stylesheet" href="style.css"><script type="module" src="js/app.js"></script></html>`,
		"web/style.css":  "body{}",
		"web/js/app.js": `// "/api/nope" in a comment: does not count
import { buy } from "./cart.js";
const re = /"[^"]*"/g; // the quotes in the regular expression must not be taken for a string
export function start() { fetch("/api/items").then(() => buy(3)); }
`,
		"web/js/cart.js":   "const itemUrl = (id, rest = \"\") => `/api/items/${id}${rest}`;\nexport const buy = (id) => fetch(itemUrl(id, \"/buy\"), { method: \"POST\" });\n",
		"scripts/seed.mjs": "import fs from 'node:fs';\nfs.writeFileSync('data/stock.json', '[]');\n",
		"items_test.go":    "package main\n",
	}
	for name, text := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	git("add", ".")
	git("commit", "-q", "-m", "first")
	os.WriteFile(filepath.Join(dir, "db.go"), []byte(files["db.go"]+"\nfunc (d *DB) close() {}\n"), 0o644)
	store, _ := newTestBrain(t)
	store.SetProjectRoot("demo", dir)
	if _, err := store.Create("demo", "shop", "Dükkân"); err != nil {
		t.Fatal(err)
	}
	return store, dir
}

func TestCodeMap(t *testing.T) {
	store, _ := codeRepo(t)
	m, err := store.CodeMap("shop")
	if err != nil {
		t.Fatal(err)
	}
	col := map[string]string{}
	for _, n := range m.Nodes {
		col[n.ID] = n.Col
	}
	for id, want := range map[string]string{
		"main.go": "server", "items.go": "server", "web/js/app.js": "browser", "web/js/cart.js": "browser", "web/index.html": "browser",
		"web/style.css": "browser", "scripts/seed.mjs": "server", "table:items": "data", "table:orders": "data", "data:stock.json": "data",
		"ext:images.example-cdn.io": "external",
	} {
		if col[id] != want {
			t.Errorf("%s: column %q, want %q", id, col[id], want)
		}
	}
	if _, ok := col["items_test.go"]; ok {
		t.Error("tests are not on the map")
	}
	has := func(from, to, kind, name string) bool {
		return slices.ContainsFunc(m.Edges, func(e codeEdge) bool {
			return e.From == from && e.To == to && e.Kind == kind && (name == "" || slices.Contains(e.Names, name))
		})
	}
	for _, c := range [][4]string{
		{"main.go", "items.go", "uses", "API"},
		{"items.go", "db.go", "uses", "query"},
		{"items.go", "db.go", "uses", "DB"},
		{"web/index.html", "web/js/app.js", "asset", ""},
		{"web/index.html", "web/style.css", "asset", ""},
		{"web/js/app.js", "web/js/cart.js", "import", ""},
		{"web/js/app.js", "items.go", "route", "GET /api/items"},
		{"web/js/cart.js", "items.go", "route", "POST /api/items/{id}/buy"},
		{"items.go", "table:items", "sql", ""},
		{"items.go", "table:orders", "sql", ""},
		{"schema.sql", "table:items", "sql", "CREATE"},
		{"table:orders", "table:items", "ref", ""},
		{"items.go", "data:stock.json", "data", ""},
		{"scripts/seed.mjs", "data:stock.json", "data", ""},
		{"items.go", "ext:images.example-cdn.io", "ext", ""},
	} {
		if !has(c[0], c[1], c[2], c[3]) {
			t.Errorf("missing edge %v", c)
		}
	}
	if has("web/js/app.js", "items.go", "route", "") && slices.ContainsFunc(m.Edges, func(e codeEdge) bool { return slices.Contains(e.Names, "/api/nope") }) {
		t.Error("comment counted")
	}
	// the right file even if another type has the name of the handler (DB.list)
	if n := m.node("items.go"); n == nil || !slices.Contains(n.Routes, "GET /api/items") || !slices.Contains(n.Routes, "POST /api/items/{id}/buy") {
		t.Fatalf("routes: %+v", n)
	}
	if n := m.node("db.go"); n.Changed != "M" || len(n.Routes) != 0 {
		t.Fatalf("db.go %+v", n)
	}

	text := m.Text()
	for _, want := range []string{"BROWSER:", "SERVER:", "DATA:", "OUTSIDE SERVICES:", "web/js/cart.js → items.go: calls POST /api/items/{id}/buy", "db.go (", "[M]"} {
		if !strings.Contains(text, want) {
			t.Errorf("text lacks %q:\n%s", want, text)
		}
	}
	ft, err := m.FileText("items.go")
	if err != nil || !strings.Contains(ft, "USED BY") || !strings.Contains(ft, "web/js/app.js") || !strings.Contains(ft, "paths it answers") {
		t.Fatalf("%v\n%s", err, ft)
	}
}

func TestCodeNotesAndDraw(t *testing.T) {
	store, _ := codeRepo(t)
	if _, err := store.SetCodeNotes("demo", map[string]string{"items.go": "ürün listesi ve satın alma", "./web/js/cart.js": "sepet"}); err != nil {
		t.Fatal(err)
	}
	m, _ := store.CodeMap("shop")
	if m.node("items.go").Note != "ürün listesi ve satın alma" || m.node("web/js/cart.js").Note != "sepet" {
		t.Fatalf("notes %+v", m.Nodes)
	}
	store.SetCodeNotes("demo", map[string]string{"web/js/cart.js": ""})
	if store.CodeNotes("demo")["web/js/cart.js"] != "" {
		t.Fatal("empty note deletes")
	}
	// notes are written to project.json and read back
	data, _ := os.ReadFile(filepath.Join(store.projDir("demo"), "project.json"))
	if !strings.Contains(string(data), "code_notes") {
		t.Fatalf("%s", data)
	}

	d, err := m.diagram("shop", "")
	if err != nil {
		t.Fatal(err)
	}
	lanes := map[string]bool{}
	for _, n := range d.Nodes {
		lanes[n.Lane] = true
	}
	if !lanes["Browser"] || !lanes["Server"] || !lanes["Data"] || !lanes["Outside services"] {
		t.Fatalf("lanes %v", lanes)
	}
	if _, err := draw(store, "shop", d, buildDiagram); err != nil {
		t.Fatal(err)
	}
	v, _ := store.Get("shop")
	if len(v.Elements) < len(d.Nodes) {
		t.Fatalf("drawn %d elements for %d nodes", len(v.Elements), len(d.Nodes))
	}
	f, err := m.diagram("shop", "cart.js")
	if err != nil || f.ID != "code-map-web-js-cart-js" || len(f.Nodes) < 3 {
		t.Fatalf("%v %+v", err, f)
	}
}

func TestRouteScore(t *testing.T) {
	cases := []struct {
		route, lit string
		ok         bool
	}{
		{"GET /api/brain", "/api/brain", true},
		{"GET /api/boards/{id}/files", "/files", true},
		{"GET /api/boards/{id}/files", "/api/boards/{}/files", true},
		{"GET /api/boards/{id}/step/{n}", "/step/", true},
		{"GET /api/boards/{id}/step/{n}", "/step", false},
		{"DELETE /api/dev/pending/{kind}/{id}", "/gate", false},
		{"GET /api/brain", "/files", false},
		{"GET /api/boards", "/boards", false}, // a fixed start: only the end cannot be given
		{"GET /api/files/{path...}", "/api/files/a/b/c", true},
	}
	for _, c := range cases {
		if got := routeScore(c.route, c.lit) > 0; got != c.ok {
			t.Errorf("%s ~ %s: %v", c.route, c.lit, got)
		}
	}
	if got := blankJSComments("a = /x\"y/; b = \"/api\" // \"/no\"\n/* '/no2' */ c"); strings.Contains(got, "/no") || !strings.Contains(got, `"/api"`) || strings.Count(got, "\n") != 1 {
		t.Fatalf("%q", got)
	}
}

// Searching for a subject in the brain brings its code too: plan box tied to code (Turkish concept → file), note of the file, name of a definition.
func TestBrainSearchFindsCode(t *testing.T) {
	store, dir := codeRepo(t)
	brain, err := NewBrain(store.dir, store, store.hub)
	if err != nil {
		t.Fatal(err)
	}
	ops := []Op{{"op": "put", "element": map[string]any{"id": "plan-cart", "type": "rect", "x": 0.0, "y": 0.0, "w": 200.0, "h": 60.0,
		"label": "Sepet hesabı", "code": filepath.Join(dir, "web/js/cart.js") + ":1-2"}}}
	if err := store.linkCode("shop", ops); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Apply("shop", ops, "test", "claude"); err != nil {
		t.Fatal(err)
	}
	store.SetCodeNotes("demo", map[string]string{"items.go": "ürün listesi ve satın alma"})
	for q, want := range map[string][]string{
		"sepet":  {`"Sepet hesabı" (shop) → its code → web/js/cart.js:1-2`, "web/js/cart.js"},
		"satın":  {"items.go — ürün listesi ve satın alma", "uses: db.go"},
		"listen": {}, // nowhere
	} {
		out := brain.Context("", q)
		for _, w := range want {
			if !strings.Contains(out, w) {
				t.Errorf("%q: no %q in\n%s", q, w, out)
			}
		}
		if len(want) == 0 && strings.Contains(out, "Kodda") {
			t.Errorf("%q: unexpected code\n%s", q, out)
		}
	}
}
