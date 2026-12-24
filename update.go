package main

// Easy update: a published program (releaseTag is set when it is built, .github/workflows/build.yml) asks GitHub once a day whether there is a newer
// release and says so in the window. Only when the user presses Update is the zip fetched, compared with the fingerprint GitHub gives for it, tried,
// and put in place; "sketchback.exe install" then closes this program and opens the new one. data/ is not touched.
// A program built by hand has no version and never asks. Settings → no_updates turns it off.

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// Set by the build of a release (.github/workflows/build.yml), empty in a program built by hand.
var (
	releaseTag  string // e.g. v1.1.0
	releaseRepo string // owner/name on GitHub: a fork asks for its own releases
)

const (
	consoleExeName = "sketchback.exe"
	updateAsset    = "sketchback-windows.zip"
	updateFirst    = time.Minute // after the start, so that opening stays quick
	updateEvery    = 24 * time.Hour
	updateMax      = 100 << 20 // bytes, the zip and each program in it
)

type published struct {
	Tag    string `json:"tag_name"`
	Assets []struct {
		Name   string `json:"name"`
		Digest string `json:"digest"`
		URL    string `json:"browser_download_url"`
	} `json:"assets"`
}

type updateView struct {
	Version string `json:"version"`
	Latest  string `json:"latest,omitempty"` // empty: nothing newer known
	Page    string `json:"page,omitempty"`   // what is new
	State   string `json:"state,omitempty"`  // loading | failed
	Note    string `json:"note,omitempty"`
}

type updater struct {
	version, dir  string
	page          string // of the releases, for the user
	latest, files string // address of the question; a download must start with files
	hub           *Hub
	try           func(exe string) (string, error) // runs the new program for its version
	start         func(exe string) error           // runs its installation

	mu    sync.Mutex
	news  *published
	state string
	note  string
}

func newUpdater(dir string, hub *Hub) *updater {
	page := "https://github.com/" + releaseRepo + "/releases"
	return &updater{version: releaseTag, dir: dir, page: page, latest: "https://api.github.com/repos/" + releaseRepo + "/releases/latest", files: page + "/download/", hub: hub, try: tryVersion, start: startInstall}
}

var plainTag = regexp.MustCompile(`^v\d+\.\d+\.\d+$`) // trial releases (v1.1.0-beta) are no news

func newerVersion(a, b string) bool {
	if !plainTag.MatchString(a) || !plainTag.MatchString(b) {
		return false
	}
	x, y := version(a), version(b)
	return slices.Compare(x[:], y[:]) > 0
}

func (u *updater) view() updateView {
	u.mu.Lock()
	defer u.mu.Unlock()
	v := updateView{Version: u.version, State: u.state, Note: u.note}
	if u.news != nil {
		v.Latest, v.Page = u.news.Tag, u.page+"/tag/"+u.news.Tag
	}
	return v
}

func (u *updater) tell() { u.hub.Broadcast("", Op{"type": "update", "update": u.view()}) }

// watch asks once a day until the program ends.
func (u *updater) watch(ctx context.Context) {
	if u.version == "" {
		return
	}
	for wait := updateFirst; ; wait = updateEvery {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
			u.check(ctx)
		}
	}
}

func (u *updater) check(ctx context.Context) {
	if u.version == "" || tuning().NoUpdates {
		return
	}
	data, err := u.fetch(ctx, u.latest, 1<<20, 20*time.Second)
	var r published
	if err == nil {
		err = json.Unmarshal(data, &r)
	}
	if err != nil { // no network today: tomorrow is another day
		log.Printf("update: %v", err)
		return
	}
	u.mu.Lock()
	had := u.news != nil
	if u.news = nil; newerVersion(r.Tag, u.version) {
		u.news = &r
	}
	changed := had || u.news != nil
	u.mu.Unlock()
	if changed {
		u.tell()
	}
}

func (u *updater) fetch(ctx context.Context, address string, most int64, wait time.Duration) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "sketchback")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub: %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, most+1))
	if err == nil && int64(len(data)) > most {
		err = errors.New(tr("the download is too large"))
	}
	return data, err
}

// run is the Update button.
func (u *updater) run(ctx context.Context) error {
	u.mu.Lock()
	r, busy := u.news, u.state == "loading"
	if r != nil && !busy {
		u.state, u.note = "loading", ""
	}
	u.mu.Unlock()
	if r == nil || busy {
		return errors.New(tr("there is nothing to update"))
	}
	u.tell()
	defer relax()
	err := u.replace(ctx, r)
	if err != nil {
		log.Printf("update: %v", err)
		u.mu.Lock()
		u.state, u.note = "failed", err.Error()
		u.mu.Unlock()
		u.tell()
	}
	return err
}

func (u *updater) replace(ctx context.Context, r *published) error {
	programs, err := u.download(ctx, r)
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "sketchback-update-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	for name, data := range programs {
		if _, err := windowsSubsystem(data); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(tmp, name), data, 0o755); err != nil {
			return err
		}
	}
	if got, err := u.try(filepath.Join(tmp, consoleExeName)); err != nil || got != r.Tag {
		return fmt.Errorf(tr("the new program does not work here: %v"), cmpErr(err, got))
	}

	// the open programs are renamed, not overwritten: Windows holds their files
	var undo []func()
	back := func() {
		for _, f := range undo {
			f()
		}
	}
	for name := range programs {
		path := filepath.Join(u.dir, name)
		old := path + ".old"
		_ = os.Remove(old)
		if err := os.Rename(path, old); err != nil && !errors.Is(err, os.ErrNotExist) {
			back()
			return err
		}
		undo = append(undo, func() { _ = os.Remove(path); _ = os.Rename(old, path) })
		if err := writeAtomic(path, programs[name]); err != nil {
			back()
			return err
		}
	}
	if err := u.start(filepath.Join(u.dir, consoleExeName)); err != nil {
		back()
		return err
	}
	for name := range programs {
		_ = os.Remove(filepath.Join(u.dir, name+".old"))
	}
	return nil
}

func cmpErr(err error, got string) any {
	if err != nil {
		return err
	}
	return "version " + got
}

// download brings the two programs, after checking the zip against the fingerprint GitHub gives.
func (u *updater) download(ctx context.Context, r *published) (map[string][]byte, error) {
	for _, a := range r.Assets {
		if a.Name != updateAsset {
			continue
		}
		want, ok := strings.CutPrefix(a.Digest, "sha256:")
		if !ok || !strings.HasPrefix(a.URL, u.files) {
			break
		}
		data, err := u.fetch(ctx, a.URL, updateMax, 10*time.Minute)
		if err != nil {
			return nil, err
		}
		if sum := sha256.Sum256(data); !strings.EqualFold(hex.EncodeToString(sum[:]), want) {
			return nil, errors.New(tr("the download is not what GitHub published; nothing was changed"))
		}
		return unpackPrograms(data)
	}
	return nil, errors.New(tr("the new release has no program for Windows"))
}

func unpackPrograms(data []byte) (map[string][]byte, error) {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	out := map[string][]byte{}
	for _, name := range []string{consoleExeName, windowExeName} {
		f, err := z.Open(name)
		if err != nil {
			return nil, errors.New(tr("the new release has no program for Windows"))
		}
		out[name], err = io.ReadAll(io.LimitReader(f, updateMax))
		_ = f.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func tryVersion(exe string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := hidden(exec.CommandContext(ctx, exe, "version")).Output()
	return strings.TrimSpace(string(out)), err
}

// startInstall lets the new program install itself; it closes this one, so nobody waits for it.
func startInstall(exe string) error {
	cmd := hidden(exec.Command(exe, "install", "--no-plugins"))
	cmd.Dir = filepath.Dir(exe)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func (a *API) getUpdate(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, a.update.view())
}

func (a *API) runUpdate(w http.ResponseWriter, _ *http.Request) {
	go func() { _ = a.update.run(context.Background()) }() // the window hears how it goes from the event stream
	w.WriteHeader(http.StatusAccepted)
}
