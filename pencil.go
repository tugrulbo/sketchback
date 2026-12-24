package main

// Pencil: on a board the user drew, what Claude draws is a suggestion first. It is not mixed with the elements of the board but kept in a
// layer of its own (Board.Pencil); when the user accepts it it turns to ink, when thrown away Claude sees it as "not wanted".
//
// The layer is the difference between the elements in ink and the state Claude wants; at most one item per element:
//
// 	{"op":"put","element":{..},"before":".."}   new element (before: the ink element it goes in front of in the drawing order)
// 	{"op":"update","id":"..","props":{..}}      changed fields of an existing one (null = remove the field)
// 	{"op":"remove","id":".."}
//
// Accepting happens in the window (native/pencil.go): the chosen part of the layer comes as ordinary operations, so Ctrl+Z works.

import (
	"bytes"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
)

const maxRejected = 8 // the last suggestions the user threw away, reminded to Claude

type rejected struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

func pencilID(it Op) string {
	if el, ok := it["element"].(Element); ok {
		return str(el, "id")
	}
	return str(it, "id")
}

// usesPencil: on a board where the user drew something Claude does not change directly but suggests. Notes do not count as drawing.
func usesPencil(b *Board) bool {
	return !tuning().NoPencil && (len(b.Pencil) > 0 || slices.ContainsFunc(b.Elements, func(e Element) bool {
		return str(e, "author") != "claude" && str(e, "type") != "comment"
	}))
}

// withPencil is the state of the board if all items were accepted.
func withPencil(ink []Element, items []Op) []Element {
	if len(items) == 0 {
		return ink
	}
	els := slices.Clone(ink)
	for _, it := range items {
		at := indexOf(els, pencilID(it))
		switch it["op"] {
		case "put":
			el := it["element"].(Element)
			if at >= 0 {
				els[at] = el
			} else if before := indexOf(els, str(it, "before")); before >= 0 {
				els = slices.Insert(els, before, el)
			} else {
				els = append(els, el)
			}
		case "update":
			if props, ok := it["props"].(map[string]any); ok && at >= 0 {
				els[at] = setProps(els[at], props)
			}
		case "remove":
			if at >= 0 {
				els = slices.Delete(els, at, at+1)
			}
		}
	}
	routeArrows(els)
	return els
}

func setProps(e Element, props map[string]any) Element {
	out := cloneMap(e)
	for k, v := range props {
		if k == "id" {
			continue
		}
		if v == nil {
			delete(out, k)
		} else {
			out[k] = v
		}
	}
	return out
}

// pencilDiff are the items that turn the ink into the wanted state. Arrows that move because they are tied to a moved shape are not items of their own.
func pencilDiff(ink, want []Element) []Op {
	items, inked, wanted := []Op{}, map[string]Element{}, map[string]bool{}
	for _, e := range ink {
		inked[str(e, "id")] = e
	}
	isPath := func(e Element) bool { return str(e, "type") == "arrow" || str(e, "type") == "line" }
	for i, e := range want {
		id := str(e, "id")
		wanted[id] = true
		if old := inked[id]; old == nil {
			it := Op{"op": "put", "element": e}
			if next := slices.IndexFunc(want[i+1:], func(n Element) bool { return inked[str(n, "id")] != nil }); next >= 0 {
				it["before"] = str(want[i+1+next], "id")
			}
			items = append(items, it)
		} else if props := changedProps(old, e); len(props) > 0 && !isPath(e) {
			items = append(items, Op{"op": "update", "id": id, "props": props})
		}
	}
	for _, e := range ink {
		if !wanted[str(e, "id")] {
			items = append(items, Op{"op": "remove", "id": str(e, "id")})
		}
	}
	base := map[string]Element{}
	for _, e := range withPencil(ink, items) {
		base[str(e, "id")] = e
	}
	for _, e := range want {
		if old := inked[str(e, "id")]; old != nil && isPath(e) && len(changedProps(base[str(e, "id")], e)) > 0 {
			items = append(items, Op{"op": "update", "id": str(e, "id"), "props": changedProps(old, e)})
		}
	}
	return items
}

// changedProps are the fields in which two elements differ. A field not written has its default value; seed, author and the text size
// measured in the window are not a change.
func changedProps(old, next Element) map[string]any {
	note := isNote(str(next, "type"))
	value := func(e Element, k string) any {
		if v, ok := e[k]; ok && v != nil {
			return v
		}
		if k == "fontSize" {
			return map[string]float64{"text": 24, "comment": 16, "arrow": 16, "line": 16, "dim": 14}[str(e, "type")]
		}
		return defaults[k]
	}
	props := map[string]any{}
	for _, e := range []Element{old, next} {
		for k := range e {
			if k == "id" || k == "seed" || k == "author" || note && (k == "w" || k == "h") {
				continue
			}
			a, b := value(old, k), value(next, k)
			if k == "fontSize" && (a == 0.0 || b == 0.0) && str(old, "label") == str(next, "label") {
				continue // if the box has no label its size is not written either
			}
			if !near(a, b, map[string]float64{"x": 0.6, "y": 0.6, "w": 0.6, "h": 0.6, "points": 0.6}[k]) {
				props[k] = next[k]
			}
		}
	}
	if note && len(props) > 0 && (props["text"] != nil || props["fontSize"] != nil) {
		props["w"], props["h"] = nil, nil
	}
	return props
}

func near(a, b any, tol float64) bool {
	switch x := a.(type) {
	case float64:
		y, ok := b.(float64)
		return ok && math.Abs(x-y) <= tol
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !near(x[i], y[i], tol) {
				return false
			}
		}
		return true
	}
	return reflect.DeepEqual(a, b) || a != nil && b != nil && bytes.Equal(jsonBytes(a), jsonBytes(b))
}

// prunePencil drops items that lost their meaning when the ink changed: the element was deleted, or it is so already.
func prunePencil(b *Board) bool {
	n := len(b.Pencil)
	b.Pencil = slices.DeleteFunc(slices.Clone(b.Pencil), func(it Op) bool {
		at := indexOf(b.Elements, pencilID(it))
		if it["op"] == "put" {
			return at >= 0
		}
		if at < 0 {
			return true
		}
		props, _ := it["props"].(map[string]any)
		return it["op"] == "update" && len(changedProps(b.Elements[at], setProps(b.Elements[at], props))) == 0
	})
	return len(b.Pencil) != n
}

// fixPencil checks an item that comes from the file or the window.
func fixPencil(it Op) (Op, error) {
	id, kind := str(it, "id"), str(it, "op")
	switch {
	case kind == "put":
		src, ok := it["element"].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("pencil: \"element\" is required")
		}
		el := cloneMap(src)
		if err := fixElement(el, "claude"); err != nil {
			return nil, err
		}
		out := Op{"op": kind, "element": el}
		if before := str(it, "before"); before != "" {
			out["before"] = before
		}
		return out, nil
	case id != "" && kind == "remove":
		return Op{"op": kind, "id": id}, nil
	case id != "" && kind == "update":
		if props, ok := it["props"].(map[string]any); ok {
			return Op{"op": kind, "id": id, "props": props}, nil
		}
	}
	return nil, fmt.Errorf("pencil: invalid suggestion %q", kind)
}

// drawResult is the result of one of Claude's drawings.
type drawResult struct {
	Rev      int64
	Added    []string
	Elements []Element // the state in which the board is seen, items included
	Note     string    // explanation added to the result if it became a suggestion
	Version  string    // version of the drawing (map_board source_version): so that mapping needs no extra get_board
}

// Draw applies Claude's drawing: in pencil on a board the user drew, directly on its own board.
func (s *Store) Draw(id string, ops []Op) (drawResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.boards[id]
	if b == nil {
		return drawResult{}, fmt.Errorf("%w: %s", ErrNoBoard, id)
	}
	if !usesPencil(b) {
		added, err := s.applyLocked(b, ops, "claude", "claude", nil, false)
		return drawResult{Rev: b.Rev, Added: added, Elements: slices.Clone(b.Elements), Version: b.versionLocked()}, err
	}
	want, _, added, err := runOps(withPencil(b.Elements, b.Pencil), ops, "claude")
	if err != nil {
		return drawResult{}, err
	}
	routeArrows(want)
	// Claude's notes are talk, not drawing: shown directly
	var direct []Op
	pencil := slices.DeleteFunc(pencilDiff(b.Elements, want), func(it Op) bool {
		e, _ := it["element"].(Element)
		if at := indexOf(b.Elements, pencilID(it)); at >= 0 {
			e = b.Elements[at]
		}
		talk := str(e, "type") == "comment" && str(e, "author") == "claude"
		if talk {
			direct = append(direct, it)
		}
		return talk
	})
	before := append([]Op{}, b.Pencil...)
	b.Pencil = pencil
	for _, it := range pencil {
		b.Rejected = slices.DeleteFunc(b.Rejected, func(r rejected) bool { return r.ID == pencilID(it) })
	}
	if _, err := s.applyLocked(b, direct, "claude", "claude", before, false); err != nil {
		b.Pencil = before
		return drawResult{}, err
	}
	out := drawResult{Rev: b.Rev, Added: added, Elements: withPencil(b.Elements, b.Pencil), Version: b.versionLocked()}
	if len(b.Pencil) > 0 {
		out.Note = " · suggested in pencil (" + countPencil(b.Pencil) + "): stays once the user accepts it"
	}
	return out, nil
}

// decideLocked handles the decisions from the window: ids leave the layer (thrown away if they are not in the operations), restored
// come back with Ctrl+Z. Returns those accepted (yes) and thrown away (no).
func decideLocked(b *Board, ids []string, restored, ops []Op) (yes, no []Op) {
	accepted := map[string]bool{}
	for _, op := range ops {
		accepted[pencilID(op)] = true
		for _, id := range toStrings(op["ids"]) {
			accepted[id] = accepted[id] || op["op"] == "remove"
		}
	}
	b.Pencil = slices.DeleteFunc(slices.Clone(b.Pencil), func(it Op) bool {
		id := pencilID(it)
		if !slices.Contains(ids, id) {
			return false
		}
		if accepted[id] {
			yes = append(yes, it)
		} else {
			no = append(no, it)
			b.Rejected = append(b.Rejected, rejected{id, pencilText(it)})
		}
		return true
	})
	for _, it := range restored {
		id := pencilID(it)
		b.Rejected = slices.DeleteFunc(b.Rejected, func(r rejected) bool { return r.ID == id })
		if !slices.ContainsFunc(b.Pencil, func(p Op) bool { return pencilID(p) == id }) {
			b.Pencil = append(b.Pencil, it)
		}
	}
	b.Rejected = b.Rejected[max(0, len(b.Rejected)-maxRejected):]
	return yes, no
}

// ---------- text for Claude ----------

func countPencil(items []Op) string {
	n := map[any]int{}
	for _, it := range items {
		n[it["op"]]++
	}
	var out []string
	for _, k := range [][2]string{{"put", "new"}, {"update", "changed"}, {"remove", "deleted"}} {
		if n[k[0]] > 0 {
			out = append(out, fmt.Sprintf("%d %s", n[k[0]], k[1]))
		}
	}
	return strings.Join(out, ", ")
}

// pencilText describes a suggestion that was thrown away.
func pencilText(it Op) string {
	switch it["op"] {
	case "put":
		e := it["element"].(Element)
		s := str(e, "type") + " " + str(e, "id")
		if l := labelOf(e); l != "" {
			s += fmt.Sprintf(" %q", shorten(l, 60))
		}
		return s
	case "update":
		return str(it, "id") + " changed " + shorten(string(jsonBytes(it["props"])), 80)
	}
	return str(it, "id") + " deletion"
}

// pencilLines is the pencil part of get_board; an unchanged list is not repeated to the same viewer.
func pencilLines(sb *strings.Builder, viewer string, v BoardView, full bool) {
	var list strings.Builder
	for _, it := range v.Pencil {
		switch it["op"] {
		case "put":
			list.WriteString("+ " + elementLine(it["element"].(Element)) + "\n")
		case "update":
			fmt.Fprintf(&list, "~ %s %s\n", it["id"], jsonBytes(it["props"]))
		case "remove":
			fmt.Fprintf(&list, "- %s\n", it["id"])
		}
	}
	sum := textHash(list.String())
	old := listed.swap(viewer, v.ID+"/pencil", map[string]uint64{"": sum})
	if len(v.Pencil) > 0 && old[""] == sum && !full {
		fmt.Fprintf(sb, "your suggestions in pencil are waiting unchanged (%s)\n", countPencil(v.Pencil))
	} else if len(v.Pencil) > 0 {
		sb.WriteString("your suggestions in pencil; the user has not decided yet, do not count them as part of the board (+ new, ~ changed, - deleted):\n" + list.String())
	}
	if len(v.Rejected) > 0 {
		out := make([]string, len(v.Rejected))
		for i, r := range v.Rejected {
			out[i] = r.Text
		}
		sb.WriteString("suggestions the user threw away (not wanted, do not repeat them): " + strings.Join(out, " · ") + "\n")
	}
}
