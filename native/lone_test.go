package main

import (
	"strings"
	"testing"

	"gioui.org/io/key"
)

// TestLeaving: a window with code that is not saved asks before it closes, and stays when Sketchback is closed.
func TestLeaving(t *testing.T) {
	w := projectWindow(t)
	asked, closed, answer := make(chan string, 4), make(chan bool, 4), make(chan bool)
	w.u.out.sure = func(_ uintptr, q string) bool { asked <- q; return <-answer }
	w.u.out.close = func(uintptr) { closed <- true }
	if !w.u.mayClose() {
		t.Fatal("nothing to save: the window closes")
	}
	w.u.openFile("src/main.go", [2]int{})
	w.soon("the file", func() bool { a := w.u.area.active; return a != nil && a.sheet != nil && a.note == "" })
	w.push("pane:edit")
	w.letters("x")
	if !w.u.area.active.dirty() {
		t.Fatal("nothing was typed")
	}
	if w.u.mayClose() || w.u.mayClose() {
		t.Fatal("closed over unsaved code")
	}
	if q := <-asked; !strings.Contains(q, "main.go") {
		t.Error("the question does not name the file: ", q)
	}
	answer <- false
	w.soon("the answer", func() bool { return !w.u.asksLeave })
	if len(asked) > 0 || len(closed) > 0 {
		t.Fatal("asked twice, or closed after a no")
	}
	w.u.happened(serverEvent{Type: "quit"})
	if len(closed) > 0 || !strings.Contains(w.u.toast, "main.go") {
		t.Fatal("the window went with the server: ", w.u.toast)
	}
	w.u.mayClose()
	<-asked
	answer <- true
	<-closed
	if !w.u.mayClose() {
		t.Fatal("the answer was yes")
	}
	w.key(key.NameEscape, 0)
}

func TestLeavesWithTheServer(t *testing.T) {
	w, closed := window(t), make(chan bool, 1)
	w.u.out.close = func(uintptr) { closed <- true }
	w.u.happened(serverEvent{Type: "quit"})
	<-closed
}

func TestOneWindowForEachServer(t *testing.T) {
	const base = "http://localhost:59991" // no real one
	if !lonely(base) || lonely(base) {
		t.Error("the second window has to notice the first")
	}
	if !lonely("http://localhost:59992") {
		t.Error("a trial has its own window")
	}
}
