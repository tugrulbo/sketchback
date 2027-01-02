package main

// backup.go: the Backup part of the settings (backup.go of the server). The server writes and reads the file; the window only asks
// where it is, shows what is in it and asks again before a restore.

import (
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"gioui.org/font"
)

type backupFile struct {
	Time time.Time `json:"time"`
	File string    `json:"file"`
}

type backupView struct {
	Last     *backupFile `json:"last"`
	Restored *struct {
		Time  time.Time `json:"time"`
		OK    bool      `json:"ok"`
		File  string    `json:"file"`
		Error string    `json:"error"`
	} `json:"restored"`
	Copies []backupFile `json:"copies"`
}

type backupCount struct {
	Projects int `json:"projects"`
	Boards   int `json:"boards"`
}

func (b backupCount) line() string {
	return fmt.Sprintf(tr("%d projects · %d boards"), b.Projects, b.Boards)
}

// foundBackup is the file the user chose, before the answer to "go back to it?".
type foundBackup struct {
	backupCount
	Made  time.Time   `json:"made"`
	Chats bool        `json:"chats"`
	Now   backupCount `json:"now"`
	path  string
}

// backupDate names the year when it is not this one: a backup may be old.
func backupDate(t, now time.Time) string {
	if t = t.Local(); t.Year() != now.Year() {
		return fmt.Sprintf("%d %s %d %s", t.Day(), shortMonth(t.Month()), t.Year(), t.Format("15:04"))
	}
	return stampOf(t)
}

type backupSection struct {
	view    backupView
	noChats bool
	busy    bool
	found   *foundBackup
	note    string
	bad     bool
}

// patient waits longer than the other questions: a big folder takes its time.
func (c *client) patient() *client {
	return &client{base: c.base, http: http.Client{Timeout: 10 * time.Minute}}
}

func (u *ui) loadBackup(d *developer) {
	var v backupView
	if u.c.get("/api/backup", &v) != nil {
		return
	}
	u.mu.Lock()
	d.backup.view = v
	u.mu.Unlock()
	u.refresh()
}

// backupWork does something slow beside the window and tells how it went; "" when the user cancelled.
func (u *ui) backupWork(f func() (string, error)) {
	d := u.dev
	d.backup.busy, d.backup.note, d.backup.bad = true, "", false
	go func() {
		note, err := f()
		u.mu.Lock()
		if d.backup.busy, d.backup.note = false, note; err != nil {
			d.backup.note, d.backup.bad = err.Error(), true
		}
		u.mu.Unlock()
		u.refresh()
	}()
}

func (u *ui) makeBackup() {
	d, owner, chats := u.dev, u.hwnd, !u.dev.backup.noChats
	u.backupWork(func() (string, error) {
		file := u.out.file(owner, "sketchback-"+time.Now().Format("2006-01-02"), "zip", tr("Sketchback backup"))
		if file == "" {
			return "", nil
		}
		u.tellBackup(d, tr("Making the backup…"))
		var made backupCount
		if err := u.c.patient().post("/api/backup", map[string]any{"path": file, "chats": chats}, &made); err != nil {
			return "", err
		}
		u.loadBackup(d)
		return fmt.Sprintf(tr("Backed up: %s"), made.line()), nil
	})
}

func (u *ui) tellBackup(d *developer, note string) {
	u.mu.Lock()
	d.backup.note = note
	u.mu.Unlock()
	u.refresh()
}

// findBackup looks into a file; without a path the user chooses one.
func (u *ui) findBackup(path string) {
	d, owner := u.dev, u.hwnd
	d.backup.found = nil
	u.backupWork(func() (string, error) {
		if path == "" {
			if path = u.out.open(owner, tr("Restore a backup"), tr("Sketchback backup"), "zip"); path == "" {
				return "", nil
			}
		}
		u.tellBackup(d, tr("Checking the backup…"))
		found := &foundBackup{path: path}
		if err := u.c.patient().post("/api/backup/check", map[string]any{"path": path}, found); err != nil {
			return "", err
		}
		u.mu.Lock()
		d.backup.found = found
		u.mu.Unlock()
		return "", nil
	})
}

func (u *ui) restoreBackup() {
	d := u.dev
	b := &d.backup
	if names := u.unsaved(); len(names) > 0 {
		b.note, b.bad = tr("There is code that is not saved; save it first: ")+strings.Join(names, ", "), true
		return
	}
	path := b.found.path
	b.found = nil
	u.backupWork(func() (string, error) {
		u.tellBackup(d, tr("Restoring. Sketchback will close and open again by itself."))
		err := u.c.patient().post("/api/backup/restore", map[string]any{"path": path}, nil)
		return tr("Restoring. Sketchback will close and open again by itself."), err
	})
}

func (u *ui) backupForm(c *column) {
	b := &u.dev.backup
	small := func(s string) { c.text(s, 12, font.Normal, muted) }

	devHeading(tr("Backup"), "")(c)
	small(tr("All projects, boards and the brain in one file. Left out: the API key and your code folders (only where they are is kept). The file is not encrypted: whoever has it can read your boards."))
	if c.check("dev:backup:chats", tr("Include the chats with Claude"), !b.noChats) {
		b.noChats = !b.noChats
	}
	switch c.pills(pill{id: "dev:backup:make", text: tr("Back up…"), back: purple, off: b.busy}, pill{id: "dev:backup:open", text: tr("Restore a backup…"), off: b.busy}) {
	case 0:
		u.makeBackup()
	case 1:
		u.findBackup("")
	}
	if f := b.found; f != nil {
		c.gap(6)
		u.askRestore(c, f)
	}
	if b.note != "" {
		ink := "#2f9e44"
		if b.bad {
			ink = "#c92a2a"
		} else if b.busy {
			ink = "#495057"
		}
		c.text(b.note, 13, font.SemiBold, ink)
	}
	if l := b.view.Last; l != nil {
		small(fmt.Sprintf(tr("Last backup: %s · %s"), backupDate(l.Time, time.Now()), l.File))
	} else {
		small(tr("No backup has been made yet."))
	}
	if r := b.view.Restored; r != nil && r.OK {
		small(fmt.Sprintf(tr("Last restore: %s · %s"), backupDate(r.Time, time.Now()), filepath.Base(r.File)))
	} else if r != nil {
		c.text(fmt.Sprintf(tr("The restore of %s did not work; your data is as it was: %s"), backupDate(r.Time, time.Now()), r.Error), 12, font.Normal, "#c92a2a")
	}
	if len(b.view.Copies) > 0 {
		small(tr("Go back to before a restore:"))
		var ps []pill
		for i, f := range b.view.Copies {
			ps = append(ps, pill{id: fmt.Sprintf("dev:backup:copy:%d", i), text: backupDate(f.Time, time.Now()), hint: f.File, off: b.busy})
		}
		if hit := c.pills(ps...); hit >= 0 {
			u.findBackup(b.view.Copies[hit].File)
		}
	}
}

func (u *ui) askRestore(c *column, f *foundBackup) {
	c.box(hex("#fbfbfd"), "#dee2e6", 12, func(c *column) {
		c.text(tr("Go back to this backup?"), 14, font.SemiBold, "#1e1e1e")
		c.text(fmt.Sprintf("%s · %s", filepath.Base(f.path), backupDate(f.Made, time.Now())), 12, font.Normal, muted)
		cols := []col{{"", 1, false}, {"", 2, false}}
		c.line(cols, []cell{{text: tr("In the backup")}, {text: f.line(), bold: true}})
		c.line(cols, []cell{{text: tr("Now")}, {text: f.Now.line(), bold: true}})
		about := tr("It takes the place of everything there is now. Today's data is copied first, so you can come back. Sketchback closes and opens again.")
		if !f.Chats {
			about += " " + tr("There are no chats in it; the ones you have stay.")
		}
		c.text(about, 12.5, font.Normal, "#495057")
		switch c.pills(pill{id: "dev:backup:yes", text: tr("Keep a copy and restore"), back: purple}, pill{id: "dev:backup:no", text: tr("Cancel")}) {
		case 0:
			u.restoreBackup()
		case 1:
			u.dev.backup.found, u.dev.backup.note = nil, ""
		}
	})
}
