package main

// Saving pictures: get_board sends the picture only when it is needed.
// Boxes, arrows and text drawn by Claude are complete in the list; the picture is for understanding what the user drew by hand
// (pen, rough shapes). For every "viewer" (an MCP session = a Claude Code
// conversation, or the chat of a board) the rev at which the last picture was given is kept for each board;
// if the user changed nothing since then the picture is not sent again.

import (
	"context"
	"strings"
	"sync"
)

type viewerKey struct{}

func withViewer(ctx context.Context, viewer string) context.Context {
	return context.WithValue(ctx, viewerKey{}, viewer)
}

func viewerOf(ctx context.Context) string {
	if v, ok := ctx.Value(viewerKey{}).(string); ok && v != "" {
		return v
	}
	return "unknown"
}

type seenTracker struct {
	mu sync.Mutex
	m  map[string]int64 // viewer + "\x00" + board → rev of the last picture
}

var seen = &seenTracker{m: map[string]int64{}}

func (t *seenTracker) get(viewer, board string) (int64, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	rev, ok := t.m[viewer+"\x00"+board]
	return rev, ok
}

func (t *seenTracker) set(viewer, board string, rev int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.m[viewer+"\x00"+board] = rev
}

// forget deletes all records of a viewer (new chat, closed MCP session).
func (t *seenTracker) forget(viewer string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for k := range t.m {
		if strings.HasPrefix(k, viewer+"\x00") {
			delete(t.m, k)
		}
	}
}

// needsEyes: is there an element that is hard to understand from JSON and has to be looked at?
// Pen drawings, pictures and shapes the user placed by hand yes; notes and Claude's structured elements no.
func needsEyes(els []Element) bool {
	for _, e := range els {
		t := str(e, "type")
		if t == "pen" || str(e, "src") != "" { // the user may have put a picture into a place Claude made for one
			return true
		}
		if str(e, "author") != "claude" && t != "comment" && t != "text" {
			return true
		}
	}
	return false
}

func measuredText(e Element) Element {
	c := compactElement(e)
	delete(c, "w")
	delete(c, "h")
	if _, ok := c["fontSize"]; !ok { // defaults of normalize in the window
		c["fontSize"] = map[string]float64{"text": 24, "comment": 16}[str(e, "type")]
	}
	return c
}

// onlyMeasured: do the operations from the window only write back text/note sizes (w, h)?
// The window measures every text of Claude and sends its size by itself; that is not an edit of the user.
func onlyMeasured(old []Element, ops []Op) bool {
	for _, op := range ops {
		el, ok := op["element"].(Element)
		if !ok || !isNote(str(el, "type")) {
			return false
		}
		i := indexOf(old, str(el, "id"))
		if i < 0 || string(marshalElement(measuredText(old[i]))) != string(marshalElement(measuredText(el))) {
			return false
		}
	}
	return true
}
