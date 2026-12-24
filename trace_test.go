package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// trace: from a function in the browser (imported wrapper, helper that builds the path from a parameter) to the HTTP route, the handler, and from there to
// a method found by the name of its receiver type; Claude API → Claude → closure of a tool; without a path the callers of the target.
func TestTrace(t *testing.T) {
	store, dir := codeRepo(t)
	os.WriteFile(filepath.Join(dir, "agent.go"), []byte(`package main

import anthropic "github.com/anthropics/anthropic-sdk-go"

type Agent struct{}

func (a *API) ask(w any, r any) { ag := &Agent{}; ag.send() }
func (g *Agent) send()           { run := g.run; run() }
func (g *Agent) run()            { anthropic.NewClient() }

func tools(a *API) {
	defTool("buy_item", "satın al", func(ctx any, in any) { a.buy(nil, nil) })
}
`), 0o644)
	cases := []struct {
		from, to string
		want     []string // steps it must pass in this order
	}{
		{"web/js/app.js", "DB.query", []string{"start", "buy", "POST /api/items/{id}/buy", "API.buy", "DB.query"}},
		{"API.ask", "DB.query", []string{"API.ask", "Agent.send", "Agent.run", "Claude", "buy_item tool", "API.buy", "DB.query"}},
		{"tool:buy_item", "DB.query", []string{"buy_item tool", "API.buy", "DB.query"}},
	}
	for _, c := range cases {
		res, err := store.Trace(traceIn{Board: "shop", From: c.from, To: c.to})
		text, seq, code := res.Text, res.seq, res.code
		if err != nil || seq == nil {
			t.Fatalf("%s → %s: %v\n%s", c.from, c.to, err, text)
		}
		at := 0
		for _, w := range c.want {
			i := strings.Index(text[at:], w)
			if i < 0 {
				t.Fatalf("%s → %s: %q missing (or out of order) in\n%s", c.from, c.to, w, text)
			}
			at += i + len(w)
		}
		if len(code) == 0 || len(seq.Participants) < 2 {
			t.Fatalf("participants %+v code %v", seq.Participants, code)
		}
	}
	// no path the other way: it names the callers of the target
	res, err := store.Trace(traceIn{Board: "shop", From: "DB.query", To: "start"})
	text, seq := res.Text, res.seq
	if err != nil || seq != nil || !strings.Contains(text, "no call path was found") {
		t.Fatalf("reverse: %v %v\n%s", err, seq, text)
	}
	if _, err := store.Trace(traceIn{Board: "shop", From: "nothing", To: "DB.query"}); err == nil {
		t.Fatal("unknown name must fail")
	}
	// drawing: the participants are tied to their files
	out, err := traceTool(store, traceIn{Board: "shop", From: "web/js/app.js", To: "DB.query"})
	if err != nil {
		t.Fatal(err)
	}
	v, _ := store.Get("shop")
	linked := 0
	for _, e := range v.Elements {
		if str(e, "shape") == "lifeline" && e["code"] != nil {
			linked++
		}
	}
	if linked < 3 || !strings.Contains(out.Text, "drawn") {
		t.Fatalf("linked %d\n%s", linked, out.Text)
	}
}
