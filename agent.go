package main

// The API end of the harness: the in-app chat. Every board has its own chat (board = chat).
// Layers (as on the brain-architecture board):
//   instructions  fixed system prompt (cached)
//   context       [context] added to every user message: board, selection, the brain in the first message
//   tools         the same tools as MCP (tools.go), streamed and in a tool loop
//   memory        writes to the brain through map_board / remember; server-side compaction in a long chat
//
// 	<data>/settings.json        API key, model, effort (on this computer only; in .gitignore)
// 	<data>/chats/<board>.json   chat: what the screen shows + the API history (sent back unchanged)

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

const (
	defaultModel  = autoModel // route.go picks the model per request
	defaultEffort = "high"
	maxToolRounds = 40
)

var chatModels = []string{autoModel, "claude-opus-5-5", "claude-sonnet-5-5", "claude-haiku-5-5", "claude-fable-5-2"}
var chatEfforts = []string{"low", "medium", "high", "xhigh", "max"}

const chatSystem = instructions + `

You are in the chat panel inside the Sketchback app: the user sees the open board next to it and writes to you.
Every user message starts with an automatic [context] part (which board you are on, what the user selected, the digest
of the brain in the first message); the user did not write it, do not answer it, only use it.
- The chat belongs to the board in [context]; give that one as board to the tools (unless another one is needed).
- Draw instead of explaining. Write briefly in the chat (1-4 sentences): what you drew and what you expect from the user.
- If [context] has the digest of the brain call get_brain only to search for a subject (query). Before drawing look at the board with
  get_board; after drawing the warnings in the tool result are enough, if you need to check by eye use get_board(image:true).
- When the work is done map it with map_board; if you learned something lasting about the user, remember.`

type Settings struct {
	Language string `json:"language,omitempty"` // en | tr; storedLanguage (locale.go) reads it before anything else starts
	APIKey   string `json:"api_key,omitempty"`
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
	Provider string `json:"provider,omitempty"` // api | cli (cli.go); empty: api if there is a key, else cli

	Tuning *Tuning `json:"tuning,omitempty"`
	// Version 1: the old default (Opus on every request) became "auto" (route.go)
	Version int `json:"version,omitempty"`
}

type SettingsView struct {
	HasKey    bool     `json:"has_key"`
	Language  string   `json:"language"`
	Languages []string `json:"languages"`
	Provider  string   `json:"provider"` // api | cli
	Ready     bool     `json:"ready"`    // Claude can be called the chosen way (there is a key / the CLI was found)
	CLI       CLIInfo  `json:"cli"`
	KeySource string   `json:"key_source"` // env | file | ""
	Model     string   `json:"model"`
	Effort    string   `json:"effort"`
	Models    []string `json:"models"`
	Efforts   []string `json:"efforts"`
	Tuning    Tuning   `json:"tuning"`
	Defaults  Tuning   `json:"defaults"`
	Helpers   bool     `json:"-"` // the work may be shared out (helpers.go)
	Route     string   `json:"-"` // why this request's model was picked (route.go); empty when picked by hand
}

type ChatEntry struct {
	Role string    `json:"role"` // user | assistant | tool | error | info
	Text string    `json:"text,omitempty"`
	Time time.Time `json:"time"`
	// tool step on the Claude Code path (timeline, blame; project.go): tool, file relative to the root, what was written, output
	Tool string `json:"tool,omitempty"`
	File string `json:"file,omitempty"`
	Old  string `json:"old,omitempty"`
	New  string `json:"new,omitempty"`
	Out  string `json:"out,omitempty"`
	Err  bool   `json:"err,omitempty"`
	// big work shared out (helpers.go): the step that started a helper, and on the steps of a helper whose they are
	Helper *helper `json:"helper,omitempty"`
	By     string  `json:"by,omitempty"`
}

type chatFile struct {
	Version    int               `json:"version"`
	Seen       time.Time         `json:"seen"` // when Claude last saw the board
	Display    []ChatEntry       `json:"display"`
	CLISession string            `json:"cli_session,omitempty"` // session on the Claude Code path (--resume)
	Helpers    bool              `json:"helpers,omitempty"`     // the last work could be shared out (helpers.go)
	Model      string            `json:"model,omitempty"`       // the model of the last API request: thinking is dropped when it changes
	API        []json.RawMessage `json:"api"`                   // anthropic.BetaMessageParam, sent back unchanged
}

type Agent struct {
	addr  string // the address the server listens on: the MCP connection of the inner Claude Code goes here (a trial server may be on another port)
	store *Store
	hub   *Hub
	brain *Brain
	tools []toolDef
	dir   string

	mu       sync.Mutex
	settings Settings
	runs     map[string]context.CancelFunc
	ctxs     map[string]context.Context // context of the running chat (the permission card closes with it)
	files    map[string]bool            // always allow files inside the project during this work (chosen on the card, dropped when the work is done)
	helpers  map[string]*helperRun      // helpers of the running work (helpers.go)
	step     map[string]string          // what Claude is doing right now on each running board (last tool line)
}

func NewAgent(dir string, store *Store, hub *Hub, brain *Brain, tools []toolDef) *Agent {
	a := &Agent{store: store, hub: hub, brain: brain, tools: tools, dir: dir, runs: map[string]context.CancelFunc{}, ctxs: map[string]context.Context{}, files: map[string]bool{}, step: map[string]string{}, helpers: map[string]*helperRun{}}
	usage.open(dir)
	harness.open(dir)
	routes.open(dir)
	go cliInfo() // whether Claude Code is installed: known before the first page opens
	if data, err := os.ReadFile(a.settingsPath()); err == nil {
		_ = json.Unmarshal(data, &a.settings)
		if t := a.settings.Tuning; t != nil {
			if err := t.check(); err != nil {
				log.Printf("the periods in settings.json are not valid, using the defaults: %v", err)
			} else {
				setTuning(*t)
			}
		}
		if a.settings.Version < 1 { // the user chose per-request models (model-routing board): the old default moves to auto
			if a.settings.Model == opusModel {
				a.settings.Model = ""
			}
			a.settings.Version = 1
			if data, err := json.MarshalIndent(a.settings, "", "  "); err == nil {
				_ = os.WriteFile(a.settingsPath(), append(data, '\n'), 0o600)
			}
		}
	}
	return a
}

func (a *Agent) settingsPath() string         { return filepath.Join(a.dir, "settings.json") }
func (a *Agent) chatPath(board string) string { return filepath.Join(a.dir, "chats", board+".json") }

// ---------- settings ----------

func (a *Agent) Settings() SettingsView {
	a.mu.Lock()
	defer a.mu.Unlock()
	v := SettingsView{Language: language(), Languages: languages, Model: a.settings.Model, Effort: a.settings.Effort, Models: chatModels, Efforts: chatEfforts, Tuning: tuning(), Defaults: defaultTuning()}
	if v.Model == "" {
		v.Model = defaultModel
	}
	if v.Effort == "" {
		v.Effort = defaultEffort
	}
	switch {
	case os.Getenv("ANTHROPIC_API_KEY") != "":
		v.HasKey, v.KeySource = true, "env"
	case a.settings.APIKey != "":
		v.HasKey, v.KeySource = true, "file"
	}
	v.CLI = cliInfo()
	v.Provider = a.settings.Provider
	if v.Provider == "" {
		v.Provider = map[bool]string{true: providerAPI, false: providerCLI}[v.HasKey]
	}
	v.Ready = v.HasKey
	if v.Provider == providerCLI {
		v.Ready = v.CLI.Found
	}
	return v
}

type settingsIn struct {
	APIKey   *string `json:"api_key"`
	ClearKey bool    `json:"clear_key"`
	Model    *string `json:"model"`
	Effort   *string `json:"effort"`
	Provider *string `json:"provider"`
	Tuning   *Tuning `json:"tuning"`
	Language *string `json:"language"` // en | tr
}

func (a *Agent) UpdateSettings(in settingsIn) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.settings
	if in.APIKey != nil && strings.TrimSpace(*in.APIKey) != "" {
		s.APIKey = strings.TrimSpace(*in.APIKey)
	}
	if in.ClearKey {
		s.APIKey = ""
	}
	if in.Model != nil {
		if !contains(chatModels, *in.Model) {
			return fmt.Errorf(tr("unknown model %q"), *in.Model)
		}
		s.Model = *in.Model
	}
	if in.Effort != nil {
		if !contains(chatEfforts, *in.Effort) {
			return fmt.Errorf(tr("unknown effort %q"), *in.Effort)
		}
		s.Effort = *in.Effort
	}
	if in.Provider != nil {
		if *in.Provider != providerAPI && *in.Provider != providerCLI {
			return fmt.Errorf(tr("unknown way %q"), *in.Provider)
		}
		s.Provider = *in.Provider
	}
	if in.Tuning != nil {
		if err := in.Tuning.check(); err != nil {
			return err
		}
		s.Tuning = in.Tuning
	}
	if in.Language != nil {
		if !contains(languages, *in.Language) {
			return fmt.Errorf(tr("unknown language %q"), *in.Language)
		}
		s.Language = *in.Language
	}
	data, _ := json.MarshalIndent(s, "", "  ")
	if err := os.WriteFile(a.settingsPath(), append(data, '\n'), 0o600); err != nil {
		return err
	}
	a.settings = s
	if in.Language != nil && *in.Language != language() {
		setLanguage(*in.Language)
		a.hub.Broadcast("", Op{"type": "language", "language": *in.Language})
	}
	if in.Tuning != nil {
		setTuning(*in.Tuning)
		a.hub.Broadcast("", Op{"type": "brain"}) // open windows take the new periods
	}
	return nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// ---------- chat log ----------

func (a *Agent) load(board string) (*chatFile, error) {
	cf := &chatFile{Version: 1, Display: []ChatEntry{}, API: []json.RawMessage{}}
	data, err := os.ReadFile(a.chatPath(board))
	if errors.Is(err, os.ErrNotExist) {
		return cf, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, cf); err != nil {
		return nil, fmt.Errorf(tr("the chat file could not be read: %w"), err)
	}
	return cf, nil
}

func (a *Agent) save(board string, cf *chatFile) {
	_ = os.MkdirAll(filepath.Dir(a.chatPath(board)), 0o755)
	data, err := json.Marshal(cf)
	if err == nil {
		tmp := a.chatPath(board) + ".tmp"
		if err = os.WriteFile(tmp, data, 0o644); err == nil {
			err = os.Rename(tmp, a.chatPath(board))
		}
	}
	if err != nil {
		log.Printf("the chat %s could not be saved: %v", board, err)
	}
}

type ChatView struct {
	Display     []ChatEntry   `json:"display"`
	Running     bool          `json:"running"`
	Permissions []*Permission `json:"permissions"` // permission requests of Claude Code waiting for an answer
}

func (a *Agent) View(board string) (ChatView, error) {
	cf, err := a.load(board)
	if err != nil {
		return ChatView{}, err
	}
	a.mu.Lock()
	running := a.runs[board] != nil
	a.mu.Unlock()
	shown := make([]ChatEntry, 0, len(cf.Display))
	for _, e := range cf.Display {
		if e.By != "" {
			continue // the steps of a helper: the timeline has them, the chat has its row
		}
		if e.Role == "tool" {
			e.Text = toolLabel(e.Text) // the log has the name of the tool, the screen its label
		}
		shown = append(shown, e)
	}
	return ChatView{Display: shown, Running: running, Permissions: permissions.list(board)}, nil
}

// busy: Claude is working on some board.
func (a *Agent) busy() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.runs) > 0
}

// Reset starts a new chat; the old one is not deleted, it moves to chats/archive/.
func (a *Agent) Reset(board string) error {
	a.mu.Lock()
	busy := a.runs[board] != nil
	a.mu.Unlock()
	if busy {
		return errors.New(tr("Claude is still working; stop it first"))
	}
	p := a.chatPath(board)
	if _, err := os.Stat(p); err != nil {
		return nil
	}
	arch := filepath.Join(a.dir, "chats", "archive")
	_ = os.MkdirAll(arch, 0o755)
	if err := os.Rename(p, filepath.Join(arch, board+"-"+time.Now().Format("20060102-150405")+".json")); err != nil {
		return err
	}
	seen.forget("chat:" + board) // a new chat has not seen the board
	listed.forget("chat:" + board)
	heard.forget("chat:" + board)
	a.emit(board, "reset", "")
	return nil
}

func (a *Agent) Stop(board string) {
	a.mu.Lock()
	cancel := a.runs[board]
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (a *Agent) emit(board, kind, text string, extra ...any) {
	ev := Op{"type": "chat", "board": board, "kind": kind, "text": text}
	for i := 0; i+1 < len(extra); i += 2 {
		ev[extra[i].(string)] = extra[i+1]
	}
	to := board
	if globalKinds[kind] {
		to = "" // every window: the work strip shows progress and permissions from any board
		a.mu.Lock()
		switch kind {
		case "user":
			a.step[board] = tr("started")
		case "tool", "helper":
			a.step[board] = text
		case "done":
			delete(a.step, board)
		}
		a.mu.Unlock()
	}
	a.hub.Broadcast(to, ev)
}

// globalKinds: chat events every open window gets (small and rare); streamed text stays on its own board.
var globalKinds = map[string]bool{"user": true, "model": true, "tool": true, "helper": true, "permission": true, "permission-done": true, "done": true, "error": true}

// activity is one board where Claude is working: shown in the work strip when a window opens.
type activity struct {
	Board       string        `json:"board"`
	Title       string        `json:"title"`
	Step        string        `json:"step"`
	Permissions []*Permission `json:"permissions"`
}

// Activity lists the boards Claude is working on now, with what it is doing and the permissions it waits for.
func (a *Agent) Activity() []activity {
	a.mu.Lock()
	boards := make([]string, 0, len(a.runs))
	for b := range a.runs {
		boards = append(boards, b)
	}
	steps := maps.Clone(a.step)
	a.mu.Unlock()
	slices.Sort(boards)
	out := []activity{}
	for _, b := range boards {
		title := b
		if v, err := a.store.Get(b); err == nil && v.Title != "" {
			title = v.Title
		}
		out = append(out, activity{Board: b, Title: title, Step: steps[b], Permissions: permissions.list(b)})
	}
	return out
}

// ---------- loop ----------

// Send takes the user's message and runs Claude in the background; progress comes as SSE "chat" events.
// shown: the short form for the chat (empty: the text itself; keeps the long instructions of ready requests such as Map out of sight).
// attach: ready information added to the request (board, brain); collected in the background.
func (a *Agent) Send(board, text, shown string, attach func(context.Context) toolOut) error {
	text = strings.TrimSpace(text)
	if shown == "" {
		shown = text
	}
	if text == "" {
		return errors.New(tr("the message is empty"))
	}
	if _, err := a.store.Get(board); err != nil {
		return err
	}
	set := a.Settings()
	if !set.Ready {
		if set.Provider == providerCLI {
			return errors.New(cliMissing)
		}
		return errors.New(tr("no API key: add one in the settings of the chat panel"))
	}
	a.mu.Lock()
	if a.runs[board] != nil {
		a.mu.Unlock()
		return errors.New(tr("Claude is already working on this board"))
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.runs[board] = cancel
	a.ctxs[board] = ctx
	key := a.settings.APIKey
	a.mu.Unlock()
	set.Helpers = set.Provider == providerCLI && !set.Tuning.NoHelpers && isBig(set.Model, text, shown)
	if set.Provider == providerCLI && set.Model == autoModel && a.waitingPlan(board) { // "yes, start": short words, big work
		set.Model, set.Route, set.Helpers = opusModel, tr("the plan is waiting"), !set.Tuning.NoHelpers
	} else {
		set.Model, set.Route = pickModel(set.Model, text, shown)
	}

	go func() {
		defer func() {
			a.mu.Lock()
			delete(a.runs, board)
			delete(a.ctxs, board)
			delete(a.files, board)
			a.mu.Unlock()
			cancel()
			a.hub.Broadcast(board, Op{"type": "timeline", "board": board}) // the "running" steps end
			releaseMemorySoon()
		}()
		run := a.run
		if set.Provider == providerCLI {
			run = func(ctx context.Context, board, text, shown, _ string, set SettingsView, attach func(context.Context) toolOut) error {
				return a.runCLI(ctx, board, text, shown, set, attach)
			}
		}
		if err := run(ctx, board, text, shown, key, set, attach); err != nil {
			a.emit(board, "error", err.Error())
		}
		a.emit(board, "done", "")
	}()
	return nil
}

// contextBlock builds the context of the harness: what Claude has to know right now.
// first: the first message of the chat (the digest of the brain is added).
// said: this message of the user (to find terms of the glossary).
func (a *Agent) contextBlock(board, said string, cf *chatFile, attached, first bool) string {
	v, _ := a.store.Get(board)
	var sb strings.Builder
	sb.WriteString("[context — automatic, not written by the user]\n")
	fmt.Fprintf(&sb, "board: %s %q · project %s (%s) · %d elements\n", v.ID, v.Title, v.Project, a.store.ProjectTitle(v.Project), len(v.Elements))
	if len(v.Selection) > 0 {
		fmt.Fprintf(&sb, "elements the user has selected now: %s\n", strings.Join(v.Selection, ", "))
	}
	glossaryHits(&sb, a.brain.Terms(), said)
	harness.briefed("chat:" + board)
	if !attached {
		speechLines(&sb, "chat:"+board, v, false)
	}
	switch {
	case attached: // the board and the brain are in the request
	case first:
		sb.WriteString("First message of this chat. Digest of the brain:\n")
		sb.WriteString(a.brain.BoardContext(board))
	case v.Updated.After(cf.Seen.Add(time.Second)):
		sb.WriteString("the board changed since your last message: look with get_board if needed\n")
	}
	return sb.String()
}

func (a *Agent) run(ctx context.Context, board, text, shown, key string, set SettingsView, attach func(context.Context) toolOut) (err error) {
	stats := apiRun{Time: time.Now(), Board: board, Request: shorten(shown, 120), Model: set.Model, Effort: set.Effort}
	defer func() {
		stats.Ms = time.Since(stats.Time).Milliseconds()
		if err != nil {
			stats.Error = err.Error()
		}
		apiLog.add(stats)
		usage.add(stats)
	}()
	cf, err := a.load(board)
	if err != nil {
		return err
	}
	if cf.Model != "" && cf.Model != set.Model {
		cf.API = stripThinking(cf.API)
	}
	cf.Model = set.Model
	msgs := make([]anthropic.BetaMessageParam, 0, len(cf.API)+2)
	for _, raw := range cf.API {
		var m anthropic.BetaMessageParam
		if err := json.Unmarshal(raw, &m); err != nil {
			return fmt.Errorf(tr("the chat history could not be read (New chat starts from the beginning): %w"), err)
		}
		msgs = append(msgs, m)
	}
	push := func(m anthropic.BetaMessageParam) {
		msgs = append(msgs, m)
		raw, _ := json.Marshal(m)
		cf.API = append(cf.API, raw)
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
	first := []anthropic.BetaContentBlockParamUnion{anthropic.NewBetaTextBlock(a.contextBlock(board, shown, cf, attach != nil, len(cf.API) == 0))}
	if attach != nil {
		out := attach(withViewer(ctx, "chat:"+board))
		first = append(first, anthropic.NewBetaTextBlock(out.Text))
		if out.PNG != nil {
			first = append(first, anthropic.NewBetaImageBlock(pngSource(out.PNG)))
		}
	}
	push(anthropic.NewBetaUserMessage(append(first, anthropic.NewBetaTextBlock(text))...))

	opts := []option.RequestOption{}
	if os.Getenv("ANTHROPIC_API_KEY") == "" && key != "" {
		opts = append(opts, option.WithAPIKey(key))
	}
	client := anthropic.NewClient(opts...)

	tools := make([]anthropic.BetaToolUnionParam, 0, len(a.tools))
	byName := map[string]toolDef{}
	for _, t := range a.tools {
		byName[t.Name] = t
		props := t.Schema["properties"]
		if props == nil {
			props = map[string]any{} // a tool without parameters: input_schema has to be sent all the same
		}
		schema := anthropic.BetaToolInputSchemaParam{Properties: props}
		if req, ok := t.Schema["required"].([]any); ok {
			for _, r := range req {
				schema.Required = append(schema.Required, fmt.Sprint(r))
			}
		}
		tools = append(tools, anthropic.BetaToolUnionParam{OfTool: &anthropic.BetaToolParam{
			Name:                t.Name,
			Description:         anthropic.String(t.Desc),
			InputSchema:         schema,
			EagerInputStreaming: anthropic.Bool(true), // let large apply_ops inputs stream in
		}})
	}

	betas := []anthropic.AnthropicBeta{anthropic.AnthropicBetaCompact2026_01_12}
	params := anthropic.BetaMessageNewParams{
		Model:     anthropic.Model(set.Model),
		MaxTokens: 64000,
		System:    []anthropic.BetaTextBlockParam{{Text: chatSystem, CacheControl: anthropic.NewBetaCacheControlEphemeralParam()}},
		Tools:     tools,
		// Cache: a breakpoint at the end of the chat history too (each turn reads the earlier ones cheaply).
		CacheControl: anthropic.NewBetaCacheControlEphemeralParam(),
		OutputConfig: anthropic.BetaOutputConfigParam{Effort: anthropic.BetaOutputConfigEffort(set.Effort)},
		// In long chats the server summarizes old context; the compaction block it returns is kept in the history as it is.
		ContextManagement: anthropic.BetaContextManagementConfigParam{
			Edits: []anthropic.BetaContextManagementConfigEditUnionParam{{OfCompact20260112: &anthropic.BetaCompact20260112EditParam{}}},
		},
	}
	if set.Model != "claude-haiku-5-5" {
		// If the safety classifier refuses, the request runs again with the fallback model in the same call.
		betas = append(betas, anthropic.AnthropicBetaServerSideFallback2026_07_01)
		params.Fallbacks = anthropic.BetaFallbacksParamOfDefault()
	}
	params.Betas = betas

	for round := 0; round < maxToolRounds; round++ {
		params.Messages = msgs
		stream := client.Beta.Messages.NewStreaming(ctx, params)
		msg := anthropic.BetaMessage{}
		for stream.Next() {
			ev := stream.Current()
			if err := msg.Accumulate(ev); err != nil {
				log.Printf("the stream could not be put together: %v", err)
			}
			if d, ok := ev.AsAny().(anthropic.BetaRawContentBlockDeltaEvent); ok {
				if t, ok := d.Delta.AsAny().(anthropic.BetaTextDelta); ok {
					a.emit(board, "delta", t.Text)
				}
			}
		}
		if err := stream.Err(); err != nil {
			if ctx.Err() != nil {
				show("info", tr("stopped"))
				return nil
			}
			show("error", apiErrorText(err))
			return errors.New(apiErrorText(err))
		}
		stats.Rounds++
		stats.Input += msg.Usage.InputTokens
		stats.Output += msg.Usage.OutputTokens
		stats.CacheRead += msg.Usage.CacheReadInputTokens
		stats.CacheWrite += msg.Usage.CacheCreationInputTokens
		stats.Cost += usageCost(set.Model, msg.Usage.InputTokens, msg.Usage.CacheReadInputTokens, msg.Usage.CacheCreationInputTokens, msg.Usage.OutputTokens)
		push(msg.ToParam())

		var said strings.Builder
		var calls []anthropic.BetaToolUseBlock
		for _, block := range msg.Content {
			switch b := block.AsAny().(type) {
			case anthropic.BetaTextBlock:
				said.WriteString(b.Text)
			case anthropic.BetaCompactionBlock: // the old list was summarized; the next look gives the full list
				seen.forget("chat:" + board)
				listed.forget("chat:" + board)
				heard.forget("chat:" + board)
			case anthropic.BetaToolUseBlock:
				calls = append(calls, b)
			}
		}
		if s := strings.TrimSpace(said.String()); s != "" {
			show("assistant", s)
			a.emit(board, "assistant", s)
		}

		switch msg.StopReason {
		case anthropic.BetaStopReasonToolUse:
		case anthropic.BetaStopReasonRefusal:
			t := tr("Claude did not answer this request for safety reasons")
			if msg.StopDetails.Explanation != "" {
				t += ": " + msg.StopDetails.Explanation
			}
			show("error", t)
			return errors.New(t)
		case anthropic.BetaStopReasonMaxTokens:
			show("error", tr("the answer hit the length limit"))
			return errors.New(tr("the answer hit the length limit"))
		default:
			a.emit(board, "usage", fmt.Sprintf(tr("last answer: %s tokens in (%s from the cache) · %s out"), trNum(stats.Input), trNum(stats.CacheRead), trNum(stats.Output)))
			return nil
		}

		// Run the tools; all results go back in one user message.
		results := make([]anthropic.BetaContentBlockParamUnion, 0, len(calls))
		for _, c := range calls {
			a.emit(board, "tool", toolLabel(c.Name))
			show("tool", c.Name)
			t, ok := byName[c.Name]
			var out toolOut
			var err error
			if !ok {
				err = fmt.Errorf("unknown tool %q", c.Name)
			} else {
				out, err = t.Run(withViewer(ctx, "chat:"+board), []byte(c.JSON.Input.Raw()))
			}
			tr := anthropic.BetaToolResultBlockParam{ToolUseID: c.ID}
			if err != nil {
				tr.IsError = anthropic.Bool(true)
				tr.Content = []anthropic.BetaToolResultBlockParamContentUnion{{OfText: &anthropic.BetaTextBlockParam{Text: err.Error()}}}
			} else {
				if out.Text == "" {
					out.Text = "done"
				}
				tr.Content = []anthropic.BetaToolResultBlockParamContentUnion{{OfText: &anthropic.BetaTextBlockParam{Text: out.Text}}}
				if out.PNG != nil {
					src := pngSource(out.PNG)
					tr.Content = append(tr.Content, anthropic.BetaToolResultBlockParamContentUnion{OfImage: &anthropic.BetaImageBlockParam{
						Source: anthropic.BetaImageBlockParamSourceUnion{OfBase64: &src},
					}})
				}
			}
			results = append(results, anthropic.BetaContentBlockParamUnion{OfToolResult: &tr})
		}
		push(anthropic.NewBetaUserMessage(results...))
		a.save(board, cf) // save in between during long loops
		if ctx.Err() != nil {
			show("info", tr("stopped"))
			return nil
		}
	}
	show("error", tr("the tool loop hit its limit"))
	return errors.New(tr("the tool loop hit its limit"))
}

// announce shows in the chat which model took the request when it was picked automatically (route.go).
func (a *Agent) announce(board string, set SettingsView, show func(role, text string)) {
	if set.Route == "" {
		return
	}
	t := set.Model + " · " + set.Route
	show("model", t)
	a.emit(board, "model", t)
}

func pngSource(png []byte) anthropic.BetaBase64ImageSourceParam {
	return anthropic.BetaBase64ImageSourceParam{Data: base64.StdEncoding.EncodeToString(png), MediaType: anthropic.BetaBase64ImageSourceMediaTypeImagePNG}
}

// apiErrorText gives API errors in words the user understands.
func apiErrorText(err error) string {
	var apierr *anthropic.Error
	if errors.As(err, &apierr) {
		switch apierr.StatusCode {
		case 401:
			return tr("the API key is not valid (401): check it in the settings")
		case 403:
			return tr("this key may not use this model (403)")
		case 404:
			return tr("the model was not found (404): pick another one in the settings")
		case 429:
			return tr("rate limit (429): try again in a moment")
		case 529:
			return tr("the API is overloaded (529): try again in a moment")
		}
		return fmt.Sprintf(tr("API error %d: %s"), apierr.StatusCode, shorten(apierr.Error(), 300))
	}
	return tr("connection error: ") + shorten(err.Error(), 300)
}
