package main

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// projectBoard: the work in workRepo (a.go changed, gone.txt deleted, new c.go …) is the project of a board.
func projectBoard(t *testing.T) (*Store, string) {
	dir := workRepo(t)
	store, _ := newTestBrain(t)
	store.SetProjectRoot("demo", dir)
	if _, err := store.Create("demo", "job", "İş"); err != nil {
		t.Fatal(err)
	}
	return store, dir
}

func TestProjectFiles(t *testing.T) {
	store, _ := projectBoard(t)
	store.Apply("job", []Op{{"op": "put", "element": Element{"id": "box", "type": "rect", "x": 0.0, "y": 0.0, "w": 10.0, "h": 10.0,
		"code": map[string]any{"file": "a.go", "lines": []any{1.0, 2.0}, "hash": "x"}}}}, "test", "claude")
	v, err := store.ProjectFiles("job")
	if err != nil {
		t.Fatal(err)
	}
	if !v.Git || v.Branch == "" || len(v.Changed) != 5 || !strings.Contains(strings.Join(v.All, ","), "sub/ödev.go") || strings.Join(v.Linked, ",") != "a.go" {
		t.Fatalf("%+v", v)
	}
	if _, err := store.ProjectFiles("nope"); err == nil {
		t.Fatal("unknown board")
	}
}

func TestFileViewBlame(t *testing.T) {
	store, _ := projectBoard(t)
	steps := []ChatEntry{
		{Role: "user", Text: "değiştir"},
		{Role: "tool", Tool: "Edit", File: "a.go", Text: "Edit · a.go", Old: "line xxx\nline xxxx", New: "changed three\nchanged four", Time: time.Unix(1700000000, 0)},
	}
	v, err := store.FileView("job", "a.go", steps)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Lines) != 14 || len(v.Changed) != 2 {
		t.Fatalf("lines %d changed %v", len(v.Lines), v.Changed)
	}
	who := map[int]blameRange{}
	for _, b := range v.Blame {
		for n := b.From; n <= b.To; n++ {
			who[n] = b
		}
	}
	if who[1].Rev == "" || who[1].Who != "t" || who[1].Text != "first" {
		t.Fatalf("line 1: %+v", who[1])
	}
	if who[3].Who != "Claude" || who[3].Step != 2 || who[4].Step != 2 {
		t.Fatalf("lines 3-4 written by Claude's step: %+v %+v", who[3], who[4])
	}
	if who[13].Who != "not committed" {
		t.Fatalf("line 13: %+v", who[13])
	}
	if _, err := store.FileView("job", "../outside.go", nil); err == nil {
		t.Fatal("outside the root was read")
	}
	if b, _ := store.FileView("job", "pic.bin", nil); !b.Bin {
		t.Fatal("binary file")
	}
}

func TestSaveFile(t *testing.T) {
	store, dir := projectBoard(t)
	os.WriteFile(dir+"/crlf.txt", []byte("one\r\ntwo\r\n"), 0o644)
	v, err := store.FileView("job", "crlf.txt", nil)
	if err != nil || v.Hash == "" {
		t.Fatalf("hash %q %v", v.Hash, err)
	}
	hash, err := store.SaveFile("job", "crlf.txt", "one\ntwo\nthree", v.Hash)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dir + "/crlf.txt"); string(b) != "one\r\ntwo\r\nthree\r\n" {
		t.Fatalf("line endings not kept: %q", b)
	}
	if _, err := store.SaveFile("job", "crlf.txt", "stale", v.Hash); err == nil {
		t.Fatal("a stale base overwrote the file")
	}
	if _, err := store.SaveFile("job", "crlf.txt", "again", hash); err != nil {
		t.Fatal("the hash returned by a save must allow the next one:", err)
	}
	if _, err := store.SaveFile("job", "../outside.go", "x", ""); err == nil {
		t.Fatal("wrote outside the root")
	}
	b, _ := store.FileView("job", "pic.bin", nil)
	if _, err := store.SaveFile("job", "pic.bin", "x", b.Hash); err == nil {
		t.Fatal("binary file was edited")
	}
}

func TestTimeline(t *testing.T) {
	store, _ := projectBoard(t)
	now := time.Now()
	chat := []ChatEntry{
		{Role: "user", Text: "ayak ekle", Time: now.Add(-3 * time.Minute)},
		{Role: "tool", Tool: "Read", Text: "Read · a.go", Time: now.Add(-170 * time.Second)},
		{Role: "tool", Tool: "ask_approval", Text: "ask_approval", Out: "no answer yet (the card …)", Time: now.Add(-160 * time.Second)},
		{Role: "tool", Tool: "ask_approval", Text: "ask_approval", Out: "✓ the user approved the plan.", Time: now.Add(-150 * time.Second)},
		{Role: "tool", Tool: "Edit", File: "a.go", Text: "Edit · a.go", Old: "x", New: "y\nz", Time: now.Add(-2 * time.Minute)},
		{Role: "tool", Tool: "Bash", Text: "Bash · go test ./...", Out: "FAIL", Err: true, Time: now.Add(-90 * time.Second)},
		{Role: "tool", Tool: "apply_ops", Text: "apply_ops", Time: now.Add(-time.Second)},
	}
	store.Apply("job", []Op{{"op": "put", "element": Element{"id": "drawn", "type": "rect", "x": 0.0, "y": 0.0, "w": 10.0, "h": 10.0, "label": "Ayak"}}}, "test", "claude")
	store.Edit("job", []Op{{"op": "put", "element": Element{"id": "mine", "type": "rect", "x": 0.0, "y": 0.0, "w": 10.0, "h": 10.0, "label": "Tabla"}}}, "browser", nil, nil)
	store.Edit("job", []Op{{"op": "update", "id": "mine", "props": map[string]any{"x": 50.0}}}, "browser", nil, nil)
	ev := store.Timeline("job", chat)
	var titles []string
	byTitle := map[string]timeEvent{}
	for _, e := range ev {
		titles = append(titles, e.Kind+":"+e.Title)
		byTitle[e.Title] = e
	}
	all := strings.Join(titles, "\n")
	for _, want := range []string{"ask:you: ayak ekle", "read:", "claude:✓ Plan approved", "claude:✎ a.go +2 −1", "claude:▶ go test ./...", "commit:", "user:you added: “Tabla”"} {
		if !strings.Contains(all, want) {
			t.Fatalf("missing %q in\n%s", want, all)
		}
	}
	if strings.Count(all, "approved") != 1 {
		t.Fatalf("waiting returns of the gate shown:\n%s", all)
	}
	if e := byTitle["▶ go test ./..."]; e.State != "fail" || e.Step != 6 {
		t.Fatalf("command: %+v", e)
	}
	if d := byTitle["drew: “Ayak”"]; d.Kind != "claude" || strings.Join(d.IDs, ",") != "drawn" {
		t.Fatalf("Claude's drawing not attached to its step: %+v\n%s", d, all)
	}
	if u := byTitle["you added: “Tabla”"]; strings.Join(u.IDs, ",") != "mine" || strings.Count(all, "you added") != 1 {
		t.Fatalf("user's edits not merged: %+v\n%s", u, all)
	}
}

func TestProjectDiff(t *testing.T) {
	store, _ := projectBoard(t)
	text, _, err := store.Diff("job", "")
	if err != nil || !strings.Contains(text, "+changed three") || !strings.Contains(text, "+++ b/c.go (new)") {
		t.Fatalf("%v\n%s", err, text)
	}
	text, _, err = store.Diff("job", "HEAD")
	if err != nil || !strings.Contains(text, "first") {
		t.Fatalf("%v\n%s", err, text)
	}
	if _, _, err := store.Diff("job", "--output=x"); err == nil {
		t.Fatal("option as rev")
	}
}

func TestPermDiff(t *testing.T) {
	edit, _ := json.Marshal(map[string]any{"file_path": "a.go", "old_string": "a\nb", "new_string": "c"})
	if got := strings.Join(permDiff("Edit", edit, ""), "|"); got != "-a|-b|+c" {
		t.Fatal(got)
	}
	write, _ := json.Marshal(map[string]any{"file_path": "new.go", "content": strings.Repeat("x\n", 50)})
	got := permDiff("Write", write, t.TempDir())
	if len(got) != 41 || !strings.HasPrefix(got[40], "… 10 more lines") {
		t.Fatalf("%d %v", len(got), got[len(got)-1])
	}
	if permDiff("Bash", []byte(`{"command":"ls"}`), "") != nil {
		t.Fatal("command has no diff")
	}
}

func TestStepEntryAndResultText(t *testing.T) {
	dir := t.TempDir()
	in, _ := json.Marshal(map[string]any{"file_path": dir + "/sub/x.go", "old_string": "a", "new_string": "b"})
	e := stepEntry("Edit · sub/x.go", "Edit", in, dir)
	if e.File != "sub/x.go" || e.Old != "a" || e.New != "b" || e.Tool != "Edit" {
		t.Fatalf("%+v", e)
	}
	if resultText(json.RawMessage(`"ok"`)) != "ok" || resultText(json.RawMessage(`[{"type":"text","text":"a"},{"type":"image"},{"type":"text","text":"b"}]`)) != "a\nb" {
		t.Fatal("resultText")
	}
}

func TestBoardAt(t *testing.T) {
	store, _ := projectBoard(t)
	box := func(id string, x float64) Op {
		return Op{"op": "put", "element": Element{"id": id, "type": "rect", "x": x, "y": 0.0, "w": 50.0, "h": 30.0, "label": id}}
	}
	step := func(ops ...Op) time.Time {
		t.Helper()
		if _, _, err := store.Apply("job", ops, "test", "user"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Millisecond)
		j := store.Journal("job")
		return j[len(j)-1].Time
	}
	ids := func(els []Element) string {
		var out []string
		for _, e := range els {
			out = append(out, fmt.Sprintf("%s@%v", str(e, "id"), e["x"]))
		}
		return strings.Join(out, ",")
	}
	t1 := step(box("a", 0), box("b", 100))
	t2 := step(Op{"op": "update", "id": "a", "props": map[string]any{"x": 300.0}})
	t3 := step(Op{"op": "remove", "ids": []any{"b"}}, box("c", 500))
	t4 := step(Op{"op": "order", "ids": []any{"c", "a"}})
	for _, c := range []struct {
		at   time.Time
		want string
	}{
		{t1, "a@0,b@100"},
		{t2, "a@300,b@100"},
		{t3, "a@300,c@500"},
		{t4, "c@500,a@300"},
		{t1.Add(-time.Second), ""},
	} {
		els, exact, err := store.BoardAt("job", c.at)
		if err != nil || !exact || ids(els) != c.want {
			t.Errorf("at %v: %q exact=%v err=%v, want %q", c.at, ids(els), exact, err, c.want)
		}
	}
	// deleting goes into the journal too, and every event of the timeline has a "state at that moment" time
	tl := store.Timeline("job", nil)
	if len(tl) == 0 || slices.ContainsFunc(tl, func(e timeEvent) bool { return e.At == "" }) {
		t.Fatalf("timeline: %+v", tl)
	}
	// a change without a record: approximate
	os.Remove(store.undoPath("job"))
	if _, exact, _ := store.BoardAt("job", t1); exact {
		t.Fatal("missing undo data must say approximate")
	}
}

// A step without a result must not look done: waiting for permission, running, refused; steps of older work are left alone.
func TestMarkLive(t *testing.T) {
	now := time.Now()
	chat := []ChatEntry{
		{Role: "user", Text: "eski iş", Time: now},
		{Role: "tool", Text: "Edit · a.go", Tool: "Edit", Time: now},                                              // old, without a result: left alone
		{Role: "tool", Text: "Bash · rm x", Tool: "Bash", Out: "the user did not allow it", Err: true, Time: now}, // refused
		{Role: "user", Text: "yeni iş", Time: now},
		{Role: "tool", Text: "Read · b.go", Tool: "Read", Out: "…", Time: now},
		{Role: "tool", Text: "Edit · b.go", Tool: "Edit", Time: now},    // waiting for permission
		{Role: "tool", Text: "Bash · go test", Tool: "Bash", Time: now}, // running (did not ask for permission)
	}
	var events []timeEvent
	for i := range chat {
		if chat[i].Role == "tool" {
			events = append(events, timeEvent{Kind: "claude", Step: i + 1})
		}
	}
	perms := []*Permission{{ID: "perm-7", Tool: "dosya düzenlemek istiyor", name: "Edit"}}
	got := markLive(slices.Clone(events), chat, perms, true)
	want := []string{"", "denied", "", "wait", "run"}
	for i, ev := range got {
		if ev.State != want[i] {
			t.Errorf("step %d: %q, want %q (%s)", ev.Step, ev.State, want[i], ev.Detail)
		}
	}
	if got[3].Perm != "perm-7" || !strings.Contains(got[3].Detail, "dosya düzenlemek") {
		t.Errorf("wait: %+v", got[3])
	}
	// once the work ends no "running" / "waiting for permission" stays; a refusal stays
	got = markLive(slices.Clone(events), chat, nil, false)
	if got[3].State != "" || got[4].State != "" || got[1].State != "denied" {
		t.Errorf("after run: %+v", got)
	}
}
