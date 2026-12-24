package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDataHomeIsBesideTheProgram(t *testing.T) {
	base := filepath.Join(t.TempDir(), "app")
	if got := dataHome(base, "data"); got != filepath.Join(base, "data") {
		t.Fatalf("relative data dir: %s", got)
	}
	abs := filepath.Join(t.TempDir(), "elsewhere")
	if got := dataHome(base, abs); got != abs {
		t.Fatalf("absolute data dir changed: %s", got)
	}
	if !within(filepath.Join(base, "x", "y.exe"), base) || within(filepath.Join(base+"2", "y.exe"), base) {
		t.Fatal("within is wrong")
	}
	// go test runs in a temporary folder: data stays relative to the working folder.
	wd, _ := os.Getwd()
	if appDir() != wd {
		t.Fatalf("test binary should fall back to the working directory, got %s", appDir())
	}
}

func TestBrainBackupOncePerDayKeepsTwoWeeks(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "brain.json"), []byte(`{"version":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local)
	for i := range 20 {
		backupBrain(dir, day.AddDate(0, 0, i))
	}
	backupBrain(dir, day.AddDate(0, 0, 19).Add(time.Hour)) // a second time on the same day: nothing changes
	files, _ := filepath.Glob(filepath.Join(dir, "backups", "brain-*.json"))
	if len(files) != keptBackups {
		t.Fatalf("kept %d backups", len(files))
	}
	if filepath.Base(files[0]) != "brain-2026-12-07.json" || filepath.Base(files[len(files)-1]) != "brain-2026-12-20.json" {
		t.Fatalf("wrong backups kept: %v … %v", files[0], files[len(files)-1])
	}
	if data, _ := os.ReadFile(files[0]); string(data) != `{"version":1}` {
		t.Fatalf("backup content: %s", data)
	}
	empty := t.TempDir()
	backupBrain(empty, day) // without a brain no backup folder is made either
	if _, err := os.Stat(filepath.Join(empty, "backups")); err == nil {
		t.Fatal("backup without a brain")
	}
}

func TestFlushWritesPendingChanges(t *testing.T) {
	store, err := NewStore(t.TempDir(), NewHub())
	if err != nil {
		t.Fatal(err)
	}
	brain, err := NewBrain(store.dir, store, store.hub)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateProject("demo", "Demo"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create("demo", "board", "Board"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Apply("board", []Op{{"op": "put", "element": map[string]any{"id": "box", "type": "rect", "x": 1, "y": 1, "w": 10, "h": 10}}}, "claude", "claude"); err != nil {
		t.Fatal(err)
	}
	brain.mu.Lock()
	brain.data.Notes = append(brain.data.Notes, &Note{ID: "note-flush", Text: "must be written when closing"})
	brain.changedLocked()
	brain.mu.Unlock()
	store.Flush()
	brain.Flush()
	board, _ := os.ReadFile(filepath.Join(store.dir, "projects", "demo", "board.json"))
	saved, _ := os.ReadFile(filepath.Join(store.dir, "brain.json"))
	if !strings.Contains(string(board), `"box"`) || !strings.Contains(string(saved), "note-flush") {
		t.Fatalf("flush did not write: board=%q brain has note=%v", board, strings.Contains(string(saved), "note-flush"))
	}
}

func TestWindowsSubsystemCopy(t *testing.T) {
	pe := make([]byte, 0x200)
	copy(pe, "MZ")
	binary.LittleEndian.PutUint32(pe[0x3c:], 0x80)
	copy(pe[0x80:], "PE\x00\x00")
	binary.LittleEndian.PutUint16(pe[0x80+24:], 0x20b)
	binary.LittleEndian.PutUint16(pe[0x80+24+68:], 3)
	out, err := windowsSubsystem(pe)
	if err != nil {
		t.Fatal(err)
	}
	if binary.LittleEndian.Uint16(out[0x80+24+68:]) != 2 || binary.LittleEndian.Uint16(pe[0x80+24+68:]) != 3 {
		t.Fatal("subsystem not changed on the copy only")
	}
	if diff := 0; true {
		for i := range pe {
			if pe[i] != out[i] {
				diff++
			}
		}
		if diff != 1 {
			t.Fatalf("%d bytes changed", diff)
		}
	}
	if _, err := windowsSubsystem([]byte("not a program")); err == nil {
		t.Fatal("accepted a non-PE file")
	}
	if exe, err := os.Executable(); err == nil && strings.HasSuffix(strings.ToLower(exe), ".exe") {
		data, _ := os.ReadFile(exe)
		if _, err := windowsSubsystem(data); err != nil {
			t.Fatalf("real test binary: %v", err)
		}
	}
}

func TestWindowIsInstalledBesideTheProgram(t *testing.T) {
	dir := t.TempDir()
	if _, err := windowProgram(dir); err == nil {
		t.Fatal("there is no window yet")
	}
	pe := make([]byte, 0x200)
	copy(pe, "MZ")
	binary.LittleEndian.PutUint32(pe[0x3c:], 0x80)
	copy(pe[0x80:], "PE\x00\x00")
	binary.LittleEndian.PutUint16(pe[0x80+24:], 0x20b)
	built, path := filepath.Join(dir, "native", windowExeName), filepath.Join(dir, windowExeName)
	write := func(mark byte) {
		pe[0x1ff] = mark
		if err := os.WriteFile(built, pe, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.Mkdir(filepath.Dir(built), 0o755)
	write(1)
	if got, _ := windowProgram(dir); got != built {
		t.Fatalf("development: %s", got)
	}
	for mark := byte(1); mark < 3; mark++ { // installed, then replaced
		write(mark)
		if err := installWindow(built, path); err != nil {
			t.Fatal(err)
		}
		data, _ := os.ReadFile(path)
		if got, _ := windowProgram(dir); got != path || len(data) != len(pe) || data[0x1ff] != mark || binary.LittleEndian.Uint16(data[0x80+24+68:]) != 2 {
			t.Fatalf("installed %d: %s, %d bytes", mark, got, len(data))
		}
	}
	_ = os.Remove(built)
	if err := installWindow(built, path); err != nil {
		t.Fatal("without a new build the installed window stays: ", err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*")); len(left) != 2 {
		t.Fatalf("left behind: %v", left)
	}
}

func TestQuitWaitsForTheWindows(t *testing.T) {
	hub := NewHub()
	window, page := &Client{ID: "native-1", ch: make(chan []byte, 4)}, &Client{ID: "tab", ch: make(chan []byte, 4)}
	hub.clients[window], hub.clients[page] = struct{}{}, struct{}{}
	go func() {
		if !strings.Contains(string(<-window.ch), `"quit"`) {
			t.Error("the window was not told")
		}
		time.Sleep(50 * time.Millisecond) // it saves
		hub.mu.Lock()
		delete(hub.clients, window)
		hub.mu.Unlock()
	}()
	start := time.Now()
	hub.CloseWindows(5 * time.Second)
	if took := time.Since(start); took < 50*time.Millisecond || took > 2*time.Second {
		t.Fatalf("waited %v", took)
	}
	hub.clients[window] = struct{}{} // one that stays open does not hold up the program
	if start = time.Now(); true {
		hub.CloseWindows(60 * time.Millisecond)
	}
	if time.Since(start) > time.Second {
		t.Fatal("waited for a window that stays")
	}
}

func TestClaudeServerKeepsEverythingElse(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".claude.json")
	original := `{"oauthAccount":{"emailAddress":"a<b>@x"},"numStartups":12345678901234567890,` +
		`"mcpServers":{"other":{"type":"stdio","command":"x"}},"projects":{"C:/p":{"mcpServers":{}}}}`
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	read := func() map[string]any {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var cfg map[string]any
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.UseNumber()
		if err := dec.Decode(&cfg); err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	if changed, err := claudeServer(path, true); err != nil || !changed {
		t.Fatalf("add: %v %v", changed, err)
	}
	cfg := read()
	servers := cfg["mcpServers"].(map[string]any)
	if servers["other"] == nil || fmt.Sprint(servers[mcpName]) != "map[type:http url:http://127.0.0.1:4321/mcp]" {
		t.Fatalf("servers: %v", servers)
	}
	if fmt.Sprint(cfg["numStartups"]) != "12345678901234567890" || fmt.Sprint(cfg["oauthAccount"]) != "map[emailAddress:a<b>@x]" || cfg["projects"] == nil {
		t.Fatalf("other fields changed: %v", cfg)
	}
	if backup, _ := os.ReadFile(path + ".before-sketchback"); string(backup) != original {
		t.Fatal("no backup of the original")
	}
	if changed, _ := claudeServer(path, true); changed {
		t.Fatal("second add should change nothing")
	}
	if changed, err := claudeServer(path, false); err != nil || !changed {
		t.Fatalf("remove: %v %v", changed, err)
	}
	if servers := read()["mcpServers"].(map[string]any); servers[mcpName] != nil || servers["other"] == nil {
		t.Fatalf("remove touched the wrong server: %v", servers)
	}
	// The entry of the time the program had another name is replaced, and one that points elsewhere is left alone.
	_ = os.WriteFile(path, []byte(`{"mcpServers":{"shared-canvas":{"type":"http","url":"http://127.0.0.1:4321/mcp"}}}`), 0o600)
	if changed, err := claudeServer(path, true); err != nil || !changed {
		t.Fatalf("rename: %v %v", changed, err)
	}
	if servers := read()["mcpServers"].(map[string]any); len(servers) != 1 || servers[mcpName] == nil {
		t.Fatalf("the old name is still there: %v", servers)
	}
	_ = os.WriteFile(path, []byte(`{"mcpServers":{"shared-canvas":{"type":"http","url":"http://10.0.0.2:9/mcp"}}}`), 0o600)
	if _, err := claudeServer(path, true); err != nil {
		t.Fatal(err)
	}
	if servers := read()["mcpServers"].(map[string]any); len(servers) != 2 {
		t.Fatalf("someone else's server with the old name was removed: %v", servers)
	}
	// An entry of the same name that the user pointed at another address is not removed.
	_ = os.WriteFile(path, []byte(`{"mcpServers":{"sketchback":{"type":"http","url":"http://10.0.0.2:9/mcp"}}}`), 0o600)
	if changed, _ := claudeServer(path, false); changed {
		t.Fatal("removed someone else's server")
	}
	_ = os.WriteFile(path, []byte(`{bozuk`), 0o600)
	if _, err := claudeServer(path, true); err == nil {
		t.Fatal("broken config should be left alone")
	}
	if data, _ := os.ReadFile(path); string(data) != `{bozuk` {
		t.Fatal("broken config was overwritten")
	}
	missing := filepath.Join(t.TempDir(), ".claude.json")
	if changed, err := claudeServer(missing, true); err != nil || !changed {
		t.Fatalf("new config: %v %v", changed, err)
	}
}

func TestIconFile(t *testing.T) {
	ico := icoFile(16, 32)
	if binary.LittleEndian.Uint16(ico[2:]) != 1 || binary.LittleEndian.Uint16(ico[4:]) != 2 {
		t.Fatal("bad ICO header")
	}
	for i, n := range []int{16, 32} {
		entry := ico[6+16*i:]
		size := binary.LittleEndian.Uint32(entry[8:])
		at := binary.LittleEndian.Uint32(entry[12:])
		if int(entry[0]) != n || int(size) != 40+n*n*4+n*4 || int(at+size) > len(ico) {
			t.Fatalf("entry %d: size %d at %d", n, size, at)
		}
		if h := int32(binary.LittleEndian.Uint32(ico[at+8:])); h != int32(2*n) {
			t.Fatalf("height %d", h)
		}
	}
	px := iconRGBA(32)
	alpha := func(x, y int) byte { return px[(y*32+x)*4+3] }
	if alpha(0, 0) != 0 || alpha(16, 16) != 255 {
		t.Fatalf("corner should be transparent, middle solid: %d %d", alpha(0, 0), alpha(16, 16))
	}
	yellow := 0
	for i := 0; i < len(px); i += 4 {
		if px[i] > 240 && px[i+1] > 190 && px[i+2] < 120 {
			yellow++
		}
	}
	if yellow < 40 {
		t.Fatalf("pencil missing: %d yellow pixels", yellow)
	}
}

func TestPageURLUsesLocalhost(t *testing.T) {
	if got := pageURL("127.0.0.1:4321"); got != "http://localhost:4321" {
		t.Fatal(got)
	}
	if got := pageURL("127.0.0.1:5000"); got != "http://localhost:5000" {
		t.Fatal(got)
	}
}
