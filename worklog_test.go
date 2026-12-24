package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// workRepo is a temporary git repository: a.go (12 lines), gone.txt, ödev.go committed.
func workRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	write := func(name, text string) {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var lines []string
	for i := 1; i <= 12; i++ {
		lines = append(lines, "line "+strings.Repeat("x", i))
	}
	write("a.go", strings.Join(lines, "\n")+"\n")
	write("gone.txt", "bye\nbye\n")
	write("sub/ödev.go", "package sub\n")
	git := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	git("add", ".")
	git("commit", "-q", "-m", "first")
	// work: lines 3-4 of a.go changed + 2 lines at the end, gone.txt deleted, ödev.go changed, new c.go and a binary file
	lines[2], lines[3] = "changed three", "changed four"
	write("a.go", strings.Join(append(lines, "new 13", "new 14"), "\n")+"\n")
	os.Remove(filepath.Join(dir, "gone.txt"))
	write("sub/ödev.go", "package sub\n\nfunc Do() {}\n")
	write("c.go", "package c\n\nfunc C() {}\n")
	write("pic.bin", "\x00\x01\x02")
	t.Cleanup(func() {}) // the repository goes with t.TempDir
	return dir
}

func TestGitChanges(t *testing.T) {
	dir := workRepo(t)
	changes, err := gitChanges(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]fileChange{}
	for _, c := range changes {
		got[c.File] = c
	}
	a := got["a.go"]
	if a.Added != 4 || a.Deleted != 2 || !slices.Equal(a.Hunks, [][2]int{{3, 4}, {13, 14}}) {
		t.Fatalf("a.go: %+v", a)
	}
	if g := got["gone.txt"]; !g.Gone || g.Deleted != 2 {
		t.Fatalf("gone.txt: %+v", g)
	}
	if c := got["c.go"]; !c.New || c.Added != 3 || !slices.Equal(c.Hunks, [][2]int{{1, 3}}) {
		t.Fatalf("c.go: %+v", c)
	}
	if b := got["pic.bin"]; !b.New || !b.Bin {
		t.Fatalf("pic.bin: %+v", b)
	}
	if o := got["sub/ödev.go"]; o.Added != 2 || len(o.Hunks) != 1 {
		t.Fatalf("unicode path: %+v (all: %v)", o, changes)
	}
	if _, err := gitChanges(dir, "--output=x"); err == nil {
		t.Fatal("option as revision accepted")
	}
}

func TestShowWorkDrawsEveryChangedFile(t *testing.T) {
	dir := workRepo(t)
	store, _ := newTestBrain(t)
	if _, err := store.Create("demo", "job", "İş"); err != nil {
		t.Fatal(err)
	}
	in := workIn{Board: "job", Title: "Deneme", Summary: "Kod kartı eklendi.", Root: dir, Checks: []string{"go test ✓"},
		Files: []workFile{
			{File: "a.go", Why: "satırları düzeltir", Part: "Sunucu"},
			{File: filepath.Join(dir, "c.go"), Why: "yeni yardımcı", Part: "Sunucu"},
			{File: "sub/ödev.go", Why: "Do eklendi", Part: "Alt", Lines: "3"},
			{File: "nope.go", Why: "yok"},
		}}
	out, err := showWork(store, in)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"5 files", "NOT EXPLAINED", "gone.txt", "pic.bin", "NOT CHANGED (not drawn): nope.go"} {
		if !strings.Contains(out.Text, want) {
			t.Fatalf("result lacks %q:\n%s", want, out.Text)
		}
	}
	v, _ := store.Get("job")
	byID := map[string]Element{}
	for _, e := range v.Elements {
		byID[str(e, "id")] = e
	}
	a := byID["work-file-a-go"]
	if a == nil || !strings.HasPrefix(str(a, "label"), "a.go  ·  +4 −2\nsatırları") {
		t.Fatalf("a.go box: %v", a)
	}
	if l, _ := a["code"].(map[string]any); l == nil || str(l, "file") != "a.go" {
		t.Fatalf("a.go not linked: %v", a["code"])
	} else if from, to := linkLines(l); from != 3 || to != 4 {
		t.Fatalf("a.go link %d-%d, want the first biggest hunk 3-4", from, to)
	}
	if l, _ := byID["work-file-sub-dev-go"]["code"].(map[string]any); l == nil || str(l, "file") != "sub/ödev.go" {
		t.Fatalf("unicode box: %v", byID["work-file-sub-dev-go"])
	}
	if g := byID["work-file-gone-txt"]; g == nil || g["code"] != nil || str(g, "stroke") != palette["gray"][0] {
		t.Fatalf("unexplained deleted file: %v", g)
	}
	if byID["work-title"] == nil || !strings.Contains(str(byID["work-summary"], "text"), "go test ✓") {
		t.Fatal("title / summary missing")
	}
	// the colour legend: one chip per box colour, in the colours the boxes use
	for key, color := range map[string]string{"changed": "blue", "new": "green", "gone": "red", "unexplained": "gray"} {
		chip, text := byID["work-legend-"+key], byID["work-legend-"+key+"-text"]
		if chip == nil || text == nil || str(chip, "fill") != palette[color][1] || str(text, "text") == "" {
			t.Fatalf("legend %s: %v %v", key, chip, text)
		}
	}
	if byID["work-legend-earlier"] != nil {
		t.Fatal("no earlier work here: no dashed chip")
	}
	if num(byID["work-part-1"], "y", 0) < num(byID["work-legend-changed"], "y", 0)+20 {
		t.Fatal("the legend must sit above the columns")
	}
	if p := store.ProjectRoot("demo"); p != filepath.Clean(dir) {
		// the git root may come back as a short path / with other capitals: is it the same folder?
		if a, _ := os.Stat(p); a == nil || !sameDir(p, dir) {
			t.Fatalf("project root %q, want %q", p, dir)
		}
	}

	// Code card: the changed lines 3, 4 of a.go (link 3-4, with context 1-7)
	cv, err := store.CodeView("job", "work-file-a-go")
	if err != nil {
		t.Fatal(err)
	}
	// the link 3-4 (with context 1-7) and 13-14 at the end (with context 10-14) are two pieces
	if len(cv.Parts) != 2 || cv.Parts[0].Start != 1 || len(cv.Parts[0].Lines) != 7 || cv.Parts[0].Lines[2] != "changed three" ||
		cv.Parts[1].Start != 10 || len(cv.Parts[1].Lines) != 5 || !slices.Equal(cv.Changed, []int{3, 4, 13, 14}) || cv.State != "ok" {
		t.Fatalf("code view: %+v", cv)
	}
	// the deleted old lines 3-4 are before the new ones; nothing deleted for lines added at the end
	if len(cv.Removed) != 1 || cv.Removed[0].Before != 3 || !slices.Equal(cv.Removed[0].Lines, []string{"line xxx", "line xxxx"}) {
		t.Fatalf("removed lines: %+v", cv.Removed)
	}
	if cv, _ := store.CodeView("job", "work-file-c-go"); !slices.Equal(cv.Changed, []int{1, 2, 3}) || cv.Removed != nil {
		t.Fatalf("new file should be all changed: %+v", cv)
	}
	if _, err := store.CodeView("job", "work-title"); err == nil {
		t.Fatal("element without code opened")
	}

	// When everything is explained the grey column goes, the boxes stay in place.
	in.Files = append(in.Files[:3], workFile{File: "gone.txt", Why: "artık gerekmiyor", Part: "Sunucu"}, workFile{File: "pic.bin", Why: "simge", Part: "Alt"})
	out, err = showWork(store, in)
	if err != nil || strings.Contains(out.Text, "NOT EXPLAINED") || !strings.Contains(out.Text, "deleted: work-part-3") {
		t.Fatalf("second call: %v\n%s", err, out.Text)
	}
	v, _ = store.Get("job")
	for _, e := range v.Elements {
		if str(e, "id") == "work-file-gone-txt" && (str(e, "stroke") != palette["red"][0] || !strings.Contains(str(e, "label"), "deleted −2")) {
			t.Fatalf("deleted file box: %v", e)
		}
	}
}

func TestShowWorkSinceCommit(t *testing.T) {
	dir := workRepo(t)
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-qm", "work"}} {
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	store, _ := newTestBrain(t)
	store.Create("demo", "job", "İş")
	files := []workFile{{File: "a.go", Why: "düzeltme"}}
	if _, err := showWork(store, workIn{Board: "job", Title: "x", Root: dir, Files: files}); err == nil || !strings.Contains(err.Error(), "no changed file") {
		t.Fatalf("everything is committed: %v", err)
	}
	out, err := showWork(store, workIn{Board: "job", Title: "x", Root: dir, Files: files, Since: "HEAD~1"})
	if err != nil || !strings.Contains(out.Text, "NOT EXPLAINED") {
		t.Fatalf("%v %s", err, out.Text)
	}
	cv, err := store.CodeView("job", "work-file-a-go")
	if err != nil || cv.Base != "HEAD~1" || !slices.Equal(cv.Changed, []int{3, 4, 13, 14}) {
		t.Fatalf("code view against the commit: %+v %v", cv, err)
	}
}

func TestShowWorkSkipsTheBoardsOwnFile(t *testing.T) {
	dir := workRepo(t)
	os.MkdirAll(filepath.Join(dir, "data", "projects", "demo"), 0o755)
	os.WriteFile(filepath.Join(dir, "data", "projects", "demo", "job.json"), []byte("{}\n"), 0o644)
	store, _ := newTestBrain(t)
	store.Create("demo", "job", "İş")
	if _, err := showWork(store, workIn{Board: "job", Title: "x", Root: dir, Files: []workFile{{File: "data/projects/demo/job.json", Why: "tahta"}}}); err != nil {
		t.Fatal(err)
	}
	v, _ := store.Get("job")
	for _, e := range v.Elements {
		if str(e, "id") == "work-file-data-projects-demo-job-json" && e["code"] != nil {
			t.Fatal("the board's own file is linked: it changes on every draw")
		}
	}
}

func sameDir(a, b string) bool {
	x, err1 := os.Stat(a)
	y, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(x, y)
}

func TestDiffHunks(t *testing.T) {
	diff := "diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -3,2 +3,2 @@ func\n-a\n+b\n@@ -10 +10,0 @@\n-gone\n@@ -20,0 +21 @@\n+new\n--- a/y\n+++ /dev/null\n@@ -1 +0,0 @@\n"
	h := diffHunks(diff)
	if !slices.Equal(h["x"], [][2]int{{3, 4}, {21, 21}}) || len(h) != 1 {
		t.Fatalf("%v", h)
	}
}

// Second work on the same board: files explained in the earlier drawing and not committed are not "not explained" but named in one box.
func TestShowWorkSecondJobOnTheSameBoard(t *testing.T) {
	dir := workRepo(t)
	store, _ := newTestBrain(t)
	store.Create("demo", "job", "İş")
	first := []workFile{{File: "a.go", Why: "a"}, {File: "gone.txt", Why: "g"}, {File: "sub/ödev.go", Why: "s"}, {File: "c.go", Why: "c"}, {File: "pic.bin", Why: "p"}}
	if _, err := showWork(store, workIn{Board: "job", Title: "bir", Root: dir, Files: first}); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "README.md"), []byte("# x\n"), 0o644)
	out, err := showWork(store, workIn{Board: "job", ID: "work-readme", Title: "iki", Root: dir, Files: []workFile{{File: "README.md", Why: "belge"}}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.Text, "NOT EXPLAINED") || !strings.Contains(out.Text, "FROM EARLIER WORK") || !strings.Contains(out.Text, "a.go") {
		t.Fatalf("out: %s", out.Text)
	}
	v, _ := store.Get("job")
	var files, earlier []string
	dashed := false // the legend explains the earlier-work box too
	for _, e := range v.Elements {
		if str(e, "group") != "work-readme" {
			continue
		}
		dashed = dashed || str(e, "id") == "work-readme-legend-earlier" && str(e, "strokeStyle") == "dashed"
		if f := str(e, "file"); f != "" {
			files = append(files, f)
		}
		if str(e, "id") == "work-readme-earlier" {
			earlier = append(earlier, str(e, "label"))
		}
	}
	if !slices.Equal(files, []string{"README.md"}) || len(earlier) != 1 || !strings.Contains(earlier[0], "sub/ödev.go") || !dashed {
		t.Fatalf("files %v earlier %v", files, earlier)
	}
	// An earlier file changed again and explained in this work becomes a normal box.
	out, err = showWork(store, workIn{Board: "job", ID: "work-readme", Title: "iki", Root: dir, Files: []workFile{{File: "README.md", Why: "belge"}, {File: "a.go", Why: "yine"}}})
	if err != nil || !strings.Contains(out.Text, "2 files") {
		t.Fatalf("%v %s", err, out.Text)
	}
}

// A pure deletion (d = 0) falls before the line behind it; a deleted line starting with "--" (SQL comment) does not get lost; a very long one is cut.
func TestDiffGone(t *testing.T) {
	long := strings.Repeat("-x\n", maxGone+5)
	diff := "--- a/q.sql\n+++ b/q.sql\n@@ -4,2 +3,0 @@\n--- eski yorum\n-SELECT 1;\n@@ -10 +8 @@\n-a\n+b\n@@ -20,45 +18,0 @@\n" + long
	got := diffGone(diff)
	if len(got) != 3 || got[0].Before != 4 || !slices.Equal(got[0].Lines, []string{"-- eski yorum", "SELECT 1;"}) ||
		got[1].Before != 8 || !slices.Equal(got[1].Lines, []string{"a"}) || len(got[2].Lines) != maxGone || got[2].More != 5 {
		t.Fatalf("%+v", got)
	}
}
