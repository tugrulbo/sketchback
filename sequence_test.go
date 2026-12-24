package main

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
)

func drawnSequence(t *testing.T, in sequenceIn, existing []Element) []Element {
	t.Helper()
	ops, _, _, err := buildSequence(in, existing)
	if err != nil {
		t.Fatal(err)
	}
	var els []Element
	for _, op := range ops {
		if op["op"] != "put" {
			continue
		}
		e := op["element"].(Element)
		if err := fixElement(e, "claude"); err != nil {
			t.Fatal(err)
		}
		els = append(els, e)
	}
	routeArrows(els)
	return els
}

// In random diagrams: messages are horizontal and go down in time order, texts fit between the two lines, notes and
// frames are nested or apart, nothing reaches below the lifelines.
func TestSequenceLayout(t *testing.T) {
	for seed := range uint64(300) {
		r := rand.New(rand.NewPCG(seed, 7))
		n := 1 + r.IntN(6)
		in := sequenceIn{ID: "s"}
		for i := range n {
			in.Participants = append(in.Participants, seqPart{ID: fmt.Sprint("p", i), Label: strings.Repeat("ab ", 1+r.IntN(5))})
		}
		id := func() string { return fmt.Sprint("p", r.IntN(n)) }
		depth := 0
		for range 4 + r.IntN(20) {
			s := seqStep{From: id(), To: id(), Label: strings.TrimSpace(strings.Repeat("mesaj ", r.IntN(7))), Reply: r.IntN(3) == 0}
			switch k := r.IntN(12); {
			case k == 0:
				s = seqStep{Kind: "note", From: id(), Label: "kısa bir not"}
				if r.IntN(2) == 0 {
					s.To = id()
				}
			case k == 1:
				s = seqStep{Kind: seqFrames[r.IntN(4)], Label: "koşul"}
				depth++
			case k == 2 && depth > 0:
				s = seqStep{Kind: "else", Label: "yoksa"}
			case k == 3 && depth > 0:
				s = seqStep{Kind: "end"}
				depth--
			}
			in.Steps = append(in.Steps, s)
		}
		els := drawnSequence(t, in, nil)
		byID := map[string]Element{}
		var frames, notes []shape
		for _, e := range els {
			byID[str(e, "id")] = e
			s, _ := shapeOf(e)
			if i := str(e, "id"); strings.HasPrefix(i, "s-frame-") && strings.Count(i, "-") == 2 {
				frames = append(frames, s)
			} else if strings.HasPrefix(i, "s-note-") {
				notes = append(notes, s)
			}
		}
		lastY := 0.0
		for _, e := range els {
			if str(e, "type") != "arrow" {
				continue
			}
			a, b := byID[str(e, "from")], byID[str(e, "to")]
			sa, _ := shapeOf(a)
			sb, _ := shapeOf(b)
			pts := absPoints(e)
			if pts[0][1] <= lastY || pts[0][1] < sa.y+lifeHead(a) || pts[len(pts)-1][1] > sa.y+sa.h {
				t.Fatalf("seed %d: %s is not in time order or not on the line", seed, str(e, "id"))
			}
			lastY = pts[0][1]
			tw, _ := textSize(str(e, "label"), seqFont)
			if str(a, "id") == str(b, "id") {
				if len(pts) != 4 {
					t.Fatalf("seed %d: a message to itself must have 4 points: %v", seed, pts)
				}
				continue
			}
			if len(pts) != 2 || pts[0][1] != pts[1][1] {
				t.Fatalf("seed %d: %s is not horizontal: %v", seed, str(e, "id"), pts)
			}
			if d := sa.cx() - sb.cx(); tw+60 > max(d, -d) {
				t.Fatalf("seed %d: the text of %s (%.0f) does not fit its space (%.0f)", seed, str(e, "id"), tw, d)
			}
		}
		for i, a := range frames {
			for _, b := range append(frames[i+1:len(frames):len(frames)], notes...) {
				ix := min(a.x+a.w, b.x+b.w) - max(a.x, b.x)
				iy := min(a.y+a.h, b.y+b.h) - max(a.y, b.y)
				if ix > 0 && iy > 0 && !encloses(a, b) && !encloses(b, a) {
					t.Fatalf("seed %d: frame %+v crosses %+v", seed, a, b)
				}
			}
		}
		// drawing the same input again must not move anything
		for i, e := range drawnSequence(t, in, els) {
			if num(e, "x", 0) != num(els[i], "x", 0) || num(e, "y", 0) != num(els[i], "y", 0) {
				t.Fatalf("seed %d: %s moved when drawn again", seed, str(e, "id"))
			}
		}
	}
}

// When a participant moves sideways its messages follow at the same height; the second answer of a branch makes the bar longer.
func TestSequenceFollows(t *testing.T) {
	in := sequenceIn{Participants: []seqPart{{ID: "web", Label: "Web"}, {ID: "api", Label: "API"}}, Steps: []seqStep{
		{From: "web", To: "api", Label: "GET /me"}, {Kind: "alt", Label: "oturum var"}, {From: "api", To: "web", Label: "200", Reply: true},
		{Kind: "else", Label: "yok"}, {From: "api", To: "web", Label: "401", Reply: true}, {Kind: "end"}}}
	els := drawnSequence(t, in, nil)
	api, msg := els[indexOf(els, "api")], indexOf(els, "sequence-msg-1")
	y := num(els[msg], "y", 0)
	if bars := api["bars"].([]any); len(bars) != 1 || bars[0].([]any)[1].(float64)+num(api, "y", 0) != num(els[indexOf(els, "sequence-msg-3")], "y", 0) {
		t.Fatalf("the activity bar must reach the second answer: %v", bars)
	}
	api["x"] = num(api, "x", 0) + 200
	routeArrows(els)
	s, _ := shapeOf(api)
	if pts := absPoints(els[msg]); num(els[msg], "y", 0) != y || pts[1][0] != round1(s.cx()-arrowGap-0.5) {
		t.Fatalf("the message did not follow the participant: %v", pts)
	}
	if line := elementLine(els[msg]); !strings.Contains(line, "web->api \"GET /me\"") || !strings.Contains(line, fmt.Sprintf(" y%.0f", y)) {
		t.Fatal("the list does not have the time of the message: " + line)
	}
	in.Steps = []seqStep{{Kind: "end"}}
	if _, _, _, err := buildSequence(in, nil); err == nil {
		t.Fatal("a frame that was not opened cannot be closed")
	}
}
