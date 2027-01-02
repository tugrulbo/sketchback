package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCodeLink(t *testing.T) {
	store, _ := newTestBrain(t)
	info, err := store.Create("demo", "plan", "Plan")
	if err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	os.Mkdir(filepath.Join(repo, ".git"), 0o755)
	os.Mkdir(filepath.Join(repo, "src"), 0o755)
	file := filepath.Join(repo, "src", "a.go")
	write := func(lines ...string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(strings.Join(lines, "\r\n")+"\r\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("package a", "", "func Save() {", "\tdisk()", "}", "", "func Load() {}")

	draw := func(ops ...Op) error {
		if err := store.linkCode(info.ID, ops); err != nil {
			return err
		}
		_, err := store.Draw(info.ID, ops)
		return err
	}
	if err := draw(Op{"op": "put", "element": map[string]any{"id": "save", "type": "rect", "w": 100.0, "h": 50.0, "status": "done",
		"code": filepath.ToSlash(file) + ":3-5"}}); err != nil {
		t.Fatal(err)
	}
	if got := store.ProjectRoot("demo"); got != repo {
		t.Fatalf("root %q, want %q", got, repo)
	}
	// "add" means the same as "put"
	if err := draw(Op{"op": "add", "element": map[string]any{"id": "added", "type": "rect", "w": 100.0, "h": 50.0, "code": filepath.ToSlash(file) + ":7"}}); err != nil {
		t.Error("add: ", err)
	}
	if err := draw(Op{"op": "update", "id": "save", "props": map[string]any{"status": "later"}}); err == nil || !strings.Contains(err.Error(), "unknown status") {
		t.Error("status: ", err)
	}
	// the second link with a relative path
	if err := draw(Op{"op": "put", "element": map[string]any{"id": "load", "type": "rect", "w": 100.0, "h": 50.0, "code": "src/a.go:7"}}); err != nil {
		t.Fatal(err)
	}
	state := func() map[string]codeState {
		v, _ := store.Get(info.ID)
		return store.CodeStates(v)
	}
	if s := state(); s["save"].State != "ok" || s["load"].State != "ok" || s["save"].Lines != [2]int{3, 5} {
		t.Fatalf("ilk durum %v", s)
	}
	write("package a", "", "// yorum", "// yorum", "func Save() {", "\tdisk()", "}", "", "func Load() { x() }")
	if s := state(); s["save"].State != "moved" || s["save"].Lines != [2]int{5, 7} || s["load"].State != "changed" || s["load"].Lines != [2]int{9, 9} {
		t.Fatalf("moved / changed %v", s)
	}
	v, _ := store.Get(info.ID)
	var sb strings.Builder
	codeLines(&sb, store.CodeStates(v), v, nil)
	if out := sb.String(); !strings.Contains(out, "the lines of 1 moved") || !strings.Contains(out, "load CHANGED → src/a.go:9") {
		t.Fatal(out)
	}
	if line := elementLine(v.Elements[0]); !strings.Contains(line, "code=src/a.go:3-5") || !strings.Contains(line, "status=done") {
		t.Fatal(line)
	}
	os.Remove(file)
	if s := state(); s["save"].State != "missing" {
		t.Fatalf("deleted file %v", s)
	}

	for name, op := range map[string]Op{
		"unknown status":        {"op": "put", "element": map[string]any{"type": "rect", "status": "half"}},
		"outside the root":      {"op": "put", "element": map[string]any{"type": "rect", "code": "../x.go:1"}},
		"no such file":          {"op": "put", "element": map[string]any{"type": "rect", "code": "src/yok.go:1"}},
		"text is not an object": {"op": "put", "element": map[string]any{"type": "rect", "code": map[string]any{"file": "a"}}},
		"range reversed":        {"op": "put", "element": map[string]any{"type": "rect", "code": "src/a.go:9-3"}},
	} {
		if err := draw(op); err == nil {
			t.Errorf("%s: was accepted", name)
		}
	}
	// a hand-written link from the window cannot read outside the root
	if st := checkLink(repo, map[string]any{"file": "../../etc/passwd", "hash": "x", "lines": []any{1.0, 1.0}}); st.State != "missing" {
		t.Fatalf("read outside the root: %v", st)
	}
}

// A first link made before git init pins the root to the file's folder; once a repo appears the
// root moves to the repo's top and old links are rewritten (bug found in real use: the root got
// stuck on cad/).
func TestCodeRootUpgrade(t *testing.T) {
	store, _ := newTestBrain(t)
	info, err := store.Create("demo", "plan", "Plan")
	if err != nil {
		t.Fatal(err)
	}
	top := t.TempDir()
	os.Mkdir(filepath.Join(top, "cad"), 0o755)
	file := filepath.Join(top, "cad", "make.mjs")
	os.WriteFile(file, []byte("const a = 1;\nconst b = 2;\n"), 0o644)
	ops := []Op{{"op": "put", "element": map[string]any{"id": "stl", "type": "rect", "w": 100.0, "h": 50.0,
		"code": filepath.ToSlash(file) + ":1-2"}}}
	if err := store.linkCode(info.ID, ops); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Draw(info.ID, ops); err != nil {
		t.Fatal(err)
	}
	if got := store.ProjectRoot("demo"); got != filepath.Join(top, "cad") {
		t.Fatalf("root without a repo: %q", got)
	}
	before, _ := store.Get(info.ID)

	os.Mkdir(filepath.Join(top, ".git"), 0o755) // the user ran git init
	if got := store.ProjectRoot("demo"); got != top {
		t.Fatalf("root after git init: %q, want %q", got, top)
	}
	v, _ := store.Get(info.ID)
	if s := store.CodeStates(v)["stl"]; s.State != "ok" {
		t.Fatalf("link broke: %v (%v)", s, v.Elements[0]["code"])
	}
	if f := v.Elements[0]["code"].(map[string]any)["file"]; f != "cad/make.mjs" {
		t.Fatalf("link path %v", f)
	}
	if f := before.Elements[0]["code"].(map[string]any)["file"]; f != "make.mjs" {
		t.Fatalf("old view was edited in place: %v", f)
	}
	// now inside the repo: a new link can point outside cad/ too
	other := filepath.Join(top, "README.md")
	os.WriteFile(other, []byte("# x\n"), 0o644)
	if err := store.linkCode(info.ID, []Op{{"op": "put", "element": map[string]any{"type": "rect", "code": "README.md:1"}}}); err != nil {
		t.Fatal(err)
	}
}

func TestSplitCodeRef(t *testing.T) {
	for ref, want := range map[string][3]any{
		"C:/r/a.go:12-20": {"C:/r/a.go", 12, 20},
		"C:/r/a.go":       {"C:/r/a.go", 0, 0},
		"src/a.go:7":      {"src/a.go", 7, 7},
		"a.go:x":          {"a.go:x", 0, 0},
	} {
		p, a, b, err := splitCodeRef(ref)
		if err != nil || p != want[0] || a != want[1] || b != want[2] {
			t.Errorf("%s → %s %d %d %v", ref, p, a, b, err)
		}
	}
}
