package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// fakeHelpers is what Claude Code writes when it shares the work out: a reader that ends at once and a builder in the background.
func fakeHelpers() {
	for _, l := range []string{
		`{"type":"system","subtype":"init","session_id":"s1","mcp_servers":[{"name":"sketchback","status":"connected"}]}`,
		`{"type":"assistant","parent_tool_use_id":null,"message":{"content":[{"type":"tool_use","id":"t1","name":"Agent","input":{"subagent_type":"reader","description":"find-uses: Where is the stock used","prompt":"…"}},{"type":"tool_use","id":"t2","name":"Agent","input":{"subagent_type":"builder","description":"write-screen: Write the screen","prompt":"…"}}]}}`,
		`{"type":"system","subtype":"task_started","task_id":"a2","tool_use_id":"t2","description":"x"}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t2","content":[{"type":"text","text":"Async agent launched successfully. agentId: a2"}]}]},"tool_use_result":{"status":"async_launched"}}`,
		`{"type":"assistant","parent_tool_use_id":"t1","message":{"content":[{"type":"text","text":"I am the reader."},{"type":"tool_use","id":"u1","name":"Grep","input":{"pattern":"stock"}}]}}`,
		`{"type":"stream_event","parent_tool_use_id":"t1","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"inner"}}}`,
		`{"type":"user","parent_tool_use_id":"t1","message":{"content":[{"type":"tool_result","tool_use_id":"u1","content":"stock.go:3"}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":[{"type":"text","text":"It is used in stock.go."}]}]},"tool_use_result":{"status":"completed"}}`,
		`{"type":"assistant","parent_tool_use_id":"t2","message":{"content":[{"type":"tool_use","id":"u2","name":"Bash","input":{"command":"go test ./..."}}]}}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"They work.","num_turns":4,"session_id":"s1"}`, // the first turn ends while a helper still works
		`{"type":"system","subtype":"task_notification","task_id":"a2","tool_use_id":"t2","status":"failed","summary":"The tests do not pass."}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"One part is missing."}]}}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"ok","num_turns":3,"session_id":"s1"}`,
	} {
		fmt.Println(l)
	}
}

func helperRunTest(t *testing.T, said string) (*Agent, string) {
	t.Helper()
	agent, log := cliTestAgent(t)
	t.Setenv("FAKE_CLAUDE_HELPERS", "1")
	mustDraw(t, agent.store, "chat-board",
		put(Element{"id": "find-uses", "type": "rect", "x": 0.0, "y": 0.0, "w": 100.0, "h": 50.0}),
		put(Element{"id": "write-screen", "type": "rect", "x": 0.0, "y": 100.0, "w": 100.0, "h": 50.0}))
	agent.store.Flush()
	_ = os.Remove(agent.store.journalPath("chat-board")) // only what happens during the work counts
	if err := agent.Send("chat-board", said, "", nil); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, agent, "chat-board")
	return agent, log
}

const bigWork = "stok ekranını baştan tasarla ve yaz"

func TestHelpersAreShownApart(t *testing.T) {
	agent, _ := helperRunTest(t, bigWork)
	v, _ := agent.View("chat-board")
	var got []string
	for _, e := range v.Display {
		if e.Helper != nil {
			got = append(got, fmt.Sprintf("%s|%s|%s|%s|%d", e.Helper.Kind, e.Helper.Model, e.Helper.Task, e.Helper.State, e.Helper.Steps))
		} else {
			got = append(got, e.Role+":"+e.Text)
		}
	}
	want := []string{"user:" + bigWork, "model:claude-opus-5-5 · plan, design",
		"reader|haiku|Where is the stock used|ok|1", "builder|sonnet|Write the screen|fail|1", "assistant:One part is missing."}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("the chat:\n%s", strings.Join(got, "\n"))
	}

	board := getBoard(t, agent.store, "chat-board")
	for id, status := range map[string]string{"find-uses": "done", "write-screen": "blocked"} {
		if got := str(board.Elements[indexOf(board.Elements, id)], "status"); got != status {
			t.Errorf("box %s is %q, want %q", id, got, status)
		}
	}

	cf, _ := agent.load("chat-board")
	var steps []string
	for _, ev := range agent.store.Timeline("chat-board", cf.Display) {
		if strings.HasPrefix(ev.Title, "Builder") && ev.Helper != "write-screen" {
			t.Errorf("%q does not say its part: %q", ev.Title, ev.Helper)
		}
		if ev.Step > 0 {
			steps = append(steps, ev.Title+" "+strings.Join(ev.IDs, ","))
		}
	}
	if all := strings.Join(steps, "\n"); !strings.Contains(all, "Reader · searched the code: stock find-uses") || !strings.Contains(all, "Builder · ▶ go test ./... write-screen") {
		t.Errorf("the timeline does not say whose step it is:\n%s", all)
	}
}

func TestHelpersOnlyForBigWork(t *testing.T) {
	_, log := helperRunTest(t, "kutuyu sağa taşı")
	if args, _ := os.ReadFile(log); strings.Contains(string(args), "--agents") {
		t.Error("small work got helpers")
	}

	agent, log := helperRunTest(t, bigWork)
	args, _ := os.ReadFile(log)
	flags := strings.Split(string(args), "\n")
	file := func(flag string) string {
		for i, f := range flags {
			if f == flag {
				data, err := os.ReadFile(flags[i+1])
				if err != nil {
					t.Fatal(err)
				}
				return string(data)
			}
		}
		t.Fatalf("no %s:\n%s", flag, args)
		return ""
	}
	var agents map[string]struct {
		Model    string   `json:"model"`
		Tools    []string `json:"tools"`
		MaxTurns int      `json:"maxTurns"`
	}
	if err := json.Unmarshal([]byte(file("--agents")), &agents); err != nil || len(agents) != 3 {
		t.Fatalf("agents: %v %+v", err, agents)
	}
	for name, a := range agents {
		if a.MaxTurns == 0 || len(a.Tools) == 0 {
			t.Errorf("%s has no limit: %+v", name, a)
		}
		all := " " + strings.Join(a.Tools, " ") + " "
		if strings.Contains(all, " Agent ") || strings.Contains(all, "*") {
			t.Errorf("%s may start helpers: %s", name, all)
		}
		if name == "reader" && (strings.Contains(all, "Bash") || strings.Contains(all, "Edit") || strings.Contains(all, "Write") || strings.Contains(all, "apply_ops") || strings.Contains(all, "draw_")) {
			t.Errorf("the reader can change things: %s", all)
		}
	}
	if s := file("--settings"); !strings.Contains(s, `"ask":["Agent"]`) {
		t.Errorf("starting a helper does not go through the app: %s", s)
	}
	if s := file("--append-system-prompt-file"); !strings.Contains(s, "ask_approval") || !strings.Contains(s, "builder") {
		t.Error("Claude is not told how to share the work out")
	}

	off := defaultTuning()
	off.NoHelpers = true
	setTuning(off)
	t.Cleanup(func() { setTuning(defaultTuning()) })
	if err := agent.Send("chat-board", bigWork, "", nil); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, agent, "chat-board")
	if args, _ := os.ReadFile(log); strings.Contains(string(args), "--agents") {
		t.Error("switched off, but there are helpers")
	}
}

func TestOldClaudeCodeGetsNoHelpers(t *testing.T) {
	for v, want := range map[string]bool{"2.1.354 (Claude Code)": true, "2.1.281 (Claude Code)": true, "2.1.280 (Claude Code)": false, "2.2.0": true, "1.9.999": false, "": false} {
		if knowsHelpers(v) != want {
			t.Errorf("%q: %v", v, !want)
		}
	}
}

// No helper starts before the user said yes: to the plan on the board, or to this helper on a card.
func TestHelperNeedsAYes(t *testing.T) {
	agent, _ := cliTestAgent(t)
	r := &helperRun{}
	agent.mu.Lock()
	agent.helpers["chat-board"] = r
	agent.mu.Unlock()
	start := func(kind string) (string, *Permission) {
		in, _ := json.Marshal(map[string]string{"subagent_type": kind, "description": "write-screen: Write the screen"})
		out := make(chan string, 1)
		go func() { out <- agent.askHelper(t.Context(), "chat-board", in) }()
		for range 100 {
			if p := permissions.list("chat-board"); len(p) > 0 {
				_ = agent.AnswerPermission("chat-board", p[0].ID, false, false)
				return <-out, p[0]
			}
			select {
			case s := <-out:
				return s, nil
			case <-time.After(10 * time.Millisecond):
			}
		}
		t.Fatal("neither an answer nor a card")
		return "", nil
	}
	if no, card := start("builder"); no == "" || card == nil || !strings.Contains(card.Detail, "Write the screen") {
		t.Errorf("without a yes: %q, card %+v", no, card)
	}
	if no, card := start("general-purpose"); card != nil || !strings.Contains(no, "reader, builder or drawer") {
		t.Errorf("a helper without limits: %q, card %+v", no, card)
	}
	r.approved = true
	if no, card := start("builder"); no != "" || card != nil {
		t.Errorf("after the plan was approved: %q, card %+v", no, card)
	}
}

func TestPlanOnTheBoardApprovesHelpers(t *testing.T) {
	r := &helperRun{}
	r.heard("ask_approval", "no answer yet (the card is on the user's screen): do not start on code before approval")
	if r.approved {
		t.Error("no answer is not a yes")
	}
	r.heard("ask_approval", approvedText)
	if !r.approved {
		t.Error("the yes to the plan is not enough")
	}
}

func TestGoAheadKeepsTheHelpers(t *testing.T) {
	agent, log := helperRunTest(t, bigWork)
	openGate("chat-board", "Shall I start?", nil, nil)
	t.Cleanup(func() { gates.Lock(); delete(gates.m, "chat-board"); gates.Unlock() })
	if err := agent.Send("chat-board", "evet başla", "", nil); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, agent, "chat-board")
	if args, _ := os.ReadFile(log); !strings.Contains(string(args), "--agents") || !strings.Contains(string(args), opusModel) {
		t.Error("a short yes to the waiting plan went to a small model without helpers")
	}
}

func TestPermissionSaysWhichHelper(t *testing.T) {
	agent, _ := cliTestAgent(t)
	agent.mu.Lock()
	agent.helpers["chat-board"] = &helperRun{by: map[string]*helper{"u2": {Kind: "builder", Task: "Write the screen"}}}
	agent.mu.Unlock()
	done := make(chan bool)
	go func() {
		done <- agent.askPermission(t.Context(), "chat-board", "Bash", "u2", json.RawMessage(`{"command":"go test ./..."}`))
	}()
	for range 200 {
		if p := permissions.list("chat-board"); len(p) > 0 {
			if p[0].Helper != "Builder · Write the screen" {
				t.Errorf("helper: %q", p[0].Helper)
			}
			_ = agent.AnswerPermission("chat-board", p[0].ID, true, false)
			<-done
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("no card")
}
