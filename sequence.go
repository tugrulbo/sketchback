package main

// Sequence diagram: Claude gives the participants and the steps (message, note, loop / alt / opt / par frame) in order, the server does
// the layout. A participant is one element (shape:lifeline: name box + lifeline + activity bars), a message is an arrow tied to it:
// when the user moves a participant sideways its messages follow.

import (
	"fmt"
	"math"
	"slices"
	"strings"
)

type seqPart struct {
	ID    string `json:"id" jsonschema:"participant id (English, short; e.g. api)"`
	Label string `json:"label" jsonschema:"text in the name box"`
	Color string `json:"color,omitempty" jsonschema:"blue (default) | green | red | orange | purple | gray | yellow"`
}

type seqStep struct {
	Kind  string `json:"kind,omitempty" jsonschema:"message (default) | note | loop | alt | opt | par (opens a frame) | else (new part in alt / par) | end (closes the frame)"`
	From  string `json:"from,omitempty" jsonschema:"message: sender; note: participant it is put on"`
	To    string `json:"to,omitempty" jsonschema:"message: receiver (same as from: a message to itself); note: if given it reaches from from to here"`
	Label string `json:"label,omitempty" jsonschema:"text of the message or note; for a frame the condition (e.g. in stock)"`
	Reply bool   `json:"reply,omitempty" jsonschema:"answer message (dashed arrow); ends the activity of the sender"`
}

type sequenceIn struct {
	Board        string    `json:"board" jsonschema:"board id"`
	ID           string    `json:"id,omitempty" jsonschema:"id of the diagram (default: sequence). Calling again with the same id updates it"`
	Participants []seqPart `json:"participants" jsonschema:"participants, from left to right"`
	Steps        []seqStep `json:"steps" jsonschema:"steps, in time order"`
	X            *float64  `json:"x,omitempty" jsonschema:"top left corner x (left out: its old place on an update, else right of the existing drawing)"`
	Y            *float64  `json:"y,omitempty" jsonschema:"top left corner y"`
	Style        string    `json:"style,omitempty" jsonschema:"sketch (default, hand-drawn) | clean (straight lines)"`
}

const (
	seqFont    = 16.0 // message text (default of arrows)
	seqHead    = 18.0 // text of the name box
	seqFrame   = 15.0 // text of the frame label
	seqGap     = 40.0 // between two name boxes side by side
	seqPad     = 34.0 // how far a frame reaches beyond the outermost lifeline
	seqNest    = 12.0 // between nested frames
	seqTag     = 26.0 // height of the frame label
	seqSelfOut = loopOut + arrowGap + 10
)

var seqFrames = []string{"loop", "alt", "opt", "par"}

type seqFrameBox struct {
	kind, label string
	top, bottom float64
	lo, hi      float64 // horizontal limits of what is inside
	used        bool
	parts       []seqSection // parts after else
}

type seqSection struct {
	y     float64
	label string
}

func buildSequence(in sequenceIn, existing []Element) ([]Op, []string, string, error) {
	gid := in.ID
	if gid == "" {
		gid = "sequence"
	}
	fail := func(format string, a ...any) ([]Op, []string, string, error) {
		return nil, nil, "", fmt.Errorf(format, a...)
	}
	N := len(in.Participants)
	if N == 0 || len(in.Steps) == 0 {
		return fail("at least one participant and one step are required")
	}
	byID := map[string]Element{}
	for _, e := range existing {
		byID[str(e, "id")] = e
	}
	idx := make(map[string]int, N)
	for i, p := range in.Participants {
		if p.ID == "" {
			return fail("participant %d: id is required", i)
		}
		if _, dup := idx[p.ID]; dup {
			return fail("participant id used twice: %q", p.ID)
		}
		if e, ok := byID[p.ID]; ok && str(e, "group") != gid {
			return fail("the id %q is used by another element on the board; give the participant another id", p.ID)
		}
		idx[p.ID] = i
	}
	depth := 0
	for k, s := range in.Steps {
		_, okFrom := idx[s.From]
		_, okTo := idx[s.To]
		switch {
		case s.Kind == "" || s.Kind == "message":
			if !okFrom || !okTo {
				return fail("step %d: %q → %q, not among the participants", k, s.From, s.To)
			}
		case s.Kind == "note":
			if !okFrom || s.To != "" && !okTo {
				return fail("step %d (note): from / to must be participants", k)
			}
		case slices.Contains(seqFrames, s.Kind):
			depth++
		case s.Kind == "else" || s.Kind == "end":
			if depth == 0 {
				return fail("step %d: there is no open frame for %s", k, s.Kind)
			}
			if s.Kind == "end" {
				depth--
			}
		default:
			return fail("step %d: unknown kind %q (message, note, loop, alt, opt, par, else, end)", k, s.Kind)
		}
	}
	steps := slices.Clone(in.Steps)
	for range depth { // a frame left open closes at the end
		steps = append(steps, seqStep{Kind: "end"})
	}
	depth = 0

	// 1) Horizontal: every message and note spreads the two lines at its ends by the width of its text.
	cx, heads, head := make([]float64, N), make([]float64, N), 0.0
	for i, p := range in.Participants {
		tw, th := textSize(p.Label, seqHead)
		heads[i], head = max(120, tw+36), max(head, th+20)
	}
	noteSize := func(s seqStep) (w, h float64) {
		tw, th := textSize(s.Label, seqFont)
		return tw + 24, th + 14
	}
	type need struct {
		i, j int
		d    float64
	}
	var needs []need
	for _, s := range steps {
		a, b := idx[s.From], idx[s.To]
		switch s.Kind {
		case "end":
			depth--
		case "loop", "alt", "opt", "par":
			depth++
		case "", "message":
			tw, _ := textSize(s.Label, seqFont)
			if a == b {
				d := seqSelfOut + tw + 24
				if depth > 0 { // the right edge of the frame should fit too
					d += seqPad
				}
				needs = append(needs, need{a, a + 1, d})
			} else {
				needs = append(needs, need{min(a, b), max(a, b), tw + 70})
			}
		case "note":
			w, _ := noteSize(s)
			if s.To == "" || a == b {
				needs = append(needs, need{a - 1, a, w/2 + 24}, need{a, a + 1, w/2 + 24})
			} else {
				needs = append(needs, need{min(a, b), max(a, b), w - 60})
			}
		}
	}
	for j := range N {
		if j > 0 {
			cx[j] = cx[j-1] + (heads[j-1]+heads[j])/2 + seqGap
		}
		for _, n := range needs {
			if n.j == j && n.i >= 0 {
				cx[j] = max(cx[j], cx[n.i]+n.d)
			}
		}
		cx[j] = math.Ceil(cx[j])
	}

	// 2) Vertical: the steps go down in order; frames and activity bars are collected on the way.
	type message struct {
		step seqStep
		y    float64
	}
	type note struct {
		step       seqStep
		x, y, w, h float64
	}
	type bar struct {
		y0, y1 float64
		open   bool
	}
	var msgs []message
	var notes []note
	var frames []*seqFrameBox
	var stack []*seqFrameBox
	bars := make([][]bar, N)
	reach := func(lo, hi float64) { // frames should enclose what is inside
		for _, f := range stack {
			if !f.used {
				f.lo, f.hi, f.used = lo, hi, true
			}
			f.lo, f.hi = min(f.lo, lo), max(f.hi, hi)
		}
	}
	y := head + 14
	for _, s := range steps {
		a, b := idx[s.From], idx[s.To]
		switch s.Kind {
		case "", "message":
			tw, th := textSize(s.Label, seqFont)
			if s.Label == "" {
				tw, th = 0, 0
			}
			if a == b {
				y += max(10, (th-loopOut)/2+6)
				msgs = append(msgs, message{s, y})
				reach(cx[a], cx[a]+seqSelfOut+tw)
				for k := range bars[a] {
					if bars[a][k].open {
						bars[a][k].y1 = y + loopOut + 8
					}
				}
				y += max(loopOut, (th+loopOut)/2) + 12
				continue
			}
			y += max(th+10, 18)
			msgs = append(msgs, message{s, y})
			reach(min(cx[a], cx[b]), max(cx[a], cx[b]))
			last := len(bars[a]) - 1
			switch {
			case s.Reply && last >= 0: // the activity ends; if a second answer comes in the other branch the bar reaches there
				for last > 0 && !bars[a][last].open && bars[a][last-1].open {
					last--
				}
				bars[a][last].y1, bars[a][last].open = y, false
			case last >= 0 && bars[a][last].open:
				bars[a][last].y1 = y + 10
			}
			if !s.Reply {
				bars[b] = append(bars[b], bar{y, y + 26, true})
			}
			y += 16
		case "note":
			w, h := noteSize(s)
			mid := cx[a]
			if s.To != "" {
				mid = (cx[a] + cx[b]) / 2
				w = max(w, math.Abs(cx[a]-cx[b])+60)
			}
			y += 6
			notes = append(notes, note{s, mid - w/2, y, w, h})
			reach(mid-w/2, mid+w/2)
			y += h + 8
		case "else":
			f := stack[len(stack)-1]
			y += 6
			f.parts = append(f.parts, seqSection{y, s.Label})
			y += seqTag
		case "end":
			f := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if !f.used { // empty frame: all participants
				f.lo, f.hi = cx[0], cx[N-1]
			}
			tw, _ := textSize(f.title(), seqFrame)
			f.lo -= seqPad
			f.hi = max(f.hi+seqPad, f.lo+tw+40)
			f.bottom = y + 4
			y = f.bottom + 12
			reach(f.lo+seqPad-seqNest, f.hi-seqPad+seqNest)
		default: // a frame opens
			f := &seqFrameBox{kind: s.Kind, label: s.Label, top: y + 4}
			frames, stack = append(frames, f), append(stack, f)
			y = f.top + seqTag + 4
		}
	}
	height := math.Ceil(y + 14)

	// 3) Elements. Order: frames at the back, then participants, frame labels, messages, notes.
	left, right := -heads[0]/2, cx[N-1]+heads[N-1]/2
	for _, f := range frames {
		left, right = min(left, f.lo), max(right, f.hi)
	}
	for _, n := range notes {
		left, right = min(left, n.x), max(right, n.x+n.w)
	}
	for _, m := range msgs {
		if m.step.From == m.step.To {
			tw, _ := textSize(m.step.Label, seqFont)
			right = max(right, cx[idx[m.step.From]]+seqSelfOut+tw)
		}
	}
	ox, oy := placeGroup(existing, gid, in.X, in.Y)
	ox -= left
	rough := 1.0
	if in.Style == "clean" {
		rough = 0
	}
	keep := map[string]bool{}
	var puts []Op
	var order []any
	var touched []string // those whose size is checked in the result; frame labels are sized by their text anyway
	put := func(id string, e Element) {
		e["id"], e["group"] = id, gid
		if old, ok := byID[id]; ok && old["seed"] != nil {
			e["seed"] = old["seed"] // keep the same hand-drawn wobble
		}
		if _, ok := e["roughness"]; !ok {
			e["roughness"] = rough
		}
		keep[id] = true
		order = append(order, id)
		if !strings.HasSuffix(id, "-title") {
			touched = append(touched, id)
		}
		puts = append(puts, Op{"op": "put", "element": e})
	}
	gray := func(e Element) Element {
		e["roughness"], e["strokeWidth"] = 0.0, 1.0
		if e["stroke"] == nil {
			e["stroke"] = "#868e96"
		}
		return e
	}
	for k, f := range frames {
		put(fmt.Sprintf("%s-frame-%d", gid, k+1), gray(Element{"type": "rect", "x": round1(ox + f.lo), "y": round1(oy + f.top), "w": round1(f.hi - f.lo), "h": round1(f.bottom - f.top)}))
	}
	for i, p := range in.Participants {
		col, ok := palette[p.Color]
		if !ok {
			col = palette["blue"]
		}
		e := Element{"type": "rect", "shape": "lifeline", "x": round1(ox + cx[i] - heads[i]/2), "y": round1(oy), "w": heads[i], "h": height,
			"label": p.Label, "fontSize": seqHead, "stroke": col[0], "fill": col[1], "fillStyle": "solid"}
		var bs []any
		end := math.Inf(-1)
		for _, b := range bars[i] { // overlapping ones are one bar
			if b.y0 <= end {
				last := bs[len(bs)-1].([]any)
				end = max(end, b.y1)
				last[1] = round1(end)
				continue
			}
			bs, end = append(bs, []any{round1(b.y0), round1(b.y1)}), b.y1
		}
		if bs != nil {
			e["bars"] = bs
		}
		put(p.ID, e)
	}
	for k, f := range frames {
		id := fmt.Sprintf("%s-frame-%d", gid, k+1)
		tw, _ := textSize(f.title(), seqFrame)
		put(id+"-title", gray(Element{"type": "rect", "x": round1(ox + f.lo), "y": round1(oy + f.top), "w": tw + 18, "h": seqTag,
			"label": f.title(), "fontSize": seqFrame, "labelColor": "#343a40", "fill": "#e9ecef", "fillStyle": "solid"}))
		for j, p := range f.parts {
			put(fmt.Sprintf("%s-else-%d", id, j+1), gray(Element{"type": "line", "x": round1(ox + f.lo), "y": round1(oy + p.y),
				"points": []any{[]any{0.0, 0.0}, []any{round1(f.hi - f.lo), 0.0}}, "strokeStyle": "dashed"}))
			if p.label != "" {
				text := "[" + p.label + "]"
				tw, _ := textSize(text, seqFrame)
				tx := f.lo + 4
				for _, c := range cx { // do not cut the lifeline: go to the right of it
					if tx < c+10 && tx+tw+18 > c-10 {
						tx = c + 10
					}
				}
				put(fmt.Sprintf("%s-else-%d-title", id, j+1), gray(Element{"type": "rect", "x": round1(ox + tx), "y": round1(oy + p.y + 3), "w": tw + 18, "h": seqTag - 3,
					"label": text, "fontSize": seqFrame, "labelColor": "#343a40", "stroke": "#ffffff", "fill": "#ffffff", "fillStyle": "solid"}))
			}
		}
	}
	for k, m := range msgs {
		x0, x1 := ox+cx[idx[m.step.From]], ox+cx[idx[m.step.To]]
		e := Element{"type": "arrow", "from": m.step.From, "to": m.step.To, "above": true, "x": round1(x0), "y": round1(oy + m.y),
			"points": []any{[]any{0.0, 0.0}, []any{round1(x1 - x0), 0.0}}}
		if m.step.Label != "" {
			e["label"], e["fontSize"] = m.step.Label, seqFont
		}
		if m.step.Reply {
			e["strokeStyle"] = "dashed"
		}
		put(fmt.Sprintf("%s-msg-%d", gid, k+1), e)
	}
	for k, n := range notes {
		put(fmt.Sprintf("%s-note-%d", gid, k+1), gray(Element{"type": "rect", "x": round1(ox + n.x), "y": round1(oy + n.y), "w": round1(n.w), "h": round1(n.h),
			"label": n.step.Label, "fontSize": seqFont, "stroke": "#f08c00", "labelColor": "#343a40", "fill": "#fff9db", "fillStyle": "solid"}))
	}
	ops, removed := dropOld(existing, gid, keep, puts)
	if len(existing) > 0 { // on an update new elements should stand in the right order too
		ids := []any{}
		for _, e := range existing {
			if str(e, "group") != gid {
				ids = append(ids, str(e, "id"))
			}
		}
		ops = append(ops, Op{"op": "order", "ids": append(ids, order...)})
	}
	info := fmt.Sprintf("sequence diagram %q: %d participants, %d messages, %d frames · area (%.0f, %.0f) → (%.0f, %.0f)",
		gid, N, len(msgs), len(frames), ox+left, oy, ox+right, oy+height)
	return ops, touched, info + removed, nil
}

func (f *seqFrameBox) title() string {
	return strings.TrimSpace(f.kind + "  " + f.label)
}
