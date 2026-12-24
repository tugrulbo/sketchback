package main

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// appDir is the folder the program is in: the data is found from it, so the same brain is read from wherever the program is
// started. go run and go test work in a temporary folder; there the working folder is used.
func appDir() string {
	wd, _ := os.Getwd()
	exe, err := os.Executable()
	if err != nil {
		return wd
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	if tmp, _ := filepath.EvalSymlinks(os.TempDir()); tmp != "" && within(exe, tmp) || strings.Contains(exe, "go-build") {
		return wd
	}
	return filepath.Dir(exe)
}

// within says whether the path is inside the folder (case does not matter, as in Windows).
func within(path, dir string) bool {
	rel, err := filepath.Rel(strings.ToLower(filepath.Clean(dir)), strings.ToLower(filepath.Clean(path)))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// relPath is filepath.Rel that also knows a folder under its other name: Windows has short names (C:\Users\RUNNER~1), and git and
// Claude do not always write a path the same way. Only when the path seems to be outside are the real names compared.
func relPath(dir, path string) (string, error) {
	rel, err := filepath.Rel(dir, path)
	if err == nil && within(path, dir) {
		return rel, nil
	}
	if realDir, realFile := realPath(dir), realPath(path); within(realFile, realDir) {
		return filepath.Rel(realDir, realFile)
	}
	return rel, err
}

// realPath follows links and writes short names out; of a path that does not exist, the part that does.
func realPath(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	up := filepath.Dir(path)
	if up == path {
		return path
	}
	return filepath.Join(realPath(up), filepath.Base(path))
}

// dataHome turns the -data value into an absolute path: a relative one is taken from the program's folder.
func dataHome(base, value string) string {
	if filepath.IsAbs(value) {
		return filepath.Clean(value)
	}
	return filepath.Join(base, value)
}

const keptBackups = 14

// backupBrain copies brain.json to data/backups once a day and keeps the last 14 days.
// The place to go back to if the brain is damaged or deleted by mistake (not in git).
func backupBrain(dir string, now time.Time) {
	src := filepath.Join(dir, "brain.json")
	in, err := os.Open(src)
	if err != nil {
		return
	}
	defer in.Close()
	backups := filepath.Join(dir, "backups")
	dst := filepath.Join(backups, "brain-"+now.Format("2006-01-02")+".json")
	if _, err := os.Stat(dst); err == nil {
		return
	}
	if err := os.MkdirAll(backups, 0o755); err != nil {
		log.Printf("the brain could not be backed up: %v", err)
		return
	}
	out, err := os.Create(dst + ".tmp")
	if err == nil {
		_, err = io.Copy(out, in)
		if cerr := out.Close(); err == nil {
			err = cerr
		}
	}
	if err == nil {
		err = os.Rename(dst+".tmp", dst)
	}
	if err != nil {
		log.Printf("the brain could not be backed up: %v", err)
		_ = os.Remove(dst + ".tmp")
		return
	}
	old, _ := filepath.Glob(filepath.Join(backups, "brain-*.json"))
	slices.Sort(old) // the date is in the name: alphabetical order = time order
	for len(old) > keptBackups {
		_ = os.Remove(old[0])
		old = old[1:]
	}
}

// keepBackups tries the backup at the start and once an hour (does nothing while the day has not changed).
func keepBackups(dir string) {
	backupBrain(dir, time.Now())
	for range time.Tick(time.Hour) {
		backupBrain(dir, time.Now())
	}
}
