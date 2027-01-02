package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const testKey = "sk-ant-not-a-real-key"

// dataFolder fills a folder with one file of every kind Sketchback keeps.
func dataFolder(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	putFiles(t, dir, map[string]string{
		"brain.json":                 `{"version":1,"notes":[]}`,
		"projects/demo/project.json": `{"title":"Demo"}`,
		"projects/demo/plan.json":    `{"title":"Plan","elements":[]}`,
		"projects/demo/map.json":     `{"title":"Map","elements":[]}`,
		"images/a.webp":              "picture",
		"models/b.stl":               "model",
		"history/plan.jsonl":         "{}\n",
		"signals.json":               "[]",
		"chats/plan.json":            `{"display":[]}`,
		"settings.json":              `{"language":"tr","api_key":"` + testKey + `","model":"auto"}`,
		"usage.json":                 `{"spent":1}`,
		"server.log":                 "log",
		"backups/brain-2027.json":    "{}",
	})
	return dir
}

func putFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// contents reads the folder back, without the backups themselves.
func contents(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		if rel = filepath.ToSlash(rel); !strings.HasPrefix(rel, "backups/") {
			data, err := os.ReadFile(path)
			out[rel] = string(data)
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func same(t *testing.T, what string, got, want map[string]string) {
	t.Helper()
	if maps.Equal(got, want) {
		return
	}
	for name, text := range want {
		if g, ok := got[name]; !ok || g != text {
			t.Errorf("%s: %s is %q, want %q", what, name, g, text)
		}
	}
	for name := range got {
		if _, ok := want[name]; !ok {
			t.Errorf("%s: %s should not be there", what, name)
		}
	}
}

func backupOf(t *testing.T, dir string, chats bool) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "all.zip")
	if _, err := saveBackup(dir, path, chats, nil); err != nil {
		t.Fatal(err)
	}
	return path
}

func zipNames(t *testing.T, path string) map[string]string {
	t.Helper()
	z, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	out := map[string]string{}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(r)
		r.Close()
		out[f.Name] = string(data)
	}
	return out
}

func TestBackupHoldsEverythingButTheKey(t *testing.T) {
	dir := dataFolder(t)
	path := filepath.Join(t.TempDir(), "all.zip")
	info, err := saveBackup(dir, path, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if info.Projects != 1 || info.Boards != 2 || !info.Chats {
		t.Fatalf("counted %+v", info)
	}
	in := zipNames(t, path)
	for name, text := range in {
		if strings.Contains(text, testKey) {
			t.Errorf("the API key is in %s", name)
		}
	}
	for _, name := range []string{"brain.json", "projects/demo/plan.json", "images/a.webp", "models/b.stl", "history/plan.jsonl", "signals.json", "chats/plan.json"} {
		if _, ok := in[name]; !ok {
			t.Errorf("%s is missing", name)
		}
	}
	for _, name := range []string{"usage.json", "server.log", "backups/brain-2027.json"} {
		if _, ok := in[name]; ok {
			t.Errorf("%s should stay out", name)
		}
	}
	if !strings.Contains(in["settings.json"], `"model"`) {
		t.Errorf("the other settings are lost: %s", in["settings.json"])
	}
	// the key is found however it is spelled: reading the settings does not look at capitals either
	putFiles(t, dir, map[string]string{"settings.json": `{"API_Key":"` + testKey + `"}`})
	if s := zipNames(t, backupOf(t, dir, false)); strings.Contains(s["settings.json"], testKey) {
		t.Error("a key written with capitals went into the backup")
	}
}

func TestRestoreBringsEverythingBack(t *testing.T) {
	dir := dataFolder(t)
	old := time.Date(2026, 5, 4, 3, 2, 1, 0, time.UTC)
	board := filepath.Join(dir, "projects", "demo", "plan.json")
	if err := os.Chtimes(board, old, old); err != nil {
		t.Fatal(err)
	}
	before := contents(t, dir)
	path := backupOf(t, dir, true)

	putFiles(t, dir, map[string]string{
		"projects/demo/plan.json": `{"title":"Changed"}`, "projects/late/new.json": `{}`, "routes.json": "[]",
		"usage.json": `{"spent":2}`, "settings.json": `{"language":"en","api_key":"new-key"}`, "chats/late.json": "{}",
	})
	changed := contents(t, dir)
	if _, err := stageRestore(dir, path); err != nil {
		t.Fatal(err)
	}
	same(t, "nothing moves before the restart", contents(t, dir), changed)

	done, err := applyRestore(dir)
	if err != nil || done == nil || !done.OK {
		t.Fatalf("restore: %+v, %v", done, err)
	}
	got := contents(t, dir)
	var set map[string]string
	if err := json.Unmarshal([]byte(got["settings.json"]), &set); err != nil {
		t.Fatal(err)
	}
	if set["api_key"] != "new-key" || set["language"] != "tr" {
		t.Errorf("settings: %v; the key of this computer and the language of the backup were expected", set)
	}
	delete(got, "settings.json")
	delete(before, "settings.json")
	before["usage.json"] = `{"spent":2}` // not in the backup: what was spent stays spent
	same(t, "restored", got, before)
	if st, err := os.Stat(board); err != nil || !st.ModTime().Equal(old) {
		t.Errorf("the date of the board became %v", st.ModTime())
	}
	if again, err := applyRestore(dir); again != nil || err != nil {
		t.Errorf("the next start restored again: %+v, %v", again, err)
	}

	// the copy made on the way leads back to where the user was
	copies := safetyCopies(dir)
	if len(copies) != 1 {
		t.Fatalf("copies: %v", copies)
	}
	if _, err := stageRestore(dir, copies[0]); err != nil {
		t.Fatal(err)
	}
	if done, err := applyRestore(dir); err != nil || !done.OK {
		t.Fatalf("going back: %+v, %v", done, err)
	}
	got = contents(t, dir)
	delete(got, "settings.json")
	delete(changed, "settings.json")
	same(t, "gone back", got, changed)
}

func TestRestoreWithoutChatsKeepsTheChats(t *testing.T) {
	dir := dataFolder(t)
	path := backupOf(t, dir, false)
	if _, ok := zipNames(t, path)["chats/plan.json"]; ok {
		t.Fatal("the chats went along unasked")
	}
	putFiles(t, dir, map[string]string{"chats/plan.json": "newer"})
	if _, err := stageRestore(dir, path); err != nil {
		t.Fatal(err)
	}
	if done, err := applyRestore(dir); err != nil || !done.OK {
		t.Fatal(done, err)
	}
	if got := contents(t, dir)["chats/plan.json"]; got != "newer" {
		t.Errorf("the chat became %q", got)
	}
}

func TestDamagedBackupsAreRefused(t *testing.T) {
	manifest := func(format int) string {
		return string(jsonBytes(backupInfo{Format: format, Version: "v1", Projects: 1, Boards: 1}))
	}
	good := map[string]string{backupManifest: manifest(1), "projects/demo/project.json": "{}", "projects/demo/a.json": "{}"}
	with := func(name, text string) map[string]string {
		m := maps.Clone(good)
		m[name] = text
		return m
	}
	without := maps.Clone(good)
	delete(without, "projects/demo/a.json")
	pack := func(files map[string]string) []byte {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		for name, text := range files {
			w, _ := z.Create(name)
			io.WriteString(w, text)
		}
		z.Close()
		return b.Bytes()
	}
	// the letters of a file are stored as they are here, so that one can be changed
	var flipped bytes.Buffer
	z := zip.NewWriter(&flipped)
	for name, text := range good {
		w, _ := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		io.WriteString(w, text)
	}
	w, _ := z.CreateHeader(&zip.FileHeader{Name: "images/x.webp", Method: zip.Store})
	io.WriteString(w, "PICTURE")
	z.Close()

	whole := pack(good)
	cases := map[string][]byte{
		"not a zip":             []byte("hello"),
		"cut short":             whole[:len(whole)/2],
		"another zip":           pack(map[string]string{"a.txt": "a"}),
		"a newer format":        pack(with(backupManifest, manifest(backupFormat+1))),
		"out of the folder":     pack(with("projects/../../evil.json", "{}")),
		"an absolute path":      pack(with("/evil.json", "{}")),
		"a drive":               pack(with("projects/C:evil.json", "{}")),
		"a backslash":           pack(with(`projects\..\..\evil.json`, "{}")),
		"an unknown place":      pack(with("usage.json", "{}")),
		"a file for a folder":   pack(with("images", "x")),
		"chats it does not say": pack(with("chats/a.json", "{}")),
		"a board is missing":    pack(without),
		"a broken brain":        pack(with("brain.json", "{")),
		"changed bytes":         bytes.Replace(flipped.Bytes(), []byte("PICTURE"), []byte("PICTURF"), 1),
	}
	for name, data := range cases {
		dir := dataFolder(t)
		before := contents(t, dir)
		path := filepath.Join(t.TempDir(), "x.zip")
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := checkBackup(path); err == nil {
			t.Errorf("%s: the check let it pass", name)
		}
		if _, err := stageRestore(dir, path); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if done, err := applyRestore(dir); done != nil || err != nil {
			t.Errorf("%s: something was left to restore: %+v, %v", name, done, err)
		}
		same(t, name, contents(t, dir), before)
	}
	path := filepath.Join(t.TempDir(), "good.zip")
	_ = os.WriteFile(path, whole, 0o644)
	if _, err := checkBackup(path); err != nil {
		t.Errorf("the good one is refused: %v", err)
	}
}

// A move that fails (a program holds a file) puts back what has moved already.
func TestFailedRestorePutsTheDataBack(t *testing.T) {
	dir := dataFolder(t)
	path := backupOf(t, dir, true)
	putFiles(t, dir, map[string]string{"projects/demo/plan.json": "today", "images/new.webp": "today"})
	before := contents(t, dir)
	defer func(f func(a, b string) error, n int) { moveFile, moveTries = f, n }(moveFile, moveTries)
	moveTries = 1
	for _, held := range []string{filepath.Join("old", "images"), filepath.Join("new", "models"), filepath.Join("new", "settings.json")} {
		if _, err := stageRestore(dir, path); err != nil {
			t.Fatal(err)
		}
		moveFile = func(a, b string) error {
			if strings.HasSuffix(a, held) || strings.HasSuffix(b, held) {
				return errors.New("held by another program")
			}
			return os.Rename(a, b)
		}
		done, err := applyRestore(dir)
		if err != nil || done == nil || done.OK || !strings.Contains(done.Error, "held") {
			t.Fatalf("%s: %+v, %v", held, done, err)
		}
		same(t, held, contents(t, dir), before)
		if last := lastRestore(dir); last == nil || last.OK {
			t.Errorf("%s: the window is not told: %+v", held, last)
		}
		if again, err := applyRestore(dir); again != nil || err != nil {
			t.Errorf("%s: tried again by itself: %+v, %v", held, again, err)
		}
	}
}

// The computer goes off in the middle: the next start puts the old data back, wherever it stopped.
func TestInterruptedRestorePutsTheDataBack(t *testing.T) {
	defer func(f func(a, b string) error, n int) { moveFile, moveTries = f, n }(moveFile, moveTries)
	moveTries = 1
	for stop := 0; ; stop++ {
		dir := dataFolder(t)
		path := backupOf(t, dir, true)
		putFiles(t, dir, map[string]string{"projects/demo/plan.json": "today", "routes.json": "[1]"})
		_ = os.Remove(filepath.Join(dir, "signals.json")) // there is one in the backup, none today
		before := contents(t, dir)
		if _, err := stageRestore(dir, path); err != nil {
			t.Fatal(err)
		}
		moves, off := 0, false
		moveFile = func(a, b string) error {
			if moves++; moves > stop {
				off = true
				panic("the computer went off")
			}
			return os.Rename(a, b)
		}
		func() {
			defer func() { _ = recover() }()
			_, _ = applyRestore(dir)
		}()
		moveFile = os.Rename
		if !off {
			if stop < 10 {
				t.Fatalf("only %d moves were interrupted", stop)
			}
			return
		}
		done, err := applyRestore(dir)
		if err != nil || done == nil || done.OK {
			t.Fatalf("after %d moves: %+v, %v", stop, done, err)
		}
		same(t, "interrupted", contents(t, dir), before)
		if t.Failed() {
			t.Fatalf("stopped after %d moves", stop)
		}
	}
}

// When even putting back fails the program must not start on half of the data; the next start tries again.
func TestRestoreThatCannotBePutBackStopsTheProgram(t *testing.T) {
	dir := dataFolder(t)
	path := backupOf(t, dir, true)
	putFiles(t, dir, map[string]string{"projects/demo/plan.json": "today"})
	before := contents(t, dir)
	if _, err := stageRestore(dir, path); err != nil {
		t.Fatal(err)
	}
	defer func(f func(a, b string) error, n int) { moveFile, moveTries = f, n }(moveFile, moveTries)
	moveTries = 1
	moves := 0
	moveFile = func(a, b string) error {
		if moves++; moves > 5 {
			return errors.New("held")
		}
		return os.Rename(a, b)
	}
	if _, err := applyRestore(dir); err == nil {
		t.Fatal("the program would start on half of the data")
	}
	moveFile = os.Rename
	if done, err := applyRestore(dir); err != nil || done == nil || done.OK {
		t.Fatal(done, err)
	}
	same(t, "the next start", contents(t, dir), before)
}

func TestSafetyCopiesAreFew(t *testing.T) {
	dir := dataFolder(t)
	path := backupOf(t, dir, true)
	for range keptSafetyCopies + 2 {
		if _, err := stageRestore(dir, path); err != nil {
			t.Fatal(err)
		}
		if done, err := applyRestore(dir); err != nil || !done.OK {
			t.Fatal(done, err)
		}
	}
	if n := len(safetyCopies(dir)); n != keptSafetyCopies {
		t.Errorf("%d copies are kept", n)
	}
	if _, err := os.Stat(filepath.Join(dir, "backups", "brain-2027.json")); err != nil {
		t.Error("the daily backup of the brain went away")
	}
}

func TestBackupFromTheWindow(t *testing.T) {
	store, brain := newTestBrain(t)
	agent := NewAgent(store.dir, store, store.hub, brain, nil)
	restarts := 0
	api := &API{store: store, hub: store.hub, brain: brain, agent: agent, restart: func() { restarts++ }}
	call := func(h http.HandlerFunc, in any) (int, map[string]any) {
		t.Helper()
		w := httptest.NewRecorder()
		h(w, httptest.NewRequest("POST", "/", bytes.NewReader(jsonBytes(in))))
		out := map[string]any{}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	board, err := store.Create("demo", "", "Fresh")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Apply(board.ID, []Op{{"op": "put", "element": map[string]any{"id": "late", "type": "rect", "x": 1, "y": 1, "w": 10, "h": 10}}}, "", "user"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "all.zip")
	if code, out := call(api.makeBackup, map[string]any{"path": path}); code != 200 || out["boards"] != 1.0 {
		t.Fatalf("backup: %d %v", code, out)
	}
	if text := zipNames(t, path)["projects/demo/"+board.ID+".json"]; !strings.Contains(text, "late") {
		t.Errorf("the last stroke, not on the disk yet, is missing: %s", text)
	}
	for _, bad := range []string{"", "all.zip", filepath.Join(t.TempDir(), "all.exe")} {
		if code, _ := call(api.makeBackup, map[string]any{"path": bad}); code != 400 {
			t.Errorf("wrote to %q", bad)
		}
	}
	if _, err := store.Create("demo", "", "Another"); err != nil {
		t.Fatal(err)
	}
	code, out := call(api.checkBackup, map[string]any{"path": path})
	if now, _ := out["now"].(map[string]any); code != 200 || out["boards"] != 1.0 || now["boards"] != 2.0 {
		t.Errorf("check: %d %v", code, out)
	}
	w := httptest.NewRecorder()
	api.getBackup(w, httptest.NewRequest("GET", "/", nil))
	if !strings.Contains(w.Body.String(), "all.zip") {
		t.Errorf("the last backup is not told: %s", w.Body)
	}

	agent.mu.Lock()
	agent.runs[board.ID] = func() {}
	agent.mu.Unlock()
	if code, _ := call(api.restoreBackup, map[string]any{"path": path}); code != 400 || restarts != 0 {
		t.Errorf("restored under the hands of Claude: %d", code)
	}
	agent.mu.Lock()
	delete(agent.runs, board.ID)
	agent.mu.Unlock()
	if code, out := call(api.restoreBackup, map[string]any{"path": path}); code != 202 || restarts != 1 {
		t.Errorf("restore: %d %v, %d restarts", code, out, restarts)
	}
}

func TestRestartOpensTheWindow(t *testing.T) {
	got := restartArgs([]string{"-app", "--background", "-background=true", "-data", "x"})
	if !slices.Equal(got, []string{"-app", "-data", "x"}) {
		t.Errorf("args: %v", got)
	}
}
