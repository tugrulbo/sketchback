package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode/utf16"
)

// Installation (sketchback.exe install): turns Sketchback into a program and connects it to Claude Code in every project.
//   - sketchback-app.exe: the same program with the window subsystem of Windows (no console window)
//   - sketchback-window.exe: the program's window (built in native/, copied here)
//   - shortcuts on the desktop and in the Start menu, start in the background with Windows
//   - ~/.claude.json → mcpServers: Claude Code reaches the same brain from any folder
//   - ~/.claude/skills/canvas: the /canvas skill
//   - the default Claude Code plugins (plugins.go), for every project
// uninstall takes everything back except the plugins and never touches the data (data/). install can run again: it also updates the program after a build.

const (
	appExeName   = "sketchback-app.exe"
	iconFileName = "sketchback.ico"
	mcpName      = "sketchback"
	skillName    = "canvas"

	oldName = "shared-canvas" // the name of the program and its files until December 2026; install and uninstall take them away
)

var mcpEntry = json.RawMessage(`{"type":"http","url":"http://` + defaultAddr + `/mcp"}`)

func command(name string, args []string) error {
	allowed := map[string][]string{"install": {"--plugins", "--no-plugins"}}[name]
	for _, a := range args {
		if !slices.Contains(allowed, a) {
			return fmt.Errorf(tr("unknown option %q"), a)
		}
	}
	switch name {
	case "quit":
		return quitRunning(defaultAddr)
	case "install":
		return install(!slices.Contains(args, "--no-plugins"), slices.Contains(args, "--plugins"))
	case "uninstall":
		return uninstall()
	}
	return fmt.Errorf(tr("unknown command %q"), name)
}

func installPaths() (dir, home string, err error) {
	if runtime.GOOS != "windows" {
		return "", "", errors.New(tr("installing works on Windows only for now"))
	}
	exe, err := os.Executable()
	if err != nil {
		return "", "", err
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	if strings.EqualFold(filepath.Base(exe), appExeName) {
		return "", "", errors.New(tr("run the installation with sketchback.exe"))
	}
	home, err = os.UserHomeDir()
	return filepath.Dir(exe), home, err
}

// install: plugins says whether the default plugins are added, again whether also those the user removed.
func install(plugins, again bool) error {
	dir, home, err := installPaths()
	if err != nil {
		return err
	}
	step := func(format string, a ...any) { fmt.Printf("✓ "+format+"\n", a...) }

	if _, err := windowProgram(dir); err != nil { // before anything is closed or replaced
		return err
	}
	if err := quitRunning(defaultAddr); err != nil {
		return err
	}
	exe, _ := os.Executable()
	src, err := os.ReadFile(exe)
	if err != nil {
		return err
	}
	gui, err := windowsSubsystem(src)
	if err != nil {
		return err
	}
	app := filepath.Join(dir, appExeName)
	// The closing program finishes its writes and exits within a few seconds; its file stays locked until then.
	for try := 0; ; try++ {
		if err = writeAtomic(app, gui); err == nil || try == 50 {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err != nil {
		return fmt.Errorf(tr("could not write %s (is it open?): %w"), appExeName, err)
	}
	window := filepath.Join(dir, windowExeName)
	if err := installWindow(filepath.Join(dir, "native", windowExeName), window); err != nil {
		return fmt.Errorf("window: %w", err)
	}
	icon := filepath.Join(dir, iconFileName)
	if err := writeAtomic(icon, icoFile(16, 24, 32, 48, 64)); err != nil {
		return err
	}
	step(tr("program: %s · its window: %s"), app, windowExeName)
	removeOldName(dir)

	if err := shortcuts(true, app, icon, dir); err != nil {
		return fmt.Errorf(tr("shortcuts: %w"), err)
	}
	step(tr("\"Sketchback\" on the desktop and in the Start menu; starts in the background with Windows"))

	changed, err := claudeServer(filepath.Join(home, ".claude.json"), true)
	if err != nil {
		return fmt.Errorf(tr("Claude Code connection: %w"), err)
	}
	step(tr("Claude Code is connected in every project (%s)"), map[bool]string{true: tr("added"), false: tr("was there already")}[changed])

	if err := writeSkill(home); err != nil {
		return fmt.Errorf(tr("skill: %w"), err)
	}
	step(tr("/%s skill: %s"), skillName, filepath.Join(home, ".claude", "skills", skillName))

	data := dataHome(dir, "data")
	if err := exec.Command(app, "-app").Start(); err != nil {
		return err
	}
	step(tr("Sketchback is open · brain: %s"), data)
	if plugins {
		installPlugins(data, again)
	}
	fmt.Println(tr("New Claude Code chats see the connection; restart the ones that are open."))
	return nil
}

func uninstall() error {
	dir, home, err := installPaths()
	if err != nil {
		return err
	}
	if err := quitRunning(defaultAddr); err != nil {
		return err
	}
	if err := shortcuts(false, "", "", ""); err != nil {
		return fmt.Errorf(tr("shortcuts: %w"), err)
	}
	if _, err := claudeServer(filepath.Join(home, ".claude.json"), false); err != nil {
		return fmt.Errorf(tr("Claude Code connection: %w"), err)
	}
	_ = os.RemoveAll(filepath.Join(home, ".claude", "skills", skillName))
	_ = os.Remove(filepath.Join(dir, appExeName))
	_ = os.Remove(filepath.Join(dir, windowExeName))
	_ = os.Remove(filepath.Join(dir, windowExeName+".old"))
	_ = os.Remove(filepath.Join(dir, iconFileName))
	removeOldName(dir)
	fmt.Println(tr("✓ shortcuts, the Claude Code connection and the /canvas skill are removed; data/ is still there"))
	return nil
}

// removeOldName deletes the installed files of the time the program was called Shared Canvas.
func removeOldName(dir string) {
	for _, end := range []string{"-app.exe", "-window.exe", "-window.exe.old", ".ico"} {
		path := filepath.Join(dir, oldName+end)
		for range 25 { // the program that was just closed holds its file for a moment
			if err := os.Remove(path); err == nil || errors.Is(err, os.ErrNotExist) {
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
}

// installWindow puts the freshly built window beside the program. Without a new build the installed one stays.
// A window that is still open (it holds unsaved code) keeps running from the renamed file.
func installWindow(built, path string) error {
	src, err := os.ReadFile(built)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	gui, err := windowsSubsystem(src)
	if err != nil {
		return err
	}
	old := path + ".old"
	_ = os.Remove(old)
	if err := os.Rename(path, old); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := writeAtomic(path, gui); err != nil {
		_ = os.Rename(old, path)
		return err
	}
	_ = os.Remove(old)
	return nil
}

// windowsSubsystem turns the copy of the program into a windowed (GUI) one, so that no console window opens with it.
// One field of the PE header changes (Subsystem 3 → 2); the code itself is the same.
func windowsSubsystem(pe []byte) ([]byte, error) {
	if len(pe) < 0x40 || string(pe[:2]) != "MZ" {
		return nil, errors.New(tr("the program file could not be read (no MZ)"))
	}
	at := int(binary.LittleEndian.Uint32(pe[0x3c:]))
	if at+24+70 > len(pe) || string(pe[at:at+4]) != "PE\x00\x00" {
		return nil, errors.New(tr("the program file could not be read (no PE)"))
	}
	optional := at + 24
	if magic := binary.LittleEndian.Uint16(pe[optional:]); magic != 0x10b && magic != 0x20b {
		return nil, errors.New(tr("the program file could not be read"))
	}
	out := bytes.Clone(pe)
	binary.LittleEndian.PutUint16(out[optional+68:], 2)
	return out, nil
}

func writeAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// shortcuts adds or removes the shortcuts (with the shortcut object of Windows itself, through PowerShell).
// All names are removed first: the language, and with it the name, may have changed since the last installation.
func shortcuts(add bool, app, icon, dir string) error {
	script := `$ErrorActionPreference = 'Stop'
$places = @(
  @([Environment]::GetFolderPath('Desktop'), '-app'),
  @([Environment]::GetFolderPath('Programs'), '-app'),
  @([Environment]::GetFolderPath('Startup'), '-app -background'))
$shell = New-Object -ComObject WScript.Shell
foreach ($p in $places) {
  foreach ($old in 'Sketchback.lnk', 'Ortak Tuval.lnk', 'Shared Canvas.lnk') {
    Remove-Item -LiteralPath (Join-Path $p[0] $old) -ErrorAction SilentlyContinue
  }
  if ($env:SC_ADD -ne '1') { continue }
  $l = $shell.CreateShortcut((Join-Path $p[0] ($env:SC_NAME + '.lnk')))
  $l.TargetPath = $env:SC_APP
  $l.Arguments = $p[1]
  $l.WorkingDirectory = $env:SC_DIR
  $l.IconLocation = $env:SC_ICON + ',0'
  $l.Description = $env:SC_NAME + ' + Claude'
  $l.Save()
}`
	units := utf16.Encode([]rune(script))
	raw := make([]byte, len(units)*2)
	for i, u := range units {
		binary.LittleEndian.PutUint16(raw[i*2:], u)
	}
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-EncodedCommand", base64.StdEncoding.EncodeToString(raw))
	cmd.Env = append(os.Environ(), "SC_ADD="+map[bool]string{true: "1", false: "0"}[add], "SC_APP="+app, "SC_ICON="+icon, "SC_DIR="+dir, "SC_NAME="+tr("Sketchback"))
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// claudeServer adds Sketchback to the user settings of Claude Code (~/.claude.json → mcpServers) or takes it out.
// Every other field stays as it is; before the first change a copy of the file is kept as .before-sketchback.
// When taking out, only an entry that points to our address is removed; the entry with the old name goes either way.
func claudeServer(path string, add bool) (bool, error) {
	cfg := map[string]json.RawMessage{}
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		if err := json.Unmarshal(data, &cfg); err != nil {
			return false, fmt.Errorf(tr("could not read %s, left untouched: %w"), path, err)
		}
	case !errors.Is(err, os.ErrNotExist):
		return false, err
	}
	servers := map[string]json.RawMessage{}
	if raw, ok := cfg["mcpServers"]; ok {
		if err := json.Unmarshal(raw, &servers); err != nil {
			return false, fmt.Errorf(tr("could not read mcpServers, left untouched: %w"), err)
		}
	}
	ours := func(name string) bool { return strings.Contains(string(servers[name]), defaultAddr+"/mcp") }
	old := ours(oldName)
	if old {
		delete(servers, oldName)
	}
	if add {
		if !old && sameJSON(servers[mcpName], mcpEntry) {
			return false, nil
		}
		servers[mcpName] = mcpEntry
	} else {
		if !old && !ours(mcpName) {
			return false, nil
		}
		if ours(mcpName) {
			delete(servers, mcpName)
		}
	}
	if len(servers) == 0 {
		delete(cfg, "mcpServers")
	} else {
		raw, _ := json.Marshal(servers)
		cfg["mcpServers"] = raw
	}
	if data != nil {
		if _, err := os.Stat(path + ".before-sketchback"); errors.Is(err, os.ErrNotExist) {
			if err := os.WriteFile(path+".before-sketchback", data, 0o600); err != nil {
				return false, err
			}
		}
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(cfg); err != nil {
		return false, err
	}
	if err := writeAtomic(path, out.Bytes()); err != nil {
		// If Claude Code keeps the file open it cannot be replaced: write into it.
		if err := os.WriteFile(path, out.Bytes(), 0o600); err != nil {
			return false, err
		}
	}
	return true, nil
}

func sameJSON(a, b json.RawMessage) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	ja, _ := json.Marshal(x)
	jb, _ := json.Marshal(y)
	return bytes.Equal(ja, jb)
}

// ensureClaude checks the connection when the program starts: if Claude Code rewrites its settings from its own copy the entry comes back.
func ensureClaude() {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	if changed, err := claudeServer(filepath.Join(home, ".claude.json"), true); err != nil {
		log.Printf("Claude Code connection: %v", err)
	} else if changed {
		log.Printf("Claude Code connection added again")
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "skills", skillName, "SKILL.md")); errors.Is(err, os.ErrNotExist) {
		_ = writeSkill(home)
	}
}

func writeSkill(home string) error {
	dir := filepath.Join(home, ".claude", "skills", skillName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return writeAtomic(filepath.Join(dir, "SKILL.md"), []byte(skillText))
}

// skillText is the skill Claude Code sees in every project. The detailed rules are in the MCP instructions; here only when and in which order.
const skillText = `---
name: canvas
description: Sketchback — a drawing board and brain shared with the user (sketchback MCP). Use it in any project when starting work, planning, explaining something and when work is done. It draws instead of writing; the decisions of earlier work are in the brain.
---

# Sketchback

Sketchback is a program running on this computer (http://localhost:4321). The memory you share with the user
(the brain) and your drawing board are there; it is the same brain in every project and every chat. Its tools are ` + "`mcp__sketchback__…`" + `. Write to the user, and on the board, in the language they write in.

1. **Starting work:** read the brain with ` + "`get_brain(task)`" + `. Before deciding on a subject search it with ` + "`get_brain(query)`" + `;
   do not contradict earlier decisions, refer to them.
2. **A board for this work:** if no project fits the repository you are in ` + "`create_project`" + ` (id = folder name of the repository), then ` + "`create_board`" + `.
3. **For work on a few files** draw the plan before any code with ` + "`draw_diagram`" + ` (first box "Your request: …": the request in your own words) and wait for approval with ` + "`ask_approval`" + `.
   For a design (screen, layout) draw 2-4 options in separate frames and let the user pick with ` + "`ask_approval`" + ` ` + "`options`" + `.
   While working give the boxes ` + "`status`" + ` (doing / done) and ` + "`code:\"file:line\"`" + `.
4. **When explaining** draw instead of writing; after a large drawing explain it step by step with ` + "`tell`" + ` and tell the user to press ▶ Walkthrough.
5. **When the work is done** (checks pass) draw every changed file with its reason with ` + "`show_work`" + `, then map it with ` + "`map_board`" + `.
6. **The user's language:** the GLOSSARY in the digest holds their own terms ("time stamp" = timeline); read what they write with it.
   If they explain a new term of their own or correct you with "by X I meant Y", propose it with ` + "`define_term`" + `.

If the tools are missing Sketchback is closed: ask the user to open "Sketchback" on the desktop, then go on.
`
