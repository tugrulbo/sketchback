package main

// One file with everything (boards, brain, pictures, history, settings without the API key) and the way back from it.
//
// The data is never replaced while the program runs: boards and the brain live in memory and would be written over the restored
// files. A restore is unpacked beside the data (backups/restore/new), the program starts itself again, and the parts change
// places before anything is read (applyRestore). Until the last one has moved, every step can be taken back.

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	backupFormat     = 1
	backupManifest   = "sketchback-backup.json"
	backupMost       = 4 << 30 // unpacked; more than this is not a backup of ours
	keptSafetyCopies = 3
)

// backupGroups are the parts of the data folder in a backup, true for a folder. A group is copied in one go, so that a board and
// its history belong together. What is not here stays out: spending, logs, older backups, what is installed on this computer.
var backupGroups = [][]backupPart{
	{{"brain.json", false}},
	{{"projects", true}, {"history", true}},
	{{"images", true}, {"models", true}},
	{{"signals.json", false}, {"routes.json", false}, {"harness.json", false}},
}

type backupPart struct {
	name   string
	folder bool
}

const settingsPart, chatsPart = "settings.json", "chats"

// backupParts are the names in a backup; the settings are added by hand, because of the key.
func backupParts(chats bool) (out []backupPart) {
	for _, g := range backupGroups {
		out = append(out, g...)
	}
	if chats {
		out = append(out, backupPart{chatsPart, true})
	}
	return
}

type backupInfo struct {
	Format   int       `json:"format"`
	Version  string    `json:"version"`
	Made     time.Time `json:"made"`
	Projects int       `json:"projects"`
	Boards   int       `json:"boards"`
	Chats    bool      `json:"chats"`
}

// count adds a file of the backup to the numbers the user sees.
func (b *backupInfo) count(name string) {
	p := strings.Split(name, "/")
	if len(p) != 3 || p[0] != "projects" || path.Ext(p[2]) != ".json" {
		return
	}
	if p[2] == "project.json" {
		b.Projects++
	} else {
		b.Boards++
	}
}

const (
	errNoBackup    phraseError = "this file is not a Sketchback backup"
	errBadBackup   phraseError = "the backup is damaged; nothing was changed"
	errNewerBackup phraseError = "the backup was made by a newer Sketchback; update first"
)

// ---------- making one ----------

// saveBackup writes the backup, reads it back once and only then gives it its name. hold keeps a group still while it is copied.
func saveBackup(dir, file string, chats bool, hold func(group string, copy func() error) error) (backupInfo, error) {
	tmp := file + ".tmp"
	defer os.Remove(tmp) // gone already when all went well
	f, err := os.Create(tmp)
	if err != nil {
		return backupInfo{}, err
	}
	info, err := writeBackup(dir, f, chats, hold)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		_, err = readBackup(tmp, "", false)
	}
	if err == nil {
		err = os.Rename(tmp, file)
	}
	return info, err
}

func writeBackup(dir string, out io.Writer, chats bool, hold func(string, func() error) error) (backupInfo, error) {
	info := backupInfo{Format: backupFormat, Version: releaseTag, Made: time.Now().Truncate(time.Second), Chats: chats}
	if hold == nil {
		hold = func(_ string, copy func() error) error { return copy() }
	}
	z := zip.NewWriter(out)
	groups := backupGroups
	if chats {
		groups = append(slices.Clone(groups), []backupPart{{chatsPart, true}})
	}
	for _, g := range groups {
		err := hold(g[0].name, func() error {
			for _, p := range g {
				if err := packPart(z, dir, p.name, &info); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return info, err
		}
	}
	if set := readSettings(filepath.Join(dir, settingsPart)); set != nil {
		dropKey(set)
		if err := packBytes(z, settingsPart, jsonBytes(set)); err != nil {
			return info, err
		}
	}
	if err := packBytes(z, backupManifest, jsonBytes(info)); err != nil { // last: the counting is over
		return info, err
	}
	return info, z.Close()
}

func packBytes(z *zip.Writer, name string, data []byte) error {
	w, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Now()})
	if err == nil {
		_, err = w.Write(data)
	}
	return err
}

// packPart adds a file or a folder. A file that cannot be read stops the backup: one with a hole in it would be believed.
func packPart(z *zip.Writer, dir, part string, info *backupInfo) error {
	return filepath.WalkDir(filepath.Join(dir, part), func(file string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil // not made yet, or a picture of a board that was just renewed
		}
		if err != nil || d.IsDir() || strings.HasSuffix(file, ".tmp") {
			return err
		}
		in, err := os.Open(file)
		if err != nil {
			return err
		}
		defer in.Close()
		st, err := in.Stat()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, file)
		if err != nil {
			return err
		}
		name := filepath.ToSlash(rel)
		w, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: st.ModTime()})
		if err != nil {
			return err
		}
		if _, err = io.Copy(w, in); err == nil {
			info.count(name)
		}
		return err
	})
}

// ---------- settings ----------

func readSettings(file string) map[string]json.RawMessage {
	var set map[string]json.RawMessage
	if data, err := os.ReadFile(file); err != nil || json.Unmarshal(data, &set) != nil {
		return nil
	}
	return set
}

// dropKey takes the API key out and returns it. Capitals do not matter, as they do not when the settings are read.
func dropKey(set map[string]json.RawMessage) (key json.RawMessage) {
	for name, v := range set {
		if strings.EqualFold(name, "api_key") {
			key = v
			delete(set, name)
		}
	}
	return
}

// ---------- reading one ----------

// checkBackup reads all of the file without writing anything.
func checkBackup(file string) (backupInfo, error) { return readBackup(file, "", true) }

// readBackup goes through the whole file (zip compares the checksums) and unpacks it if into is given.
// brain asks for a brain that can be read: without it the program would not start.
func readBackup(file, into string, brain bool) (backupInfo, error) {
	var info backupInfo
	z, err := zip.OpenReader(file)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
		return info, err
	}
	if err != nil {
		return info, errNoBackup
	}
	defer z.Close()
	i := slices.IndexFunc(z.File, func(f *zip.File) bool { return f.Name == backupManifest })
	if i < 0 {
		return info, errNoBackup
	}
	data, err := unzipSmall(z.File[i], 1<<16)
	if err != nil || json.Unmarshal(data, &info) != nil || info.Format < 1 {
		return info, errBadBackup
	}
	if info.Format > backupFormat {
		return info, errNewerBackup
	}

	parts := backupParts(info.Chats)
	found, seen, total := backupInfo{}, map[string]bool{}, uint64(0)
	for _, f := range z.File {
		if f.Name == backupManifest || strings.HasSuffix(f.Name, "/") {
			continue
		}
		low := strings.ToLower(f.Name)
		if total += f.UncompressedSize64; total > backupMost || seen[low] || !f.Mode().IsRegular() || !inBackup(f.Name, parts) {
			return info, errBadBackup
		}
		seen[low] = true
		if brain && f.Name == "brain.json" {
			var b brainFile
			if data, err := unzipSmall(f, 1<<28); err != nil || json.Unmarshal(data, &b) != nil {
				return info, errBadBackup
			}
		}
		if err := unzip(f, into); err != nil {
			return info, err
		}
		found.count(f.Name)
	}
	if found.Projects != info.Projects || found.Boards != info.Boards {
		return info, errBadBackup
	}
	return info, nil
}

// inBackup: a name may only point at a place a backup fills, never outside of the folder.
func inBackup(name string, parts []backupPart) bool {
	if name == settingsPart {
		return true
	}
	if !filepath.IsLocal(name) || path.Clean(name) != name || strings.ContainsAny(name, `:\`) {
		return false
	}
	top, _, inside := strings.Cut(name, "/")
	return slices.Contains(parts, backupPart{top, inside})
}

func unzipSmall(f *zip.File, most int64) ([]byte, error) {
	r, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	data, err := io.ReadAll(io.LimitReader(r, most+1))
	if err == nil && int64(len(data)) > most {
		err = errBadBackup
	}
	return data, err
}

// unzip reads the file to its end, which compares its checksum, and writes it with its date: a board tells by it when it changed.
func unzip(f *zip.File, into string) error {
	r, err := f.Open()
	if err != nil {
		return errBadBackup
	}
	defer r.Close()
	limited := io.LimitReader(r, int64(f.UncompressedSize64)+1)
	if into == "" {
		if _, err := io.Copy(io.Discard, limited); err != nil {
			return errBadBackup
		}
		return nil
	}
	file := filepath.Join(into, filepath.FromSlash(f.Name))
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	w, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, limited)
	if errors.Is(err, zip.ErrChecksum) || errors.Is(err, zip.ErrFormat) || errors.Is(err, io.ErrUnexpectedEOF) {
		err = errBadBackup
	}
	if err == nil {
		err = w.Sync()
	}
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	if err == nil && !f.Modified.IsZero() {
		err = os.Chtimes(file, f.Modified, f.Modified)
	}
	return err
}

// ---------- restoring: before the restart ----------

// restorePlan is written when everything is unpacked; without it there is nothing to do at the start.
type restorePlan struct {
	File   string          `json:"file"`
	Made   time.Time       `json:"made"`
	Parts  []string        `json:"parts"`
	Moving bool            `json:"moving,omitempty"` // the parts are changing places: a start that finds this takes it back
	Had    map[string]bool `json:"had,omitempty"`    // what was there before
	Copy   string          `json:"copy,omitempty"`
}

// restoreResult is what the window says about the last restore.
type restoreResult struct {
	Time  time.Time `json:"time"`
	OK    bool      `json:"ok"`
	File  string    `json:"file"`
	Made  time.Time `json:"made"`
	Copy  string    `json:"copy,omitempty"` // the data from before
	Error string    `json:"error,omitempty"`
}

func restoreDir(dir string) string { return filepath.Join(dir, "backups", "restore") }

func stageRestore(dir, file string) (backupInfo, error) {
	at := restoreDir(dir)
	if err := clearRestore(at); err != nil {
		return backupInfo{}, err
	}
	info, err := readBackup(file, filepath.Join(at, "new"), true)
	if err != nil {
		_ = clearRestore(at)
		return info, err
	}
	plan := restorePlan{File: file, Made: info.Made}
	for _, p := range backupParts(info.Chats) {
		plan.Parts = append(plan.Parts, p.name)
	}
	if exists(filepath.Join(at, "new", settingsPart)) {
		plan.Parts = append(plan.Parts, settingsPart)
	}
	if err := plan.save(at); err != nil {
		_ = clearRestore(at)
		return info, err
	}
	return info, nil
}

func (p *restorePlan) save(at string) error {
	return writeSynced(filepath.Join(at, "plan.json"), jsonBytes(p))
}

// clearRestore removes the plan first: what is left of the rest then means nothing.
func clearRestore(at string) error {
	if err := os.Remove(filepath.Join(at, "plan.json")); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return os.RemoveAll(at)
}

func exists(file string) bool {
	_, err := os.Lstat(file)
	return err == nil
}

// writeSynced is writeAtomic that also survives the power going off.
func writeSynced(file string, data []byte) error {
	tmp := file + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, file)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

// ---------- restoring: at the start, before anything is read ----------

var (
	moveFile  = os.Rename
	moveTries = 30 // a sync program or a virus scanner may hold a file for a moment
)

func move(from, to string) (err error) {
	for i := range moveTries {
		if i > 0 {
			time.Sleep(100 * time.Millisecond)
		}
		if err = moveFile(from, to); err == nil {
			return nil
		}
	}
	return err
}

// applyRestore finishes a restore that was asked for before the restart; nil when there was none. If it does not work the data is
// as it was and the result says why. An error means that the old data could not be put back: the program must not start on half of it.
func applyRestore(dir string) (*restoreResult, error) {
	at := restoreDir(dir)
	var plan restorePlan
	data, err := os.ReadFile(filepath.Join(at, "plan.json"))
	if errors.Is(err, fs.ErrNotExist) {
		_ = os.RemoveAll(at)
		return nil, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &plan)
	}
	if err != nil {
		return nil, fmt.Errorf(tr("the restore cannot go on (%s): %w"), at, err)
	}

	res := &restoreResult{File: plan.File, Made: plan.Made}
	if plan.Moving {
		err = errors.New(tr("it was interrupted"))
	} else {
		err = plan.start(dir, at)
	}
	res.Copy = plan.Copy
	if err != nil {
		res.Error = err.Error()
		if plan.Moving {
			if back := plan.takeBack(dir, at); back != nil {
				return nil, fmt.Errorf(tr("the restore failed and your data could not be put back yet. It is safe in %s. Close the programs that use the folder and open Sketchback again: %w"), filepath.Join(at, "old"), back)
			}
		}
	}
	res.OK, res.Time = err == nil, time.Now()
	_ = writeSynced(filepath.Join(dir, "backups", "last-restore.json"), jsonBytes(res))
	if err := clearRestore(at); err != nil && exists(filepath.Join(at, "plan.json")) {
		return nil, err // the next start would undo what the user does from now on
	}
	return res, nil
}

// start copies the data of today and lets the parts change places.
func (p *restorePlan) start(dir, at string) error {
	if slices.Contains(p.Parts, settingsPart) {
		if err := keepKey(filepath.Join(at, "new", settingsPart), filepath.Join(dir, settingsPart)); err != nil {
			return err
		}
	}
	copy, err := makeSafetyCopy(dir)
	if err != nil {
		return err
	}
	p.Copy, p.Had = copy, map[string]bool{}
	for _, part := range p.Parts {
		p.Had[part] = exists(filepath.Join(dir, part))
	}
	if err := os.MkdirAll(filepath.Join(at, "old"), 0o755); err != nil {
		return err
	}
	p.Moving = true
	if err := p.save(at); err != nil {
		return err
	}
	for _, part := range p.Parts {
		here, before, after := filepath.Join(dir, part), filepath.Join(at, "old", part), filepath.Join(at, "new", part)
		if p.Had[part] {
			if err := move(here, before); err != nil {
				return err
			}
		}
		if exists(after) {
			if err := move(after, here); err != nil {
				return err
			}
		}
	}
	return nil
}

// takeBack can be repeated: it looks at where every part is, not at how far the last try came.
func (p *restorePlan) takeBack(dir, at string) error {
	for _, part := range p.Parts {
		here, before, after := filepath.Join(dir, part), filepath.Join(at, "old", part), filepath.Join(at, "new", part)
		moved := exists(before)
		if (moved || !p.Had[part]) && exists(here) {
			if err := move(here, after); err != nil {
				return err
			}
		}
		if moved {
			if err := move(before, here); err != nil {
				return err
			}
		}
	}
	return nil
}

// keepKey gives the restored settings the API key of this computer.
func keepKey(restored, current string) error {
	set := readSettings(restored)
	if set == nil {
		return errBadBackup
	}
	dropKey(set) // a file made by someone else may bring one
	if key := dropKey(readSettings(current)); key != nil {
		set["api_key"] = key
	}
	if err := os.Chmod(restored, 0o600); err != nil {
		return err
	}
	return os.WriteFile(restored, append(jsonBytes(set), '\n'), 0o600)
}

func makeSafetyCopy(dir string) (string, error) {
	file := ""
	for at := time.Now(); file == "" || exists(file); at = at.Add(time.Millisecond) {
		file = filepath.Join(dir, "backups", "before-restore-"+strings.Replace(at.Format("20060102-150405.000"), ".", "-", 1)+".zip")
	}
	if _, err := saveBackup(dir, file, true, nil); err != nil {
		return "", err
	}
	for i, old := range safetyCopies(dir) {
		if i >= keptSafetyCopies {
			_ = os.Remove(old)
		}
	}
	return file, nil
}

// safetyCopies are the copies made before a restore, the newest first.
func safetyCopies(dir string) []string {
	out, _ := filepath.Glob(filepath.Join(dir, "backups", "before-restore-*.zip"))
	slices.Sort(out) // the time is in the name
	slices.Reverse(out)
	return out
}

func lastRestore(dir string) *restoreResult {
	var r *restoreResult
	if data, err := os.ReadFile(filepath.Join(dir, "backups", "last-restore.json")); err == nil {
		_ = json.Unmarshal(data, &r)
	}
	return r
}

// ---------- the program starts itself again ----------

// restartArgs are the arguments of the new program: the same, but its window opens.
func restartArgs(args []string) []string {
	return slices.DeleteFunc(slices.Clone(args), func(a string) bool {
		name, _, _ := strings.Cut(strings.TrimLeft(a, "-"), "=")
		return strings.HasPrefix(a, "-") && name == "background"
	})
}

func startAgain() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, restartArgs(os.Args[1:])...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Start()
}

// ---------- the window asks ----------

var backupMu sync.Mutex // one backup or restore at a time

type lastBackup struct {
	Time time.Time `json:"time"`
	File string    `json:"file"`
}

func (a *API) lastBackupPath() string {
	return filepath.Join(a.store.dir, "backups", "last-backup.json")
}

func backupPath(r *http.Request) (file string, chats bool, err error) {
	var in struct {
		Path  string
		Chats bool
	}
	if err := readJSON(r, 1<<16, &in); err != nil {
		return "", false, err
	}
	if !filepath.IsAbs(in.Path) || !strings.EqualFold(filepath.Ext(in.Path), ".zip") {
		return "", false, errors.New(tr("a backup is a .zip file with its full path"))
	}
	return filepath.Clean(in.Path), in.Chats, nil
}

func (a *API) getBackup(w http.ResponseWriter, _ *http.Request) {
	out := struct {
		Last     *lastBackup    `json:"last,omitempty"`
		Restored *restoreResult `json:"restored,omitempty"`
		Copies   []lastBackup   `json:"copies"`
	}{Restored: lastRestore(a.store.dir), Copies: []lastBackup{}}
	if data, err := os.ReadFile(a.lastBackupPath()); err == nil {
		_ = json.Unmarshal(data, &out.Last)
	}
	for _, file := range safetyCopies(a.store.dir) {
		if st, err := os.Stat(file); err == nil {
			out.Copies = append(out.Copies, lastBackup{st.ModTime(), file})
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) makeBackup(w http.ResponseWriter, r *http.Request) {
	defer relax()
	backupMu.Lock()
	defer backupMu.Unlock()
	file, chats, err := backupPath(r)
	var info backupInfo
	if err == nil {
		info, err = saveBackup(a.store.dir, file, chats, a.hold)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	if os.MkdirAll(filepath.Dir(a.lastBackupPath()), 0o755) == nil {
		_ = writeAtomic(a.lastBackupPath(), jsonBytes(lastBackup{time.Now(), file}))
	}
	writeJSON(w, http.StatusOK, info)
}

// hold writes what is still waiting in memory and keeps it still while its files are copied.
func (a *API) hold(group string, copy func() error) error {
	switch group {
	case "brain.json":
		a.brain.Flush()
		a.brain.mu.Lock()
		defer a.brain.mu.Unlock()
	case "projects":
		a.store.mu.Lock()
		defer a.store.mu.Unlock()
		a.store.flushLocked()
	case "signals.json":
		a.store.signals.flush()
	}
	return copy()
}

func (a *API) checkBackup(w http.ResponseWriter, r *http.Request) {
	defer relax()
	file, _, err := backupPath(r)
	var out struct {
		backupInfo
		Now struct {
			Projects int `json:"projects"`
			Boards   int `json:"boards"`
		} `json:"now"`
	}
	if err == nil {
		out.backupInfo, err = checkBackup(file)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	for _, p := range a.store.Projects() {
		out.Now.Projects++
		out.Now.Boards += len(p.Boards)
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) restoreBackup(w http.ResponseWriter, r *http.Request) {
	defer relax()
	backupMu.Lock()
	defer backupMu.Unlock()
	file, _, err := backupPath(r)
	if err == nil && a.agent.busy() {
		err = errors.New(tr("Claude is still working; stop it first"))
	}
	if err == nil {
		_, err = stageRestore(a.store.dir, file)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
	a.restart()
}
