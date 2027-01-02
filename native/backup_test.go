package main

import (
	"os"
	"strings"
	"testing"
	"time"
)

func backupWindow(t *testing.T, w *testWindow) *testWindow {
	t.Helper()
	measured(w)
	w.f.Lock()
	w.f.extra["GET /api/backup"] = obj{"last": obj{"time": "2026-12-30T10:00:00Z", "file": `D:\old.zip`}, "copies": []any{obj{"time": "2026-12-29T09:00:00Z", "file": `C:\data\backups\before-restore-1.zip`}}}
	w.f.extra["POST /api/backup"] = obj{"projects": 2, "boards": 12, "chats": false}
	w.f.extra["POST /api/backup/check"] = obj{"made": "2026-12-28T10:00:00Z", "projects": 4, "boards": 42, "chats": false, "now": obj{"projects": 5, "boards": 45}}
	w.f.extra["POST /api/backup/restore"] = obj{}
	w.f.Unlock()
	w.u.out.file = func(_ uintptr, name, ext, _ string) string { return `D:\` + name + "." + ext }
	w.u.out.open = func(uintptr, string, string, string) string { return `D:\old.zip` }
	w.developer("settings")
	w.soon("the last backup", func() bool { return w.u.dev.backup.view.Last != nil })
	return w
}

func TestBackupFromTheSettings(t *testing.T) {
	w := backupWindow(t, window(t, box("a", 0, 300, 100, 50)))
	w.push("dev:backup:chats") // off
	w.push("dev:backup:make")
	w.soon("the backup", func() bool { return strings.Contains(w.u.dev.backup.note, "12") })
	said := w.f.said()
	if !strings.Contains(said, "POST /api/backup {") || !strings.Contains(said, `"chats":false`) || !strings.Contains(said, `D:\\sketchback-`) {
		t.Errorf("asked for: %s", said)
	}

	before := strings.Count(said, "POST /api/backup {")
	w.u.out.file = func(uintptr, string, string, string) string { return "" }
	w.push("dev:backup:make")
	w.soon("the dialog", func() bool { return !w.u.dev.backup.busy })
	if strings.Count(w.f.said(), "POST /api/backup {") != before {
		t.Error("a cancelled dialog made a backup")
	}
}

func TestRestoreAsksFirst(t *testing.T) {
	w := backupWindow(t, window(t, box("a", 0, 300, 100, 50)))
	restored := func() bool { return strings.Contains(w.f.said(), "/api/backup/restore") }
	found := func() bool { return w.u.dev.backup.found != nil }

	w.push("dev:backup:open")
	w.soon("the contents", found)
	w.push("dev:backup:no")
	if w.u.dev.backup.found != nil || restored() {
		t.Fatal("Cancel did not cancel")
	}
	w.push("dev:backup:copy:0") // the way back to before an earlier restore
	w.soon("the contents of the copy", found)
	if !strings.Contains(w.f.said(), "before-restore-1.zip") || restored() {
		t.Fatalf("said: %s", w.f.said())
	}
	w.push("dev:backup:yes")
	w.soon("the restore", restored)
	if !strings.Contains(w.f.said(), `POST /api/backup/restore {"path":"C:\\data\\backups\\before-restore-1.zip"}`) {
		t.Errorf("said: %s", w.f.said())
	}
}

// The program closes for a restore; code that is not saved would be lost or left in a window on the old data.
func TestRestoreWaitsForUnsavedCode(t *testing.T) {
	w := projectWindow(t)
	w.u.openFile("src/main.go", [2]int{})
	w.soon("the file", func() bool { a := w.u.area.active; return a != nil && a.sheet != nil && a.note == "" })
	w.push("pane:edit")
	w.letters("x")
	backupWindow(t, w)
	w.push("dev:backup:open")
	w.soon("the contents", func() bool { return w.u.dev.backup.found != nil })
	w.push("dev:backup:yes")
	if b := w.u.dev.backup; !b.bad || !strings.Contains(b.note, "main.go") || strings.Contains(w.f.said(), "/api/backup/restore") {
		t.Errorf("note %q; said %s", b.note, w.f.said())
	}
}

func TestBackupDates(t *testing.T) {
	now := time.Date(2027, 1, 2, 12, 0, 0, 0, time.Local)
	for want, at := range map[string]time.Time{"1 Jan 09:30": time.Date(2027, 1, 1, 9, 30, 0, 0, time.Local), "28 Dec 2026 13:00": time.Date(2026, 12, 28, 13, 0, 0, 0, time.Local)} {
		if got := backupDate(at, now); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

// TestLookBackup photographs the section and the question (see TestLook).
func TestLookBackup(t *testing.T) {
	dir := os.Getenv("NATIVE_SHOTS")
	if dir == "" {
		t.Skip("NATIVE_SHOTS is not set")
	}
	w := backupWindow(t, brainWindow(t, box("a", 0, 300, 100, 50)))
	shoot := w.camera(dir)
	shoot("backup")
	w.push("dev:backup:open")
	w.soon("the contents", func() bool { return w.u.dev.backup.found != nil })
	shoot("backup-ask")
}
