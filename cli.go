package main

// The second way of the in-app Claude: the Claude Code CLI on this computer (with the user's subscription).
// Every message runs `claude -p`; its output (stream-json) is read line by line and passed to the chat panel; the chat
// goes on in Claude Code's own session (--resume). The canvas tools come from MCP (sketchback); everything that needs
// permission (writing files, commands) becomes a card in the chat through the approve tool (a separate MCP server open to this way only: /mcp/app).

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	providerAPI = "api"
	providerCLI = "cli"

	appMCPName       = "canvasapp"
	approveTool      = "approve"
	permissionPrompt = "mcp__" + appMCPName + "__" + approveTool
	permissionWait   = 10 * time.Minute
)

// cliSystem is added to Claude Code's own instructions. The canvas rules are in the MCP instructions; here only what being in the panel means.
const cliSystem = `You are in the chat panel inside the Sketchback app: the user sees the open board next to it and writes to you.
Every message starts with an automatic [context] part (board, selection, the digest of the brain in the first message); the user did not write it, only use it.
- The chat belongs to the board in [context]; give that one as board to the canvas tools.
- Draw instead of explaining. Write briefly in the chat (1-4 sentences), in the user's language: what you did and what you expect from them.
- For code and files: if the work touches a few files draw the plan on the board first and wait with ask_approval; once the checks pass
  draw what you changed and why with show_work (box = file, linked to the code). The user wants to understand what you did.
- Permission to write files and run commands is asked on a card; if the user refuses try another way or ask why.
- When the work is done map it with map_board.`

// ---------- finding the CLI ----------

type CLIInfo struct {
	Found    bool   `json:"found"`
	Path     string `json:"path,omitempty"`
	LoggedIn bool   `json:"logged_in"`
	Checked  bool   `json:"checked"` // the sign-in was checked at least once
	Note     string `json:"note"`    // state shown to the user in the settings
}

var cliState struct {
	mu       sync.Mutex
	info     CLIInfo
	at       time.Time
	checking bool
}

// findClaude is the path of the Claude Code CLI: PATH, then the known places (native installer, WinGet, npm).
func findClaude() string {
	if p, err := exec.LookPath("claude"); err == nil {
		return p
	}
	home, _ := os.UserHomeDir()
	for _, p := range []string{
		filepath.Join(home, ".local", "bin", "claude.exe"),
		filepath.Join(os.Getenv("LOCALAPPDATA"), "Microsoft", "WinGet", "Links", "claude.exe"),
		filepath.Join(os.Getenv("APPDATA"), "npm", "claude.cmd"),
		filepath.Join(home, ".local", "bin", "claude"),
	} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

var cliFirst sync.Once

// cliInfo gives the last known state: the first call waits for the check, later an old one (1 min) is renewed in the background (the sign-in check takes ~1 s).
func cliInfo() CLIInfo {
	cliFirst.Do(refreshCLI)
	cliState.mu.Lock()
	defer cliState.mu.Unlock()
	if !cliState.checking && time.Since(cliState.at) > time.Minute {
		cliState.checking = true
		go refreshCLI()
	}
	return cliState.info
}

func refreshCLI() {
	info := CLIInfo{Path: findClaude(), Checked: true}
	info.Found = info.Path != ""
	if info.Found {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		info.LoggedIn = hidden(exec.CommandContext(ctx, info.Path, "auth", "status")).Run() == nil
		cancel()
	}
	info.Note = cliNote(info)
	cliState.mu.Lock()
	cliState.info, cliState.at, cliState.checking = info, time.Now(), false
	cliState.mu.Unlock()
}

// ---------- permission card ----------

type Permission struct {
	ID     string   `json:"id"`
	Tool   string   `json:"tool"`             // the request: "edit a file"
	Detail string   `json:"detail"`           // relative to the project folder: convert.go, go test ./...
	Files  bool     `json:"files,omitempty"`  // writing a file inside the project: "always allow in this work" can be chosen
	Helper string   `json:"helper,omitempty"` // the helper that asks (helpers.go)
	Diff   []string `json:"diff,omitempty"`   // what will change: lines "-old" / "+new" (project.go permDiff)
	name   string   // short name of the tool (toolShort): which step of the timeline waits for permission (project.go markLive)
	answer chan answer
}

type answer struct{ allow, always bool }

// editTools pass with "always allow in this work" when inside the project; commands and the network are asked every time.
var editTools = map[string]bool{"Edit": true, "MultiEdit": true, "Write": true, "NotebookEdit": true}

// askLabels name the request on the permission card (the counterpart of the past tense in the chat line).
var askLabels = map[string]string{
	"Edit": "edit a file", "MultiEdit": "edit a file", "Write": "write a file", "NotebookEdit": "edit a notebook",
	"Bash": "run a command", "PowerShell": "run a command", "WebFetch": "open a web page", "WebSearch": "search the web",
	"Task": "start a helper agent", "Agent": "start a helper agent",
	"Read": "read files", "Glob": "look for files", "Grep": "search in files", "LS": "list a folder",
}

type permissionBook struct {
	mu      sync.Mutex
	pending map[string][]*Permission // board → those waiting
	n       int
}

var permissions = &permissionBook{pending: map[string][]*Permission{}}

func (p *permissionBook) list(board string) []*Permission {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]*Permission(nil), p.pending[board]...)
}

func (p *permissionBook) remove(board string, x *Permission) {
	p.mu.Lock()
	defer p.mu.Unlock()
	list := p.pending[board]
	for i := range list {
		if list[i] == x {
			p.pending[board] = append(list[:i:i], list[i+1:]...)
			break
		}
	}
	if len(p.pending[board]) == 0 {
		delete(p.pending, board)
	}
}

// ask opens the card and waits for the user's answer; if the chat stops or time runs out the answer is no.
func (a *Agent) askPermission(ctx context.Context, board, tool, call string, input json.RawMessage) bool {
	dir := a.workDir(board)
	files := editTools[tool] && inDir(dir, inputPath(input))
	a.mu.Lock()
	always := files && a.files[board]
	a.mu.Unlock()
	if always {
		return true
	}
	label, ok := askLabels[tool]
	label = tr(label)
	if !ok {
		label = tr("do this: ") + toolLabel(toolShort(tool))
	}
	who := a.helperOf(ctx, board, call)
	permissions.mu.Lock()
	permissions.n++
	x := &Permission{ID: fmt.Sprintf("perm-%d", permissions.n), Tool: fmt.Sprintf(tr("wants to %s"), label), Detail: toolDetail(tool, input, 400, dir), Files: files, Helper: who, Diff: permDiff(tool, input, dir), answer: make(chan answer, 1), name: toolShort(tool)}
	permissions.pending[board] = append(permissions.pending[board], x)
	permissions.mu.Unlock()
	a.hub.Broadcast(board, Op{"type": "timeline", "board": board}) // the step turns into "waiting for permission"
	defer func() {
		permissions.remove(board, x)
		a.emit(board, "permission-done", "", "id", x.ID)
		a.hub.Broadcast(board, Op{"type": "timeline", "board": board})
	}()
	a.emit(board, "permission", x.Detail, "id", x.ID, "tool", x.Tool, "files", x.Files, "diff", x.Diff, "who", x.Helper)
	timer := time.NewTimer(permissionWait)
	defer timer.Stop()
	select {
	case ans := <-x.answer:
		if ans.allow && ans.always && files {
			a.mu.Lock()
			if a.runs[board] != nil { // only while the work runs
				a.files[board] = true
			}
			a.mu.Unlock()
		}
		return ans.allow
	case <-ctx.Done():
	case <-timer.C:
	}
	return false
}

// AnswerPermission is the user's answer on the card; always: do not ask again for files inside the project during this work.
func (a *Agent) AnswerPermission(board, id string, allow, always bool) error {
	for _, x := range permissions.list(board) {
		if x.ID == id {
			select {
			case x.answer <- answer{allow, always}:
			default:
			}
			return nil
		}
	}
	return errors.New(tr("this permission request is gone"))
}

// toolShort is the name shown in the chat: drops the prefix of the canvas tools (labels.go knows these names).
func toolShort(name string) string {
	return strings.TrimPrefix(name, "mcp__"+mcpName+"__")
}

// toolDetail says in one line what the tool does: command, file, search. Paths are written relative to the working folder (dir).
func toolDetail(tool string, input json.RawMessage, max int, dir string) string {
	var in map[string]any
	_ = json.Unmarshal(input, &in)
	if tool == "ToolSearch" {
		return ""
	}
	for _, k := range []string{"command", "file_path", "notebook_path", "pattern", "url", "query", "description"} {
		if s, ok := in[k].(string); ok && strings.TrimSpace(s) != "" {
			s = relTo(dir, strings.Join(strings.Fields(s), " "))
			if (k == "file_path" || k == "notebook_path") && len([]rune(s)) > max { // the end of a path matters: the file name
				r := []rune(s)
				return "…" + string(r[len(r)-max+1:])
			}
			return shorten(s, max)
		}
	}
	if strings.HasPrefix(tool, "mcp__") {
		return ""
	}
	return shorten(string(input), max)
}

// stepEntry is the tool step in the chat log; the old / new text of a step that writes a file is kept for blame and the timeline.
func stepEntry(text, tool string, input json.RawMessage, dir string) ChatEntry {
	e := ChatEntry{Role: "tool", Text: text, Time: time.Now(), Tool: toolShort(tool)}
	if p := inputPath(input); p != "" && inDir(dir, p) {
		e.File = relFile(dir, p)
	}
	if editTools[tool] {
		var in struct {
			Old     string `json:"old_string"`
			New     string `json:"new_string"`
			Content string `json:"content"`
			Edits   []struct {
				Old string `json:"old_string"`
				New string `json:"new_string"`
			} `json:"edits"`
		}
		_ = json.Unmarshal(input, &in)
		e.Old, e.New = in.Old, either(in.New, in.Content)
		for _, x := range in.Edits {
			e.Old += x.Old + "\n"
			e.New += x.New + "\n"
		}
		e.Old, e.New = shorten(e.Old, stepTextMax), shorten(e.New, stepTextMax)
	}
	return e
}

// resultText is the text of a tool result (plain text or [{type:text, text}] parts).
func resultText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	_ = json.Unmarshal(raw, &parts)
	var out []string
	for _, p := range parts {
		if p.Type == "text" {
			out = append(out, p.Text)
		}
	}
	return strings.Join(out, "\n")
}

// inputPath is the file the tool will write.
func inputPath(input json.RawMessage) string {
	var in struct {
		File     string `json:"file_path"`
		Notebook string `json:"notebook_path"`
	}
	_ = json.Unmarshal(input, &in)
	return cmp.Or(in.File, in.Notebook)
}

// inDir says whether the path is inside the folder (a relative path is read from the folder).
func inDir(dir, path string) bool {
	if dir == "" || path == "" {
		return false
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	rel, err := filepath.Rel(dir, filepath.Clean(path))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// relTo shortens paths of the working folder in a text ("C:\…\units\convert.go" → "convert.go"); "Set-Location <folder>;" or
// "cd <folder> &&" at the start of a command is dropped, because the command runs there anyway.
func relTo(dir, s string) string {
	if dir == "" {
		return s
	}
	p := strings.ReplaceAll(regexp.QuoteMeta(filepath.ToSlash(filepath.Clean(dir))), "/", `[\\/]`)
	lead := regexp.MustCompile(`(?i)^\s*(Set-Location|cd|pushd)\s+(-Path\s+|/d\s+)?["']?` + p + `[\\/]?["']?\s*(;|&&)\s*`)
	s = lead.ReplaceAllString(s, "")
	return regexp.MustCompile(`(?i)`+p+`[\\/]`).ReplaceAllString(s, "")
}

// newAppMCPHandler is the MCP server only the in-app Claude Code sees: the permission tool. Address /mcp/app?board=<id>.
func newAppMCPHandler(agent *Agent) http.Handler {
	var mu sync.Mutex
	servers := map[string]*mcp.Server{}
	return mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		board := r.URL.Query().Get("board")
		mu.Lock()
		defer mu.Unlock()
		if s := servers[board]; s != nil {
			return s
		}
		s := mcp.NewServer(&mcp.Implementation{Name: appMCPName, Version: "0.1.0"}, nil)
		s.AddTool(&mcp.Tool{
			Name:        approveTool,
			Description: "Permission card of Sketchback: asks the user when Claude Code needs permission for something.",
			InputSchema: &jsonschema.Schema{Type: "object"},
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var in struct {
				Tool  string          `json:"tool_name"`
				Input json.RawMessage `json:"input"`
				Call  string          `json:"tool_use_id"`
			}
			_ = json.Unmarshal(req.Params.Arguments, &in)
			if len(in.Input) == 0 {
				in.Input = json.RawMessage("{}")
			}
			no := ""
			if in.Tool == "Agent" || in.Tool == "Task" {
				no = agent.askHelper(agent.runContext(board, ctx), board, in.Input)
			} else if !agent.askPermission(agent.runContext(board, ctx), board, in.Tool, in.Call, in.Input) {
				no = "the user did not allow it"
			}
			out := map[string]any{"behavior": "deny", "message": no}
			if no == "" {
				out = map[string]any{"behavior": "allow"}
				if len(in.Input) < 30000 {
					out["updatedInput"] = in.Input
				}
			}
			text, _ := json.Marshal(out)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(text)}}}, nil
		})
		servers[board] = s
		return s
	}, &mcp.StreamableHTTPOptions{SessionTimeout: 30 * time.Minute})
}

// ---------- running ----------

// cliLine is one line of the stream-json output (only the fields we use).
type cliLine struct {
	Type      string `json:"type"`
	Subtype   string `json:"subtype"`
	SessionID string `json:"session_id"`
	Parent    string `json:"parent_tool_use_id"` // set on the lines of a helper: the call that started it
	// a helper in the background (helpers.go): task_notification tells its end
	Call       string          `json:"tool_use_id"`
	Status     string          `json:"status"`
	Summary    string          `json:"summary"`
	CallResult json.RawMessage `json:"tool_use_result"`
	Message    struct {
		Content []struct {
			Type      string          `json:"type"`
			Text      string          `json:"text"`
			Name      string          `json:"name"`
			Input     json.RawMessage `json:"input"`
			ID        string          `json:"id"`          // tool_use
			ToolUseID string          `json:"tool_use_id"` // tool_result
			Content   json.RawMessage `json:"content"`     // tool_result: text or parts
			IsError   bool            `json:"is_error"`
		} `json:"content"`
	} `json:"message"`
	Event struct {
		Type  string `json:"type"`
		Delta struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"delta"`
	} `json:"event"`
	Result     string  `json:"result"`
	IsError    bool    `json:"is_error"`
	Cost       float64 `json:"total_cost_usd"`
	Turns      int     `json:"num_turns"`
	MCPServers []struct {
		Name   string `json:"name"`
		Status string `json:"status"`
	} `json:"mcp_servers"`
}

// cliArgs are the flags for claude -p; temporary files (MCP settings, extra instructions) are written to dir.
func cliArgs(dir, board, session, model, addr string, helpers bool) ([]string, error) {
	mcpConfig := map[string]any{"mcpServers": map[string]any{
		mcpName:    map[string]string{"type": "http", "url": "http://" + addr + "/mcp"},
		appMCPName: map[string]string{"type": "http", "url": "http://" + addr + "/mcp/app?board=" + board},
	}}
	data, _ := json.Marshal(mcpConfig)
	_, port, _ := strings.Cut(addr, ":") // two servers (program + trial) may work with the same board id
	configPath := filepath.Join(dir, "mcp-"+port+"-"+board+".json")
	promptPath, system := filepath.Join(dir, "system.md"), cliSystem
	if helpers {
		promptPath, system = filepath.Join(dir, "system-helpers.md"), cliSystem+helperSystem
	}
	if err := os.WriteFile(configPath, data, 0o600); err != nil {
		return nil, err
	}
	if err := os.WriteFile(promptPath, []byte(system), 0o600); err != nil {
		return nil, err
	}
	args := []string{"-p", "--output-format", "stream-json", "--verbose", "--include-partial-messages",
		"--mcp-config", configPath, "--strict-mcp-config", // the user-level sketchback may go to another server (4321): only this one
		"--append-system-prompt-file", promptPath,
		"--allowedTools", "mcp__" + mcpName + "__*", "--permission-prompt-tool", permissionPrompt,
		"--add-dir", dir}
	if model != "" {
		args = append(args, "--model", model)
	}
	if session != "" {
		args = append(args, "--resume", session)
	}
	if helpers {
		more, err := helperArgs(dir, port+"-"+board)
		if err != nil {
			return nil, err
		}
		args = append(args, more...)
	}
	return args, nil
}

// runCLI gives a user message to Claude Code and passes its stream to the chat until it is done.
func (a *Agent) runCLI(ctx context.Context, board, text, shown string, set SettingsView, attach func(context.Context) toolOut) (err error) {
	stats := apiRun{Time: time.Now(), Board: board, Request: shorten(shown, 120), Model: "Claude Code · " + set.Model}
	defer func() {
		stats.Ms = time.Since(stats.Time).Milliseconds()
		if err != nil {
			stats.Error = err.Error()
		}
		apiLog.add(stats) // shown in Settings → Tokens; the spending goes to the subscription, not to usage.json
	}()
	cf, err := a.load(board)
	if err != nil {
		return err
	}
	show := func(role, text string) {
		cf.Display = append(cf.Display, ChatEntry{Role: role, Text: text, Time: time.Now()})
	}
	defer func() {
		if v, err := a.store.Get(board); err == nil {
			cf.Seen = v.Updated
		}
		a.save(board, cf)
	}()
	show("user", shown)
	a.emit(board, "user", shown)
	a.announce(board, set, show)

	info := cliInfo()
	if !info.Found {
		show("error", tr(cliMissing))
		return errors.New(tr(cliMissing))
	}
	work := filepath.Join(os.TempDir(), "sketchback")
	if err := os.MkdirAll(work, 0o700); err != nil {
		return err
	}
	var prompt strings.Builder
	prompt.WriteString(a.contextBlock(board, shown, cf, attach != nil, cf.CLISession == ""))
	if attach != nil {
		out := attach(withViewer(ctx, "chat:"+board))
		prompt.WriteString("\n" + out.Text + "\n")
		if out.PNG != nil {
			png := filepath.Join(work, board+".png")
			if os.WriteFile(png, out.PNG, 0o600) == nil {
				fmt.Fprintf(&prompt, "Picture of the board: %s (look at it with Read).\n", png)
			}
		}
	}
	prompt.WriteString("\n" + text + "\n")

	addr := a.addr
	if addr == "" {
		addr = defaultAddr
	}
	run := &helperRun{offered: set.Helpers && knowsHelpers(cliVersion(info.Path))}
	defer a.openHelpers(board, run)()
	cf.Helpers = run.offered
	args, err := cliArgs(work, board, cf.CLISession, set.Model, addr, run.offered)
	if err != nil {
		return err
	}
	cmd := hidden(exec.CommandContext(ctx, info.Path, args...))
	cmd.Dir = a.workDir(board)
	if run.offered {
		cmd.Env = append(os.Environ(), helperEnv...)
	}
	cmd.Stdin = strings.NewReader(prompt.String())
	var stderr tailBuffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		show("error", tr("Claude Code could not be started: ")+err.Error())
		return err
	}
	var result *cliLine
	steps := map[string]int{} // tool_use id → its place in the chat log
	end := func(id, state, out string) {
		i, ok := steps[id]
		if !ok || cf.Display[i].Helper == nil || cf.Display[i].Helper.State != "run" {
			return
		}
		e := &cf.Display[i]
		e.Helper.State, e.Helper.Step, e.Out, e.Err = state, "", shorten(out, stepOutMax), state == "fail"
		a.save(board, cf)
		a.tellHelper(board, e.Helper, true)
	}
	defer func() { // the work ended or was stopped before a helper told its end
		for id := range steps {
			end(id, "stop", tr("stopped"))
		}
	}()
	scan := bufio.NewScanner(stdout)
	scan.Buffer(make([]byte, 64*1024), 16<<20)
	for scan.Scan() {
		var l cliLine
		if json.Unmarshal(scan.Bytes(), &l) != nil {
			continue
		}
		if l.SessionID != "" {
			cf.CLISession = l.SessionID
		}
		switch l.Type {
		case "system":
			if l.Subtype == "task_notification" {
				end(l.Call, cmp.Or(map[string]string{"completed": "ok", "stopped": "stop"}[l.Status], "fail"), l.Summary)
			}
			if l.Subtype == "init" {
				for _, s := range l.MCPServers {
					if s.Name == mcpName && s.Status != "connected" {
						show("info", tr("could not connect to the canvas tools (")+s.Status+")")
						a.emit(board, "error", tr("could not connect to the canvas tools (")+s.Status+")")
					}
				}
			}
		case "stream_event":
			if l.Parent == "" && l.Event.Type == "content_block_delta" && l.Event.Delta.Type == "text_delta" {
				a.emit(board, "delta", l.Event.Delta.Text)
			}
		case "assistant":
			for _, b := range l.Message.Content {
				switch b.Type {
				case "text":
					if s := strings.TrimSpace(b.Text); s != "" && l.Parent == "" {
						show("assistant", s)
						a.emit(board, "assistant", s)
					}
				case "tool_use":
					entry := toolShort(b.Name)
					if d := toolDetail(b.Name, b.Input, 80, cmd.Dir); d != "" {
						entry += " · " + d
					}
					e := stepEntry(entry, b.Name, b.Input, cmd.Dir)
					var boss *helper
					if i, ok := steps[l.Parent]; ok {
						boss = cf.Display[i].Helper
					}
					if boss == nil && (b.Name == "Agent" || b.Name == "Task") {
						e.Helper = newHelper(b.ID, b.Input)
					} else if l.Parent != "" {
						e.By = l.Parent
					}
					cf.Display = append(cf.Display, e)
					steps[b.ID] = len(cf.Display) - 1
					switch {
					case e.Helper != nil:
						a.tellHelper(board, e.Helper, true)
					case boss != nil:
						a.mu.Lock()
						run.by[b.ID] = boss
						a.mu.Unlock()
						boss.Step, boss.Steps = stepTitle(e), boss.Steps+1
						a.tellHelper(board, boss, false)
					case e.By == "":
						a.emit(board, "tool", toolLabel(entry))
					}
					a.save(board, cf) // save in between during long work
				}
			}
		case "user": // tool results: command output goes to the timeline
			for _, b := range l.Message.Content {
				if i, ok := steps[b.ToolUseID]; ok && b.Type == "tool_result" && i < len(cf.Display) {
					text := resultText(b.Content)
					if cf.Display[i].Helper != nil {
						if !launched(l.CallResult, text) {
							end(b.ToolUseID, map[bool]string{true: "fail", false: "ok"}[b.IsError], text)
						}
						continue
					}
					a.mu.Lock()
					run.heard(cf.Display[i].Tool, text)
					a.mu.Unlock()
					cf.Display[i].Out = shorten(text, stepOutMax)
					cf.Display[i].Err = b.IsError
					a.hub.Broadcast(board, Op{"type": "timeline", "board": board})
				}
			}
		case "result":
			l := l
			if result != nil { // helpers came back: Claude Code took another turn to put their work together
				l.Turns += result.Turns
			}
			result = &l
		}
	}
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		show("info", tr("stopped"))
		return nil
	}
	switch {
	case result != nil && result.IsError:
		msg := cliError(result.Result + " " + stderr.String())
		show("error", msg)
		return errors.New(msg)
	case result == nil:
		msg := cliError(stderr.String())
		if waitErr != nil && msg == "" {
			msg = waitErr.Error()
		}
		msg = tr("Claude Code stopped halfway: ") + msg
		show("error", msg)
		return errors.New(msg)
	}
	stats.Rounds = result.Turns
	a.emit(board, "usage", fmt.Sprintf(tr("Claude Code · %d turns · on your subscription"), result.Turns))
	return nil
}

func cliNote(info CLIInfo) string {
	switch {
	case !info.Found:
		return tr("Claude Code is not on this computer. Install it in PowerShell:\nirm https://claude.ai/install.ps1 | iex\nThen type claude once and sign in.")
	case !info.LoggedIn:
		return tr("Claude Code is installed but not signed in: type claude once in a terminal.")
	}
	return tr("Claude Code is ready: ") + info.Path
}

const cliMissing = "Claude Code was not found on this computer. To install it, in PowerShell: irm https://claude.ai/install.ps1 | iex — then type claude once and sign in."

// cliError gives the error text of Claude Code in words the user understands.
func cliError(text string) string {
	text = strings.TrimSpace(text)
	low := strings.ToLower(text)
	switch {
	case strings.Contains(low, "log in") || strings.Contains(low, "login") || strings.Contains(low, "not logged") || strings.Contains(low, "authenticat"):
		return tr("Claude Code is not signed in: type claude once in a terminal and sign in.")
	case strings.Contains(low, "no conversation found") || strings.Contains(low, "session"):
		if strings.Contains(low, "not found") || strings.Contains(low, "no conversation") {
			return tr("Claude Code could not find the old chat: start again with ⟳ New chat.")
		}
	}
	return shorten(text, 400)
}

// workDir is the folder Claude Code works in: the code folder of the board's project, else the program's folder.
func (a *Agent) workDir(board string) string {
	if v, err := a.store.Get(board); err == nil {
		if root := a.store.ProjectRoot(v.Project); root != "" && isDir(root) {
			return root
		}
	}
	return appDir()
}

// runContext is the context the permission tool waits on: when the work on the board is stopped the card closes too.
func (a *Agent) runContext(board string, fallback context.Context) context.Context {
	a.mu.Lock()
	defer a.mu.Unlock()
	if ctx := a.ctxs[board]; ctx != nil {
		return ctx
	}
	return fallback
}

// tailBuffer keeps only the last 4 KB (error output of Claude Code).
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > 4096 {
		t.buf = bytes.Clone(t.buf[len(t.buf)-4096:])
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}

var _ io.Writer = (*tailBuffer)(nil)
