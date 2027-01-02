package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Fake Claude Code: with FAKE_CLAUDE the test binary runs itself as if it were claude (no real CLI or subscription needed).
func TestMain(m *testing.M) {
	if os.Getenv("FAKE_CLAUDE") == "1" {
		fakeClaude()
		return
	}
	os.Exit(m.Run())
}

func fakeClaude() {
	if len(os.Args) > 1 && os.Args[1] == "--version" {
		fmt.Println("2.1.354 (Claude Code)")
		return
	}
	prompt, _ := io.ReadAll(os.Stdin)
	_ = os.WriteFile(os.Getenv("FAKE_CLAUDE_LOG"), []byte(strings.Join(os.Args[1:], "\n")+"\n---\n"+string(prompt)), 0o600)
	if strings.Contains(string(prompt), "hata") {
		fmt.Println(`{"type":"result","subtype":"success","is_error":true,"result":"Invalid API key · Please run /login","session_id":"s1"}`)
		return
	}
	if os.Getenv("FAKE_CLAUDE_HELPERS") == "1" {
		fakeHelpers()
		return
	}
	lines := []string{
		`{"type":"system","subtype":"init","session_id":"s1","mcp_servers":[{"name":"sketchback","status":"connected"}]}`,
		`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"Bakı"}},"session_id":"s1"}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"Bakıyorum."}]},"session_id":"s1"}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"go test ./..."}}]},"session_id":"s1"}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"mcp__sketchback__draw_diagram","input":{"board":"b"}}]},"session_id":"s1"}`,
		`not json`,
		`{"type":"result","subtype":"success","is_error":false,"result":"tamam","num_turns":3,"total_cost_usd":0.1,"session_id":"s1"}`,
	}
	for _, l := range lines {
		fmt.Println(l)
	}
}

func cliTestAgent(t *testing.T) (*Agent, string) {
	t.Helper()
	store, brain := newTestBrain(t)
	if _, err := store.Create("demo", "chat-board", "Sohbet"); err != nil {
		t.Fatal(err)
	}
	agent := NewAgent(store.dir, store, store.hub, brain, nil)
	// A check that is still running would put the real Claude Code, or none, in the place of the fake one.
	cliInfo()
	exe, _ := os.Executable()
	cliState.mu.Lock()
	for cliState.checking {
		cliState.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
		cliState.mu.Lock()
	}
	cliState.info, cliState.at = CLIInfo{Found: true, Path: exe, LoggedIn: true, Checked: true}, time.Now().Add(time.Hour)
	cliState.mu.Unlock()
	t.Cleanup(func() {
		cliState.mu.Lock()
		cliState.at = time.Time{}
		cliState.mu.Unlock()
	})
	provider := providerCLI
	if err := agent.UpdateSettings(settingsIn{Provider: &provider}); err != nil {
		t.Fatal(err)
	}
	log := t.TempDir() + "/claude.log"
	t.Setenv("FAKE_CLAUDE", "1")
	t.Setenv("FAKE_CLAUDE_LOG", log)
	return agent, log
}

func waitIdle(t *testing.T, a *Agent, board string) {
	t.Helper()
	for range 200 {
		a.mu.Lock()
		busy := a.runs[board] != nil
		a.mu.Unlock()
		if !busy {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("chat did not finish")
}

func TestCLIChatRelaysStreamAndResumes(t *testing.T) {
	agent, log := cliTestAgent(t)
	if v := agent.Settings(); v.Provider != providerCLI || !v.Ready {
		t.Fatalf("settings: %+v", v)
	}
	if err := agent.Send("chat-board", "testleri çalıştır", "", nil); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, agent, "chat-board")
	cf, _ := agent.load("chat-board")
	var got []string
	for _, e := range cf.Display {
		got = append(got, e.Role+":"+e.Text)
	}
	// auto model (route.go): the chosen model is shown and passed on
	want := "user:testleri çalıştır|model:claude-sonnet-5-5 · drawing, corrections|assistant:Bakıyorum.|tool:Bash · go test ./...|tool:draw_diagram"
	if strings.Join(got, "|") != want || cf.CLISession != "s1" {
		t.Fatalf("display %q session %q", got, cf.CLISession)
	}
	first, _ := os.ReadFile(log)
	for _, part := range []string{"-p", "stream-json", "mcp-4321-chat-board.json", "--strict-mcp-config", "--permission-prompt-tool\n" + permissionPrompt, "mcp__sketchback__*", "--model\nclaude-sonnet-5-5", "[context", "Digest of the brain", "testleri çalıştır"} {
		if !strings.Contains(string(first), part) {
			t.Fatalf("first call lacks %q:\n%s", part, first)
		}
	}
	if strings.Contains(string(first), "--resume") {
		t.Fatal("first call should not resume")
	}

	if err := agent.Send("chat-board", "devam", "", nil); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, agent, "chat-board")
	second, _ := os.ReadFile(log)
	if !strings.Contains(string(second), "--resume\ns1") || strings.Contains(string(second), "Digest of the brain") {
		t.Fatalf("second call should resume without the brain brief:\n%s", second)
	}

	if err := agent.Send("chat-board", "hata ver", "", nil); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, agent, "chat-board")
	cf, _ = agent.load("chat-board")
	if last := cf.Display[len(cf.Display)-1]; last.Role != "error" || !strings.Contains(last.Text, "sign in") {
		t.Fatalf("login error not explained: %+v", last)
	}
}

func TestCLIMissingIsExplained(t *testing.T) {
	agent, _ := cliTestAgent(t)
	cliState.mu.Lock()
	cliState.info = CLIInfo{Checked: true}
	cliState.mu.Unlock()
	if v := agent.Settings(); v.Ready {
		t.Fatal("ready without Claude Code")
	}
	if err := agent.Send("chat-board", "merhaba", "", nil); err == nil || !strings.Contains(err.Error(), "install.ps1") {
		t.Fatalf("missing CLI: %v", err)
	}
}

func TestPermissionCardThroughMCP(t *testing.T) {
	agent, _ := cliTestAgent(t)
	srv := httptest.NewServer(newAppMCPHandler(agent))
	defer srv.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil)
	session, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: srv.URL + "?board=chat-board"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	// ask: Claude Code asks for permission; if card is not nil the card is waited for and answered, if nil it must pass without one.
	ask := func(tool string, input map[string]any, card func(p *Permission)) map[string]any {
		done := make(chan *mcp.CallToolResult, 1)
		go func() {
			res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: approveTool,
				Arguments: map[string]any{"tool_name": tool, "input": input, "tool_use_id": "x", "extra": 1}})
			if err != nil {
				t.Error(err)
			}
			done <- res
		}()
		if card != nil {
			var pending []*Permission
			for range 200 {
				if pending = permissions.list("chat-board"); len(pending) > 0 {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			if len(pending) != 1 {
				t.Fatalf("pending: %+v", pending)
			}
			if v, _ := agent.View("chat-board"); len(v.Permissions) != 1 {
				t.Fatal("permission not in the chat view (page reload)")
			}
			card(pending[0])
		}
		res := <-done
		var out map[string]any
		if err := json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	answer := func(allow, always bool) func(p *Permission) {
		return func(p *Permission) {
			if err := agent.AnswerPermission("chat-board", p.ID, allow, always); err != nil {
				t.Fatal(err)
			}
		}
	}
	rm := map[string]any{"command": "rm -rf build"}
	if out := ask("Bash", rm, func(p *Permission) {
		if p.Tool != "wants to run a command" || p.Detail != "rm -rf build" || p.Files {
			t.Fatalf("card: %+v", p)
		}
		answer(true, false)(p)
	}); out["behavior"] != "allow" || fmt.Sprint(out["updatedInput"]) != "map[command:rm -rf build]" {
		t.Fatalf("allow: %v", out)
	}
	if out := ask("Bash", rm, answer(false, false)); out["behavior"] != "deny" || out["message"] == "" {
		t.Fatalf("deny: %v", out)
	}

	// "Always allow files in this work": only files inside the project, only while the work goes on; a command is still asked.
	root := t.TempDir()
	agent.store.SetProjectRoot("demo", root)
	agent.mu.Lock()
	agent.runs["chat-board"] = func() {}
	agent.mu.Unlock()
	in := map[string]any{"file_path": filepath.Join(root, "sub", "a.go")}
	if out := ask("Edit", in, func(p *Permission) {
		if p.Tool != "wants to edit a file" || p.Detail != filepath.Join("sub", "a.go") && p.Detail != "sub/a.go" || !p.Files {
			t.Fatalf("file card: %+v", p)
		}
		answer(true, true)(p)
	}); out["behavior"] != "allow" {
		t.Fatalf("%v", out)
	}
	if out := ask("Write", map[string]any{"file_path": filepath.Join(root, "b.go")}, nil); out["behavior"] != "allow" {
		t.Fatalf("second file in the same job should pass without a card: %v", out)
	}
	if out := ask("Write", map[string]any{"file_path": filepath.Join(filepath.Dir(root), "outside.go")}, func(p *Permission) {
		if p.Files {
			t.Fatalf("file outside the project offered 'always': %+v", p)
		}
		answer(false, false)(p)
	}); out["behavior"] != "deny" {
		t.Fatalf("%v", out)
	}
	if out := ask("Bash", rm, answer(false, false)); out["behavior"] != "deny" {
		t.Fatalf("commands must still ask: %v", out)
	}
	agent.mu.Lock()
	delete(agent.runs, "chat-board")
	delete(agent.files, "chat-board") // dropped when the work ends (end of Send)
	agent.mu.Unlock()
	if out := ask("Write", map[string]any{"file_path": filepath.Join(root, "c.go")}, answer(false, false)); out["behavior"] != "deny" {
		t.Fatalf("'always' outlived the job: %v", out)
	}
	if len(permissions.list("chat-board")) != 0 {
		t.Fatal("answered permission still pending")
	}
	if err := agent.AnswerPermission("chat-board", "perm-none", true, false); err == nil {
		t.Fatal("unknown permission accepted")
	}
}

func TestToolDetail(t *testing.T) {
	for _, c := range []struct{ tool, input, want string }{
		{"Edit", `{"file_path":"C:/x/main.go","old_string":"a"}`, "C:/x/main.go"},
		{"Bash", `{"command":"go   test\n ./..."}`, "go test ./..."},
		{"mcp__sketchback__apply_ops", `{"board":"b"}`, ""},
		{"Strange", `{"a":1}`, `{"a":1}`},
		{"ToolSearch", `{"query":"select:mcp__sketchback__apply_ops"}`, ""},
	} {
		if got := toolDetail(c.tool, json.RawMessage(c.input), 80, ""); got != c.want {
			t.Errorf("%s: %q", c.tool, got)
		}
	}
	dir := `C:\Users\me\Temp\units`
	for in, want := range map[string]string{
		`{"file_path":"C:\\Users\\me\\Temp\\units\\convert.go"}`:                               "convert.go",
		`{"file_path":"c:/users/me/temp/units/sub/x.go"}`:                                      "sub/x.go",
		`{"command":"Set-Location \"C:\\Users\\me\\Temp\\units\"; gofmt -l .; go test ./..."}`: "gofmt -l .; go test ./...",
		`{"command":"cd C:/Users/me/Temp/units && go run . 1 ft m"}`:                           "go run . 1 ft m",
		`{"command":"type C:\\Users\\me\\Temp\\other\\x.txt"}`:                                 `type C:\Users\me\Temp\other\x.txt`,
		`{"file_path":"D:/very/long/` + strings.Repeat("dir/", 30) + `name.go"}`:               "…dir/dir/name.go",
	} {
		got := toolDetail("Edit", json.RawMessage(in), 16, dir)
		if strings.HasPrefix(in, `{"command`) {
			got = toolDetail("Bash", json.RawMessage(in), 80, dir)
		}
		if got != want {
			t.Errorf("%s → %q, want %q", in, got, want)
		}
	}
	if toolShort("mcp__sketchback__draw_chart") != "draw_chart" || toolShort("Read") != "Read" {
		t.Fatal("toolShort")
	}
}

func TestTrNum(t *testing.T) {
	for n, want := range map[int64]string{0: "0", 999: "999", 1000: "1,000", 1234567: "1,234,567", -12345: "-12,345"} {
		if got := trNum(n); got != want {
			t.Errorf("%d: %s", n, got)
		}
	}
	if toolLabel("Bash · go test") != "ran a command: go test" || toolLabel("apply_ops") != "drew" || toolLabel("Unknown") != "Unknown" {
		t.Fatal("toolLabel")
	}
}
