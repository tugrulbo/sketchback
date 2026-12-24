package main

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

func caretAt(s *script, l, c int) { s.goTo(place{l, c}, false) }

func TestSourceTyping(t *testing.T) {
	s := newScript([]string{"func a() {", "\treturn 1", "}"})
	want := func(what, text string, caret place) {
		t.Helper()
		if got := s.text(); got != text || s.caret != caret {
			t.Errorf("%s: %q at %v, want %q at %v", what, got, s.caret, text, caret)
		}
	}
	caretAt(&s, 1, 9)
	s.breakLine()
	for _, r := range "şu x" {
		s.replace(string(r), true)
	}
	want("typed", "func a() {\n\treturn 1\n\tşu x\n}", place{2, 5})
	s.travel(true)
	want("undo takes back a word", "func a() {\n\treturn 1\n\tşu \n}", place{2, 4})
	s.travel(true)
	s.travel(true)
	want("all undone", "func a() {\n\treturn 1\n}", place{1, 9})
	s.travel(false)
	s.travel(false)
	want("redone", "func a() {\n\treturn 1\n\tşu \n}", place{2, 4})
	s.goTo(place{0, 5}, false)
	s.goTo(place{2, 3}, true)
	s.replace("b", true)
	want("over a selection", "func b \n}", place{0, 6})
	s.travel(true)
	if s.selected() != "a() {\n\treturn 1\n\tşu" {
		t.Errorf("undo must select what came back: %q", s.selected())
	}
	s.indent(false)
	want("indented", "\tfunc a() {\n\t\treturn 1\n\t\tşu \n}", place{2, 5})
	s.indent(true)
	s.indent(true)
	want("back out", "func a() {\nreturn 1\nşu \n}", place{2, 3})
	caretAt(&s, 0, 6)
	s.erase(-1, true)
	want("a word erased", "func () {\nreturn 1\nşu \n}", place{0, 5})
	caretAt(&s, 1, 0)
	s.erase(-1, false)
	want("lines joined", "func () {return 1\nşu \n}", place{0, 9})
	a, b := s.wordAt(place{0, 11})
	if s.between(a, b) != "return" {
		t.Errorf("double click takes %q", s.between(a, b))
	}
	s.goTo(place{0, 0}, false)
	s.replace("x\r\ny", false)
	want("pasted", "x\nyfunc () {return 1\nşu \n}", place{1, 1})
}

// Any edits undone one by one lead back to the start, and redone to the end.
func TestSourceUndoAll(t *testing.T) {
	for seed := range 200 {
		r := rand.New(rand.NewPCG(uint64(seed), 1))
		s := newScript([]string{"ab c", "", "\tğü ◆x", "son"})
		spot := func() place { return s.clamp(place{r.IntN(len(s.lines)), r.IntN(8)}) }
		first := s.text()
		for range 30 {
			s.goTo(spot(), false)
			s.goTo(spot(), r.IntN(2) == 0)
			switch r.IntN(6) {
			case 0:
				s.breakLine()
			case 1:
				s.erase(1-2*r.IntN(2), r.IntN(2) == 0)
			case 2:
				s.indent(r.IntN(2) == 0)
			default:
				s.replace([]string{"x", "ş", " ", "a\nb"}[r.IntN(4)], true)
			}
			if p := s.clamp(s.caret); p != s.caret {
				t.Fatalf("caret %v is outside the text", s.caret)
			}
			if q := s.placeAt(s.offset(s.caret)); q != s.caret {
				t.Fatalf("%v is letter %d, which is %v", s.caret, s.offset(s.caret), q)
			}
		}
		last := s.text()
		for len(s.undo) > 0 {
			s.travel(true)
		}
		if s.text() != first {
			t.Fatalf("seed %d: undone %q", seed, s.text())
		}
		for len(s.redo) > 0 {
			s.travel(false)
		}
		if s.text() != last {
			t.Fatalf("seed %d: redone %q, was %q", seed, s.text(), last)
		}
	}
}

func TestRows(t *testing.T) {
	mono := func(r rune) bool { return r != '✎' }
	if cs := cells("a\tb✎c", mono); !slices.Equal(cs, []int{0, 1, 4, 5, 7, 8}) {
		t.Errorf("cells: %v", cs)
	}
	if cells("plain text", mono) != nil {
		t.Error("plain text needs no table")
	}
	l := "one two three fourfourfour"
	cuts := append(append([]int{0}, broken(l, nil, 10)...), len(l))
	var parts []string
	for i := range cuts[1:] {
		parts = append(parts, l[cuts[i]:cuts[i+1]])
	}
	if got := strings.Join(parts, "|"); got != "one two |three |fourfour|four" {
		t.Error("broken: ", got)
	}
	if n := broken("✎✎✎✎", cells("✎✎✎✎", mono), 1); len(n) != 3 {
		t.Errorf("a letter wider than the window: %v", n)
	}
}

func TestColours(t *testing.T) {
	show := func(l string, hash bool) string {
		rs, out := []rune(l), ""
		for _, c := range colours(l, hash) {
			out += string(c.class) + ":" + string(rs[c.from:c.to]) + " "
		}
		return out
	}
	for _, c := range []struct {
		line string
		hash bool
		want string
	}{{`	çağ := foo("ş // x", 12) // not`, false, `f:foo s:"ş // x" n:12 c:// not `}, {`if x: # why`, true, `k:if c:# why `}} {
		if got := show(c.line, c.hash); got != c.want {
			t.Errorf("%q: %q, want %q", c.line, got, c.want)
		}
	}
}
