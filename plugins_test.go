package main

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// fakePrograms answers in the place of claude and node; nothing is installed on this computer.
type fakePrograms struct {
	installed []string
	node      string // "" when Node.js is missing
	offline   bool
	calls     []string
	said      []string
}

func (f *fakePrograms) setup(dir string) *pluginSetup {
	f.calls, f.said = nil, nil
	return &pluginSetup{
		file: filepath.Join(dir, "plugins.json"),
		say: func(done bool, text string) {
			f.said = append(f.said, map[bool]string{true: "ok ", false: "! "}[done]+text)
		},
		run: func(name string, args ...string) (string, error) {
			call := name + " " + strings.Join(args, " ")
			f.calls = append(f.calls, call)
			switch {
			case name == "node" && f.node == "":
				return "", errors.New("not found")
			case name == "node":
				return f.node + "\n", nil
			case call == "claude plugin list --json":
				var ids []string
				for _, id := range f.installed {
					ids = append(ids, `{"id":"`+id+`"}`)
				}
				return "[" + strings.Join(ids, ",") + "]", nil
			case f.offline:
				return "cloning…\ncould not resolve host\n", errors.New("exit status 1")
			case args[1] == "install":
				f.installed = append(f.installed, args[2])
			}
			return "", nil
		},
	}
}

func TestDefaultPlugins(t *testing.T) {
	dir := t.TempDir()
	f := &fakePrograms{node: "v24.15.0"}
	f.setup(dir).all(false)
	if want := []string{"superpowers@claude-plugins-official", "context-mode@context-mode"}; !slices.Equal(f.installed, want) {
		t.Fatalf("installed %v, want %v; said %q", f.installed, want, f.said)
	}
	if !slices.Contains(f.calls, "claude plugin install context-mode@context-mode --scope user") {
		t.Errorf("not for every project: %q", f.calls)
	}

	// The next installation leaves them alone, and one the user removed stays out until asked for.
	f.installed = f.installed[:1]
	f.setup(dir).all(false)
	if len(f.installed) != 1 || !strings.Contains(strings.Join(f.said, "\n"), "you removed it") {
		t.Errorf("installed %v; said %q", f.installed, f.said)
	}
	f.setup(dir).all(true)
	if len(f.installed) != 2 {
		t.Errorf("--plugins did not add it again: %v", f.installed)
	}
}

func TestDefaultPluginsWithProblems(t *testing.T) {
	for _, c := range []struct {
		name string
		f    fakePrograms
		have int
		said string
	}{
		{"no node", fakePrograms{}, 1, "Node.js 24.15.0 or newer"},
		{"old node", fakePrograms{node: "v22.4.1"}, 1, "v22.4.1 is installed"},
		{"offline", fakePrograms{node: "v26.0.0", offline: true}, 0, "could not resolve host"},
		{"from another marketplace", fakePrograms{node: "v26.0.0", installed: []string{"superpowers@superpowers-marketplace"}}, 2, "was there already"},
	} {
		dir := t.TempDir()
		c.f.setup(dir).all(false)
		if said := strings.Join(c.f.said, "\n"); len(c.f.installed) != c.have || !strings.Contains(said, c.said) {
			t.Errorf("%s: installed %v; said %q", c.name, c.f.installed, said)
		}
		// What could not be added is tried again the next time.
		c.f.node, c.f.offline = "v26.0.0", false
		c.f.setup(dir).all(false)
		if len(c.f.installed) != 2 {
			t.Errorf("%s: the next installation did not add the rest: %v", c.name, c.f.installed)
		}
	}
}
