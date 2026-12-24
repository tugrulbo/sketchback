package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeRelease struct {
	tag, digest string
	zip         []byte
	asked       int
	agent       string
}

func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, text := range files {
		f, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write([]byte(text))
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// exeText is the smallest file that installing takes for a program.
func exeText(name string) string {
	pe := make([]byte, 0x200)
	copy(pe, "MZ")
	pe[0x3c] = 0x80
	copy(pe[0x80:], "PE\x00\x00")
	pe[0x80+24], pe[0x80+25] = 0x0b, 0x02
	return string(pe) + name
}

func updateTest(t *testing.T) (*updater, *fakeRelease, *bool) {
	t.Helper()
	f := &fakeRelease{tag: "v1.1.0", zip: zipOf(t, map[string]string{"sketchback.exe": exeText("new"), "sketchback-window.exe": exeText("new window"), "README.md": "x"})}
	sum := sha256.Sum256(f.zip)
	f.digest = "sha256:" + hex.EncodeToString(sum[:])
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	mux.HandleFunc("/latest", func(w http.ResponseWriter, r *http.Request) {
		f.asked++
		f.agent = r.UserAgent()
		_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": f.tag, "html_url": "https://github.com/someone/sketchback/releases/tag/" + f.tag,
			"assets": []any{map[string]any{"name": updateAsset, "digest": f.digest, "browser_download_url": srv.URL + "/zip"}}})
	})
	mux.HandleFunc("/zip", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(f.zip) })
	dir := t.TempDir()
	for _, n := range []string{"sketchback.exe", windowExeName} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(exeText("old")), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	started := false
	u := &updater{version: "v1.0.0", dir: dir, latest: srv.URL + "/latest", files: srv.URL + "/", hub: NewHub(),
		try:   func(string) (string, error) { return f.tag, nil },
		start: func(string) error { started = true; return nil }}
	return u, f, &started
}

func (u *updater) installed(t *testing.T) string {
	t.Helper()
	var out []string
	for _, n := range []string{"sketchback.exe", windowExeName} {
		data, err := os.ReadFile(filepath.Join(u.dir, n))
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, string(data[0x200:]))
	}
	return strings.Join(out, ",")
}

func TestNewVersionIsNoticed(t *testing.T) {
	u, f, _ := updateTest(t)
	u.check(t.Context())
	if v := u.view(); v.Latest != "v1.1.0" || v.State != "" {
		t.Errorf("not noticed: %+v", v)
	}
	if !strings.HasPrefix(f.agent, "sketchback") {
		t.Errorf("asks GitHub as %q", f.agent)
	}
	f.tag = "v1.0.0"
	u.check(t.Context())
	if v := u.view(); v.Latest != "" {
		t.Errorf("the same version is not news: %+v", v)
	}
}

func TestVersionOrder(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"v1.1.0", "v1.0.9", true}, {"v1.10.0", "v1.9.0", true}, {"v1.0.0", "v1.0.0", false}, {"v0.9.0", "v1.0.0", false}, {"nightly", "v1.0.0", false}, {"v1.1.0-beta", "v1.0.0", false}} {
		if newerVersion(c.a, c.b) != c.want {
			t.Errorf("%s after %s: %v", c.a, c.b, !c.want)
		}
	}
}

func TestNoQuestionWithoutVersionOrWhenOff(t *testing.T) {
	u, f, _ := updateTest(t)
	u.version = "" // built by hand
	u.check(t.Context())
	u.version = "v1.0.0"
	off := defaultTuning()
	off.NoUpdates = true
	setTuning(off)
	t.Cleanup(func() { setTuning(defaultTuning()) })
	u.check(t.Context())
	if f.asked != 0 {
		t.Errorf("GitHub was asked %d times", f.asked)
	}
}

func TestUpdateReplacesThePrograms(t *testing.T) {
	u, _, started := updateTest(t)
	u.check(t.Context())
	if u.installed(t) != "old,old" {
		t.Fatal("something changed without the button")
	}
	if err := u.run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := u.installed(t); got != "new,new window" || !*started {
		t.Errorf("installed %s, started %v", got, *started)
	}
	if left, _ := filepath.Glob(filepath.Join(u.dir, "*")); len(left) != 2 {
		t.Errorf("left behind: %v", left)
	}
}

func TestWrongDownloadChangesNothing(t *testing.T) {
	for name, spoil := range map[string]func(*updater, *fakeRelease){
		"fingerprint":    func(_ *updater, f *fakeRelease) { f.digest = "sha256:" + strings.Repeat("0", 64) },
		"no fingerprint": func(_ *updater, f *fakeRelease) { f.digest = "" },
		"no window": func(_ *updater, f *fakeRelease) {
			f.zip = zipOf(t, map[string]string{"sketchback.exe": exeText("new")})
			sum := sha256.Sum256(f.zip)
			f.digest = "sha256:" + hex.EncodeToString(sum[:])
		},
		"does not run": func(u *updater, _ *fakeRelease) {
			u.try = func(string) (string, error) { return "", errors.New("broken") }
		},
		"other version": func(u *updater, _ *fakeRelease) { u.try = func(string) (string, error) { return "v0.1.0", nil } },
		"other address": func(u *updater, _ *fakeRelease) { u.files = "https://github.com/someone/sketchback/releases/download/" },
	} {
		t.Run(name, func(t *testing.T) {
			u, f, started := updateTest(t)
			spoil(u, f)
			u.check(t.Context())
			if err := u.run(t.Context()); err == nil {
				t.Error("no error")
			}
			if got := u.installed(t); got != "old,old" || *started {
				t.Errorf("installed %s, started %v", got, *started)
			}
			if v := u.view(); v.State != "failed" || v.Note == "" {
				t.Errorf("the user is not told: %+v", v)
			}
		})
	}
}

func TestFailedStartPutsTheOldOnesBack(t *testing.T) {
	u, _, _ := updateTest(t)
	u.start = func(string) error { return errors.New("no") }
	u.check(t.Context())
	if err := u.run(t.Context()); err == nil || u.installed(t) != "old,old" {
		t.Errorf("err %v, installed %s", err, u.installed(t))
	}
}

func TestAsksTheRepositoryOfTheRelease(t *testing.T) {
	releaseTag, releaseRepo = "v1.0.0", "someone/sketchback"
	t.Cleanup(func() { releaseTag, releaseRepo = "", "" })
	u := newUpdater(t.TempDir(), NewHub())
	if u.version != "v1.0.0" || u.latest != "https://api.github.com/repos/someone/sketchback/releases/latest" || u.files != "https://github.com/someone/sketchback/releases/download/" {
		t.Errorf("%+v", u)
	}
}
