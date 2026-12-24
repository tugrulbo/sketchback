package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The Claude Code plugins every user of Sketchback starts with. install adds them once at user scope, so they are there in every
// project; `install --no-plugins` leaves them out. They are other people's programs: Claude Code fetches them from their own
// marketplaces, nothing of them is in this repository, and uninstall leaves them alone.
// data/plugins.json remembers what was added: one that the user removed later does not come back with the next install
// (`install --plugins` adds it again).

type defaultPlugin struct {
	name        string // shown to the user
	id          string // plugin@marketplace
	marketplace string // GitHub repository that lists it
	about       string // through tr
	node        [3]int // lowest version of Node.js it runs with; zero: needs none
}

var defaultPlugins = []defaultPlugin{
	{name: "Superpowers", id: "superpowers@claude-plugins-official", marketplace: "anthropics/claude-plugins-official",
		about: "ways of working: think first, plan, test, review"},
	{name: "Context Mode", id: "context-mode@context-mode", marketplace: "mksglu/context-mode",
		about: "keeps long outputs out of Claude's context", node: [3]int{24, 15, 0}},
}

const pluginWait = 3 * time.Minute // for one command; the first one may download a whole marketplace

type pluginSetup struct {
	run  func(name string, args ...string) (string, error) // output and error of a program
	say  func(done bool, text string)
	file string // data/plugins.json
}

// installPlugins never stops the installation: Sketchback works without them, and every problem is told with the way to do it by hand.
func installPlugins(dataDir string, again bool) {
	claude := findClaude()
	if claude == "" {
		fmt.Println("! " + tr("Claude Code was not found. Install it (https://claude.com/claude-code), then run the installation again: it adds the plugins Superpowers and Context Mode."))
		return
	}
	s := pluginSetup{
		file: filepath.Join(dataDir, "plugins.json"),
		say: func(done bool, text string) {
			fmt.Println(map[bool]string{true: "✓ ", false: "! "}[done] + text)
		},
		run: func(name string, args ...string) (string, error) {
			if name == "claude" {
				name = claude
			}
			ctx, cancel := context.WithTimeout(context.Background(), pluginWait)
			defer cancel()
			out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
			if ctx.Err() != nil {
				err = errors.New(tr("no answer within three minutes"))
			}
			return string(out), err
		},
	}
	s.all(again)
}

func (s *pluginSetup) all(again bool) {
	out, err := s.run("claude", "plugin", "list", "--json")
	var have []struct {
		ID string `json:"id"`
	}
	if err == nil {
		err = json.Unmarshal([]byte(out), &have)
	}
	if err != nil {
		s.say(false, fmt.Sprintf(tr("the plugins of Claude Code could not be read (is it up to date?): %s"), lastLine(out, err)))
		return
	}
	added := map[string]time.Time{}
	if data, err := os.ReadFile(s.file); err == nil {
		_ = json.Unmarshal(data, &added)
	}
	for _, p := range defaultPlugins {
		plain, _, _ := strings.Cut(p.id, "@")
		_, before := added[p.id]
		there := false
		for _, h := range have { // from another marketplace it is the same plugin
			name, _, _ := strings.Cut(h.ID, "@")
			there = there || name == plain
		}
		switch {
		case there:
			s.say(true, fmt.Sprintf(tr("%s plugin: was there already"), p.name))
			added[p.id] = time.Now()
		case before && !again:
			s.say(true, fmt.Sprintf(tr("%s plugin: you removed it, it stays out (to add it again: sketchback.exe install --plugins)"), p.name))
		case s.add(p):
			added[p.id] = time.Now()
		}
	}
	if data, err := json.MarshalIndent(added, "", "  "); err == nil && os.MkdirAll(filepath.Dir(s.file), 0o755) == nil {
		_ = os.WriteFile(s.file, append(data, '\n'), 0o644)
	}
}

func (s *pluginSetup) add(p defaultPlugin) bool {
	if p.node != [3]int{} {
		need := fmt.Sprintf("%d.%d.%d", p.node[0], p.node[1], p.node[2])
		out, err := s.run("node", "--version")
		if err != nil {
			s.say(false, fmt.Sprintf(tr("%s plugin: left out, it needs Node.js %s or newer (https://nodejs.org); then run the installation again"), p.name, need))
			return false
		}
		if v := version(out); slices.Compare(v[:], p.node[:]) < 0 {
			s.say(false, fmt.Sprintf(tr("%s plugin: left out, it needs Node.js %s or newer and %s is installed; update it, then run the installation again"), p.name, need, strings.TrimSpace(out)))
			return false
		}
	}
	// Adding a marketplace that is there already is not an error worth telling: the installation shows whether it worked.
	market, marketErr := s.run("claude", "plugin", "marketplace", "add", p.marketplace)
	if out, err := s.run("claude", "plugin", "install", p.id, "--scope", "user"); err != nil {
		if marketErr != nil {
			out, err = market, marketErr
		}
		s.say(false, fmt.Sprintf(tr("%s plugin: could not be added: %s"), p.name, lastLine(out, err)))
		s.say(false, fmt.Sprintf(tr("by hand: %s"), "claude plugin marketplace add "+p.marketplace+"  ·  claude plugin install "+p.id))
		return false
	}
	s.say(true, fmt.Sprintf(tr("%s plugin added for every project: %s"), p.name, tr(p.about)))
	return true
}

var versionNumbers = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)`)

func version(s string) (v [3]int) {
	if m := versionNumbers.FindStringSubmatch(s); m != nil {
		for i := range v {
			v[i], _ = strconv.Atoi(m[i+1])
		}
	}
	return
}

// lastLine is what a program said at the end: usually its reason for failing.
func lastLine(out string, err error) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	return either(strings.TrimSpace(lines[len(lines)-1]), err.Error())
}
