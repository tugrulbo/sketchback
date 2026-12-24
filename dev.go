package main

// Measurements for the Settings page of the window (native/developer.go): state of the server, tool calls, API usage and the text that goes to Claude.
// Records are in memory only and limited in number; nothing is computed unless the page is open.

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

const ramBudget = 20 << 20

var startedAt = time.Now()

// ring keeps the last n records.
type ring[T any] struct {
	mu   sync.Mutex
	max  int
	list []T
}

func (r *ring[T]) add(v T) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.list) >= r.max {
		r.list = slices.Delete(r.list, 0, len(r.list)-r.max+1)
	}
	r.list = append(r.list, v)
}

// newest is a copy from new to old.
func (r *ring[T]) newest() []T {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := append([]T{}, r.list...)
	slices.Reverse(out)
	return out
}

type toolCall struct {
	Time   time.Time `json:"time"`
	Viewer string    `json:"viewer"` // mcp:<session> | chat:<board>
	Tool   string    `json:"tool"`
	Target string    `json:"target,omitempty"` // board or project
	Input  string    `json:"input"`            // shortened input
	Result string    `json:"result"`           // shortened result or error
	In     int       `json:"in"`               // bytes
	Out    int       `json:"out"`
	Image  int       `json:"image,omitempty"`
	Ms     int64     `json:"ms"`
	Failed bool      `json:"failed,omitempty"`
}

type apiRun struct {
	Time       time.Time `json:"time"`
	Board      string    `json:"board"`
	Request    string    `json:"request"`
	Model      string    `json:"model"`
	Effort     string    `json:"effort"`
	Rounds     int       `json:"rounds"`
	Input      int64     `json:"input"`
	CacheRead  int64     `json:"cache_read"`
	CacheWrite int64     `json:"cache_write"`
	Output     int64     `json:"output"`
	Cost       float64   `json:"cost"` // dollars, roughly
	Ms         int64     `json:"ms"`
	Error      string    `json:"error,omitempty"`
}

var (
	toolLog = &ring[toolCall]{max: 100}
	apiLog  = &ring[apiRun]{max: 50}
)

// logged runs the tool and measures it; MCP and the API go the same way.
func logged[T any](name string, fn func(context.Context, T) (toolOut, error)) func(context.Context, T) (toolOut, error) {
	return func(ctx context.Context, in T) (toolOut, error) {
		start := time.Now()
		out, err := fn(ctx, in)
		raw, _ := json.Marshal(in)
		var target struct{ Board, Project string }
		_ = json.Unmarshal(raw, &target)
		if target.Board == "" {
			target.Board = target.Project
		}
		c := toolCall{Time: start, Viewer: viewerOf(ctx), Tool: name, Target: target.Board, Input: shorten(string(raw), 600),
			Result: shorten(out.Text, 600), In: len(raw), Out: len(out.Text), Image: len(out.PNG), Ms: time.Since(start).Milliseconds()}
		if err != nil {
			c.Failed, c.Result = true, shorten(err.Error(), 600)
		}
		toolLog.add(c)
		harness.add(c, strings.Contains(out.Text, warningMark))
		return out, err
	}
}

type devPending struct {
	Kind string `json:"kind"` // map | review
	ID   string `json:"id"`
}

type devStatus struct {
	RAM        int64  `json:"ram"` // bytes; 0 if it cannot be measured
	RAMBudget  int64  `json:"ram_budget"`
	Heap       uint64 `json:"heap"`
	GoSys      uint64 `json:"go_sys"`      // what Go took from the operating system (without what it gave back)
	AllocTotal uint64 `json:"alloc_total"` // total allocated since the start (which work allocates how much)
	Goroutines int    `json:"goroutines"`

	Started  time.Time `json:"started"`
	Go       string    `json:"go"`
	DataDir  string    `json:"data_dir"`
	Tabs     int       `json:"tabs"`
	Open     []string  `json:"open"`
	Sessions int       `json:"sessions"` // MCP

	Projects int          `json:"projects"`
	Boards   int          `json:"boards"`
	Elements int          `json:"elements"`
	Pending  []devPending `json:"pending"`

	Calls []toolCall `json:"calls"`
	Runs  []apiRun   `json:"runs"`
	Usage []dayUsage `json:"usage"` // per day and model
}

func (a *API) devStatus(w http.ResponseWriter, r *http.Request) {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	dir, err := filepath.Abs(a.agent.dir)
	if err != nil {
		dir = a.agent.dir
	}
	s := devStatus{RAM: workingSet(), RAMBudget: ramBudget, Heap: ms.HeapAlloc, GoSys: ms.Sys - ms.HeapReleased, AllocTotal: ms.TotalAlloc, Goroutines: runtime.NumGoroutine(),
		Started: startedAt, Go: runtime.Version(), DataDir: dir, Tabs: a.hub.ClientCount(), Open: append([]string{}, a.hub.OpenBoards()...),
		Sessions: a.sessions(), Projects: len(a.store.Projects()), Pending: []devPending{}, Calls: toolLog.newest(), Runs: apiLog.newest(), Usage: usage.list()}
	for _, b := range a.store.List() {
		s.Boards++
		s.Elements += b.Count
	}
	for _, id := range a.brain.RequestedBoards() {
		s.Pending = append(s.Pending, devPending{"map", id})
	}
	for _, id := range a.brain.RequestedReviews() {
		s.Pending = append(s.Pending, devPending{"review", id})
	}
	writeJSON(w, 200, s)
}

// devCancel removes a waiting Map / Review request.
func (a *API) devCancel(w http.ResponseWriter, r *http.Request) {
	switch r.PathValue("kind") {
	case "map":
		a.brain.CancelRequest(r.PathValue("id"))
	case "review":
		a.brain.CancelReview(r.PathValue("id"))
	default:
		http.NotFound(w, r)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) devSignals(w http.ResponseWriter, r *http.Request) {
	n, boards, ready := a.brain.skillsReady()
	a.brain.mu.Lock()
	skills := a.brain.skillViews()
	a.brain.mu.Unlock()
	writeJSON(w, 200, map[string]any{"signals": a.store.signals.newest(), "skills": append([]SkillView{}, skills...),
		"corrections": n, "boards": boards, "needed": signalsNeeded, "ready": ready})
}

func (a *API) devHarness(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, harness.view(a.agent.tools, a.brain))
}

// devForget deletes a signal: something done by mistake should not become a skill.
func (a *API) devForget(w http.ResponseWriter, r *http.Request) {
	if !a.store.signals.remove(r.PathValue("id")) {
		http.NotFound(w, r)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// devContext is the same text Claude gets with get_brain.
func (a *API) devContext(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	writeJSON(w, 200, map[string]string{"text": a.brain.Brief(briefIn{Project: q.Get("project"), Query: q.Get("query"), Focus: q.Get("task")})})
}

type devTool struct {
	Name   string         `json:"name"`
	Desc   string         `json:"desc"`
	Schema map[string]any `json:"schema"`
}

// devPrompt is the fixed part: instructions and tool definitions (from the cache in every API request).
func (a *API) devPrompt(w http.ResponseWriter, r *http.Request) {
	tools := make([]devTool, len(a.agent.tools))
	for i, t := range a.agent.tools {
		tools[i] = devTool{t.Name, t.Desc, t.Schema}
	}
	writeJSON(w, 200, map[string]any{"mcp": instructions, "chat": chatSystem, "map": mapRequest("<board>"), "review": reviewRequest("<project>"), "tools": tools})
}
