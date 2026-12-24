package main

import (
	"strings"
	"testing"
)

func TestTell(t *testing.T) {
	store, _ := newTestBrain(t)
	board := drawnBoard(t, store, "akış")
	before, _ := store.Get(board)

	out, err := tell(store, store.hub, tellIn{Board: board, Title: "Akış", Steps: []tellStep{
		{Text: "Genel   bakış."},
		{Elements: []string{"a", "ghost"}, Text: "Bu kutu başlangıç."},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Text, "2 steps") || !strings.Contains(out.Text, "ghost") {
		t.Fatal(out.Text)
	}
	v, _ := store.Get(board)
	if v.Rev != before.Rev {
		t.Fatal("a walkthrough must not change the elements or raise rev")
	}
	if v.Tour == nil || v.Tour.Steps[0].Text != "Genel bakış." || strings.Join(v.Tour.Steps[1].Elements, ",") != "a" {
		t.Fatalf("%+v", v.Tour)
	}

	// written to the file and read back the same
	b := &Board{Title: v.Title, Elements: v.Elements, Tour: v.Tour}
	f, err := parseBoard([]byte(formatBoard(b)))
	if err != nil {
		t.Fatal(err)
	}
	if f.Tour == nil || f.Tour.Title != "Akış" || len(f.Tour.Steps) != 2 || !f.Tour.At.Equal(v.Tour.At) {
		t.Fatalf("%+v", f.Tour)
	}

	// a deleted element is named in get_board
	var sb strings.Builder
	v.Elements = nil
	tourLine(&sb, v)
	if !strings.Contains(sb.String(), "steps whose elements were deleted: 2") {
		t.Fatal(sb.String())
	}

	long := strings.Repeat("ç", maxTourText+1)
	if _, err := tell(store, store.hub, tellIn{Board: board, Steps: []tellStep{{Text: long}}}); err == nil {
		t.Fatal("a long text must be refused")
	}
	if _, err := tell(store, store.hub, tellIn{Board: board, Steps: make([]tellStep, maxTourSteps+1)}); err == nil {
		t.Fatal("too many steps must be refused")
	}
	if _, err := tell(store, store.hub, tellIn{Board: board, Steps: []tellStep{{Text: "  "}}}); err == nil {
		t.Fatal("an empty text must be refused")
	}
	if _, err := tell(store, store.hub, tellIn{Board: board}); err != nil {
		t.Fatal(err)
	}
	if v, _ := store.Get(board); v.Tour != nil {
		t.Fatal("an empty list must delete the walkthrough")
	}
}
