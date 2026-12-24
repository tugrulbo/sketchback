package main

// Big work with helpers ("orchestra"): on the Claude Code path a request that is a plan, a design or long work (route.go) goes to Opus,
// which may share it out: a reader (Haiku) looks things up, builders (Sonnet) write code, a drawer (Sonnet) draws. Claude Code runs them
// side by side itself (--agents); here are who they are, their limits, and what the user sees of them: a row per helper in the chat,
// the state on the box of the part, the name in the timeline and on the permission card.
// No helper starts without a yes: --settings sends every start to our permission tool, which lets it through once the plan on the
// board was approved in this work, and otherwise shows a card.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// helper is one helper as the user sees it.
type helper struct {
	ID    string `json:"id"` // id of the tool call that started it
	Kind  string `json:"kind"`
	Model string `json:"model,omitempty"`
	Task  string `json:"task"`
	Box   string `json:"box,omitempty"` // the box of its part on the board
	State string `json:"state"`         // run | ok | fail | stop
	Step  string `json:"step,omitempty"`
	Steps int    `json:"steps"`
}

// helperRun is what one piece of work knows about its helpers; guarded by Agent.mu.
type helperRun struct {
	offered  bool
	approved bool               // the user said yes to the plan in this work
	by       map[string]*helper // tool call of a helper → the helper
}

type helperKind struct {
	Description string   `json:"description"`
	Prompt      string   `json:"prompt"`
	Tools       []string `json:"tools"`
	Model       string   `json:"model"`
	MaxTurns    int      `json:"maxTurns"`
}

// markOrigin: the app marked the box of a part, nobody drew: not in the timeline (store.go).
const markOrigin = "helpers"

const maxHelpers = 3 // working at the same time

func canvasTools(names ...string) []string {
	for i, n := range names {
		names[i] = "mcp__" + mcpName + "__" + n
	}
	return names
}

const helperRules = ` You are a helper: you do one part of a bigger piece of work, others do the other parts at the same time.
Do only what the task says. Do not ask the user, do not start other work. Your last message goes to the one who puts the parts together: short, facts first
(files with line numbers, what is done, what is not, what you tried); say plainly what does not work.`

var helperKinds = map[string]helperKind{
	"reader": {
		Description: "Looks things up: searches and reads files and boards and answers with a short summary. Changes nothing. Cheap: use it before you plan and for every wide search.",
		Prompt:      "You look things up and sum them up." + helperRules,
		Tools:       append([]string{"Read", "Grep", "Glob"}, canvasTools("get_board", "get_brain", "list_boards", "code_map", "trace", "why")...),
		Model:       "haiku", MaxTurns: 30,
	},
	"builder": {
		Description: "Writes and tests code. Give each builder its own files: two builders never write the same file.",
		Prompt:      "You write code in the files the task names and no others, and run the checks that belong to them." + helperRules,
		Tools:       append([]string{"Read", "Grep", "Glob", "Edit", "Write", "Bash", "PowerShell"}, canvasTools("get_board")...),
		Model:       "sonnet", MaxTurns: 60,
	},
	"drawer": {
		Description: "Draws on the board, inside the area you give it (x, y, width, height).",
		Prompt:      "You draw on the board the task names, only inside the area it gives, and leave what others drew alone." + helperRules,
		Tools: append([]string{"Read"}, canvasTools("get_board", "apply_ops", "draw_diagram", "draw_sequence", "draw_technical", "draw_wireframe",
			"draw_chart")...),
		Model: "sonnet", MaxTurns: 30,
	},
}

// helperSystem is added to cliSystem for big work.
const helperSystem = `

HELPERS: this looks like big work, so you can share it out with the Agent tool: reader (looks up), builder (code), drawer (board). No other kinds.
Use them only if at least two parts can really go on side by side; otherwise do the work yourself, that is cheaper.
1. Draw the parts with draw_diagram: a box for each part (a short English id) and a last one for putting them together. Then ask_approval.
   No helper starts before the user says yes. If the user corrects the plan, correct the drawing first.
2. Start the helpers in one message, at most 3 at a time. description is "<id of the box>: <the part in a few words, in the user's language>".
   prompt must stand on its own: the helper sees neither this chat nor the brain. Give the goal, the files it may write, the board id and the area for
   drawing, and what done looks like. Parts that write the same file belong to one builder.
3. The app marks the boxes of the parts (doing, done, blocked) and shows the user each helper: do not do that yourself.
4. When they are back read what they wrote, look at the parts together, run the checks, correct what does not fit, then show_work and map_board.`

// ---------- offering them ----------

// knowsHelpers: --agents takes a file since Claude Code 2.1.281.
func knowsHelpers(claude string) bool {
	v := version(claude)
	return slices.Compare(v[:], []int{2, 1, 281}) >= 0
}

var cliVersions sync.Map // program and its time → version

func cliVersion(path string) string {
	key := path
	if st, err := os.Stat(path); err == nil {
		key += st.ModTime().String()
	}
	if v, ok := cliVersions.Load(key); ok {
		return v.(string)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := hidden(exec.CommandContext(ctx, path, "--version")).Output()
	if err != nil {
		return ""
	}
	cliVersions.Store(key, string(out))
	return string(out)
}

// helperArgs writes the settings of the helpers into the work folder and gives the flags for them.
func helperArgs(dir, name string) ([]string, error) {
	agents, _ := json.Marshal(helperKinds)
	settings, _ := json.Marshal(map[string]any{"permissions": map[string]any{"ask": []string{"Agent"}}})
	var args []string
	for flag, data := range map[string][]byte{"--agents": agents, "--settings": settings} {
		path := filepath.Join(dir, strings.TrimLeft(flag, "-")+"-"+name+".json")
		if err := os.WriteFile(path, data, 0o600); err != nil {
			return nil, err
		}
		args = append(args, flag, path)
	}
	return args, nil
}

// helperEnv keeps the helpers few and flat: a helper cannot start another one.
var helperEnv = []string{"CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS=" + strconv.Itoa(maxHelpers), "CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH=1"}

// waitingPlan: the last work on the board offered helpers and its plan still waits for the user's answer.
func (a *Agent) waitingPlan(board string) bool {
	cf, err := a.load(board)
	return err == nil && cf.Helpers && pendingGate(board) != nil
}

// ---------- the yes ----------

// askHelper decides about the start of a helper: "" lets it start, anything else is the reason why not.
func (a *Agent) askHelper(ctx context.Context, board string, input json.RawMessage) string {
	var in struct {
		Kind string `json:"subagent_type"`
	}
	_ = json.Unmarshal(input, &in)
	if _, ok := helperKinds[in.Kind]; !ok {
		return "only these helpers work here: reader, builder or drawer (subagent_type)"
	}
	a.mu.Lock()
	r := a.helpers[board]
	yes := r != nil && r.approved
	a.mu.Unlock()
	if yes || a.askPermission(ctx, board, "Agent", "", input) {
		return ""
	}
	return "the user does not want this helper now: draw the parts and wait with ask_approval, or do the work yourself"
}

// heard looks for the user's yes to the plan in the result of a step.
func (r *helperRun) heard(tool, out string) {
	if tool == "ask_approval" && (strings.HasPrefix(out, approvedText) || strings.HasPrefix(out, pickedText)) {
		r.approved = true
	}
}

// helperOf is the helper that made this tool call. The permission request may come before the line that tells it.
func (a *Agent) helperOf(ctx context.Context, board, call string) string {
	for range 20 {
		a.mu.Lock()
		r := a.helpers[board]
		var h *helper
		if r != nil {
			h = r.by[call]
		}
		a.mu.Unlock()
		if h != nil {
			return h.name() + " · " + h.Task
		}
		if r == nil || !r.offered || call == "" {
			return ""
		}
		select {
		case <-ctx.Done():
			return ""
		case <-time.After(25 * time.Millisecond):
		}
	}
	return ""
}

// ---------- what they do ----------

func (h *helper) name() string {
	switch h.Kind {
	case "reader":
		return tr("Reader")
	case "builder":
		return tr("Builder")
	case "drawer":
		return tr("Drawer")
	}
	return tr("Helper")
}

func newHelper(id string, input json.RawMessage) *helper {
	var in struct {
		Kind  string `json:"subagent_type"`
		Task  string `json:"description"`
		Model string `json:"model"`
	}
	_ = json.Unmarshal(input, &in)
	h := &helper{ID: id, Kind: in.Kind, Model: either(in.Model, helperKinds[in.Kind].Model), Task: strings.TrimSpace(in.Task), State: "run"}
	if box, task, ok := strings.Cut(h.Task, ":"); ok && box != "" && !strings.ContainsAny(box, " \t") {
		h.Box, h.Task = box, strings.TrimSpace(task)
	}
	h.Task = shorten(h.Task, 120)
	return h
}

// helperStates: the state of a helper → the status of its box.
var helperStates = map[string]string{"run": "doing", "ok": "done", "fail": "blocked", "stop": "todo"}

// tellHelper passes the state of a helper to the windows and, when the state changed, to the box of its part.
func (a *Agent) tellHelper(board string, h *helper, box bool) {
	text := h.name() + " · " + either(h.Step, h.Task)
	a.emit(board, "helper", text, "helper", *h)
	if box && h.Box != "" {
		a.markBox(board, h.Box, helperStates[h.State])
	}
}

// markBox sets the status of a box Claude drew: directly, or on the suggestion if it still is one.
func (a *Agent) markBox(board, id, status string) {
	v, err := a.store.Get(board)
	if err != nil {
		return
	}
	ops := []Op{{"op": "update", "id": id, "props": map[string]any{"status": status}}}
	if indexOf(v.Elements, id) >= 0 {
		_, _, _ = a.store.Apply(board, ops, markOrigin, "claude")
	} else if slices.ContainsFunc(v.Pencil, func(o Op) bool { return pencilID(o) == id }) {
		_, _ = a.store.Draw(board, ops)
	}
}

// launched: the result of the tool call only says that the helper works in the background; its end comes as a task_notification.
func launched(result json.RawMessage, text string) bool {
	var r struct {
		Status string `json:"status"`
	}
	_ = json.Unmarshal(result, &r)
	return r.Status == "async_launched" || strings.HasPrefix(text, "Async agent launched")
}

// helperTitles gives the name of the helper for its steps in the chat log.
func helperTitles(chat []ChatEntry) map[string]*helper {
	out := map[string]*helper{}
	for _, e := range chat {
		if e.Helper != nil {
			out[e.Helper.ID] = e.Helper
		}
	}
	return out
}

func (h *helper) title() string {
	return fmt.Sprintf(tr("%s started: %s"), h.name(), h.Task)
}

func (a *Agent) openHelpers(board string, r *helperRun) func() {
	a.mu.Lock()
	r.by = map[string]*helper{}
	a.helpers[board] = r
	a.mu.Unlock()
	return func() {
		a.mu.Lock()
		delete(a.helpers, board)
		a.mu.Unlock()
	}
}
