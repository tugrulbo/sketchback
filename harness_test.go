package main

import (
	"context"
	"strings"
	"testing"
)

// Claude Code cuts after 4096 characters: instructions over the limit get lost silently.
func TestNothingIsCutOff(t *testing.T) {
	store, brain := newTestBrain(t)
	if n := runes(instructions); n > claudeCodeLimit {
		t.Fatalf("instructions: %d characters, Claude Code reads %d", n, claudeCodeLimit)
	}
	for _, tool := range boardTools(store, store.hub, brain) {
		if n := runes(tool.Desc); n > claudeCodeLimit {
			t.Errorf("%s: %d characters", tool.Name, n)
		}
		if tool.Name == "apply_ops" {
			for _, must := range []string{"fromRow", "lifeline", "- comment:", "#eebefa", "- dim:"} {
				if !strings.Contains(tool.Desc, must) {
					t.Errorf("element guide lost %q", must)
				}
			}
		}
	}
}

func TestHarnessCounts(t *testing.T) {
	store, brain := newTestBrain(t)
	board := drawnBoard(t, store, "ölçüm")
	h := &harnessBook{sessions: map[string]*harnessSession{}}
	was := harness
	harness = h
	defer func() { harness = was }()
	tools := map[string]toolDef{}
	for _, d := range boardTools(store, store.hub, brain) {
		tools[d.Name] = d
	}
	run := func(viewer, tool, in string) {
		_, _ = tools[tool].Run(withViewer(context.Background(), viewer), []byte(strings.ReplaceAll(in, "$", board)))
	}
	draw := `{"board":"$","ops":[{"op":"put","element":{"id":"b","type":"rect","x":900,"y":900,"w":200,"h":80,"label":"B"}}]}`
	run("good", "get_brain", `{}`)
	run("good", "apply_ops", draw)
	v, err := store.Get(board)
	if err != nil {
		t.Fatal(err)
	}
	run("good", "map_board", `{"board":"$","summary":"x","source_version":"`+v.DrawingVersion+`"}`)
	run("bad", "apply_ops", draw)
	run("bad", "get_board", `{"board":"$","image":false}`)
	run("bad", "apply_ops", `{"board":"$","ops":[{"op":"update","id":"none","props":{}}]}`)
	d := h.view(nil, brain).Days[0]
	if d.Sessions != 2 || d.Drew != 2 || d.BrainFirst != 1 || d.Mapped != 1 || d.Wasted != 1 {
		t.Fatalf("%+v", d)
	}
	if a := d.Tools["apply_ops"]; a.Calls != 3 || a.Failed != 1 {
		t.Fatalf("%+v", a)
	}
}
