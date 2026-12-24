package main

// The short list of the board for Claude. One line per element; style details of Claude's own elements are hidden, and on a second look
// the same viewer gets only the changed elements. For the whole JSON full:true.

import (
	"context"
	"fmt"
	"hash/fnv"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const maxListed = 64 // this many viewer × board pairs are remembered; the oldest drops out and that viewer gets the full list once

type listedTracker struct {
	mu    sync.Mutex
	m     map[string]map[string]uint64 // viewer + "\x00" + board → element id → digest of the line
	order []string
}

var listed = &listedTracker{m: map[string]map[string]uint64{}}

// swap stores the new list and returns the previous one (nil on the first look).
func (t *listedTracker) swap(viewer, board string, next map[string]uint64) map[string]uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	key := viewer + "\x00" + board
	old, ok := t.m[key]
	if !ok {
		t.order = append(t.order, key)
		if len(t.order) > maxListed {
			delete(t.m, t.order[0])
			t.order = slices.Delete(t.order, 0, 1)
		}
	}
	t.m[key] = next
	return old
}

func (t *listedTracker) forget(viewer string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.order = slices.DeleteFunc(t.order, func(k string) bool {
		if strings.HasPrefix(k, viewer+"\x00") {
			delete(t.m, k)
			return true
		}
		return false
	})
}

func whole(v float64) string { return strconv.FormatFloat(math.Round(v)+0, 'f', -1, 64) }

// cosmetic: style fields not shown in the list for Claude's own elements.
var cosmetic = map[string]bool{"fillStyle": true, "roughness": true, "strokeWidth": true, "hatchGap": true, "opacity": true, "align": true}

// elementLine: id type x,y width×height "text" field=value …
func elementLine(e Element) string {
	e = compactElement(e)
	kind := str(e, "type")
	mine := str(e, "author") == "claude"
	done := map[string]bool{"id": true, "type": true, "x": true, "y": true, "w": true, "h": true, "points": true,
		"text": true, "label": true, "from": true, "to": true, "author": true, "group": true,
		"src": true, "svg": true, "code": true, "fromRow": true, "toRow": true, "bend": true, "via": true, "bars": true, "above": true,
		"sources": true, "cite": true, "citeColor": true, "claimColors": true, "size": true, "tris": true, "view": true}
	var sb strings.Builder
	sb.WriteString(str(e, "id") + " " + kind)
	from, to := str(e, "from"), str(e, "to")
	points, _ := e["points"].([]any)
	tied := from != "" && to != "" && (len(points) <= 2 || isElbow(e) || from == to) // shapes set its ends: no need to write coordinates
	if !tied {
		sb.WriteString(" " + whole(num(e, "x", 0)) + "," + whole(num(e, "y", 0)))
	}
	if tied && e["above"] == true { // in a sequence diagram the time of the message
		sb.WriteString(" y" + whole(num(e, "y", 0)))
	}
	if _, ok := e["w"]; ok {
		sb.WriteString(" " + whole(num(e, "w", 0)) + "x" + whole(num(e, "h", 0)))
	}
	if from != "" || to != "" {
		for _, k := range []string{"from", "to"} { // end tied to a column: table.column
			if row := str(e, k+"Row"); row != "" && k == "from" {
				from += "." + row
			} else if row != "" {
				to += "." + row
			}
		}
		sb.WriteString(" " + from + "->" + to)
	}
	if !tied && len(points) > 0 {
		ps := make([]string, 0, len(points))
		for _, p := range points {
			if xy, ok := p.([]any); ok && len(xy) >= 2 {
				x, _ := xy[0].(float64)
				y, _ := xy[1].(float64)
				ps = append(ps, whole(x)+","+whole(y))
			}
		}
		sb.WriteString(" [" + strings.Join(ps, " ") + "]")
	}
	for _, k := range []string{"text", "label"} {
		if s := str(e, k); s != "" {
			sb.WriteString(" ")
			sb.Write(jsonBytes(s))
		}
	}
	if svg := str(e, "svg"); svg != "" {
		sb.WriteString(" " + svgMark(svg))
	} else if str(e, "shape") == "model" {
		sb.WriteString(" " + modelMark(e))
	} else if src := str(e, "src"); src != "" {
		sb.WriteString(" picture:" + src[:min(len(src), 6)])
	}
	if c, ok := e["code"].(map[string]any); ok {
		a, b := linkLines(c)
		sb.WriteString(" code=" + codeRef(str(c, "file"), a, b))
	}
	if cite := str(e, "cite"); cite != "" { // research with sources (sources.go): "↗ 2 sources ✓"
		sb.WriteString(" " + strings.ReplaceAll(cite, " ", ""))
	}
	rest := make([]string, 0, len(e))
	for k := range e {
		if !done[k] && !(mine && cosmetic[k]) {
			rest = append(rest, k)
		}
	}
	slices.Sort(rest)
	for _, k := range rest {
		switch v := e[k].(type) {
		case string:
			sb.WriteString(" " + k + "=" + v)
		case bool:
			if v {
				sb.WriteString(" " + k)
			}
		default:
			sb.WriteString(" " + k + "=" + string(jsonBytes(v)))
		}
	}
	if !mine {
		sb.WriteString(" by=user")
	}
	return sb.String()
}

func lineHash(e Element, line string) uint64 {
	if isNote(str(e, "type")) { // the window measures the text and writes its size back; not a change
		c := make(Element, len(e))
		for k, v := range e {
			if k != "w" && k != "h" {
				c[k] = v
			}
		}
		line = elementLine(c)
	}
	return textHash(line)
}

func textHash(s string) uint64 {
	h := fnv.New64a()
	h.Write([]byte(s))
	return h.Sum64()
}

const listLegend = `elements (id type x,y width×height source->target "text" fields; by=user: put there by the user; default values and your own style details are hidden, full:true for the whole JSON):
` + "\n"

// listElements writes the list for the viewer. repeat: this viewer has seen the board before.
func listElements(sb *strings.Builder, viewer string, v BoardView, region []float64, full bool) (repeat bool) {
	lines := make([]string, 0, len(v.Elements))
	sums := make(map[string]uint64, len(v.Elements))
	hidden, group := 0, ""
	var kept []Element
	for _, e := range v.Elements {
		line := elementLine(e)
		sums[str(e, "id")] = lineHash(e, line)
		if len(region) == 4 && !intersects(elemBounds(e), region) {
			hidden++
			continue
		}
		if full {
			line = string(marshalElement(compactElement(e)))
		}
		lines, kept = append(lines, line), append(kept, e)
	}
	var old map[string]uint64
	if len(region) == 0 {
		old = listed.swap(viewer, v.ID, sums)
	}
	if old != nil && !full {
		var fresh []int
		for i, e := range kept {
			if h, ok := old[str(e, "id")]; !ok || h != sums[str(e, "id")] {
				fresh = append(fresh, i)
			}
		}
		var gone []string
		for id := range old {
			if _, ok := sums[id]; !ok {
				gone = append(gone, id)
			}
		}
		slices.Sort(gone)
		if 2*len(fresh) <= len(lines) { // if most of it changed the full list is easier to follow
			fmt.Fprintf(sb, "elements changed since you last looked (%d elements are the same; full:true for all if you no longer have them):\n", len(lines)-len(fresh))
			for _, i := range fresh {
				sb.WriteString(lines[i] + "\n")
			}
			if len(fresh) == 0 {
				sb.WriteString("(no changes)\n")
			}
			if len(gone) > 0 {
				sb.WriteString("deleted: " + strings.Join(gone, ", ") + "\n")
			}
			return true
		}
	}
	if full {
		sb.WriteString("elements (hidden defaults: stroke #1e1e1e, fill transparent, fillStyle hachure, strokeWidth 2, strokeStyle solid, roughness 1):\n")
	} else {
		sb.WriteString(listLegend)
	}
	for i, line := range lines {
		if g := str(kept[i], "group"); g != group && !full {
			group = g
			if g != "" {
				sb.WriteString("# drawing " + g + ":\n")
			} else {
				sb.WriteString("# single elements:\n")
			}
		}
		sb.WriteString(line + "\n")
	}
	if hidden > 0 {
		fmt.Fprintf(sb, "(%d elements outside the region are not listed)\n", hidden)
	}
	return false
}

// mapLines is the map of the board in the brain; if the digest of the brain goes with it (bundled) only what is not in there.
func mapLines(sb *strings.Builder, m *BoardMap, stale, bundled bool) {
	if m == nil {
		sb.WriteString("this board is not mapped yet: map it with map_board when your work is done\n")
		return
	}
	line := func(title string, items []string) {
		if len(items) > 0 {
			sb.WriteString(title + ": " + strings.Join(items, " · ") + "\n")
		}
	}
	if !bundled {
		fmt.Fprintf(sb, "its map in the brain: %s", m.Summary)
		if stale {
			sb.WriteString(" (old: the board changed later; map_board when your work is done)")
		}
		sb.WriteString("\n")
		line("decisions in the map", m.Decisions)
		ls := make([]string, len(m.Links))
		for i, l := range m.Links {
			ls[i] = l.String()
			if l.Confirmed != nil {
				ls[i] += " ✓"
			}
		}
		line("links in the map (✓ confirmed by the user)", ls)
		line("contradiction waiting for a decision", m.openConflicts())
		line("open questions in the map", m.Open)
		if len(m.Replies) > 0 {
			fmt.Fprintf(sb, "the user's answers on your map (work them into the map): %s\n", joinReplies(m.Replies))
		}
	}
	qs := make([]string, len(m.Recall))
	for i, r := range m.Recall {
		qs[i] = r.Question
	}
	line("recall questions the user will be asked", qs)
}

// once writes a part (map, code links) to the viewer only if it changed; else a short line. Repeating
// the same decisions in every get_board fills the context (~10 KB on one board). always: a full look or the Map bundle.
func once(sb *strings.Builder, viewer, board, part, text string, always bool, same string) {
	if text == "" {
		return
	}
	h := textHash(text)
	old := listed.swap(viewer, board+"\x00"+part, map[string]uint64{"": h})
	if !always && viewer != "" && old != nil && old[""] == h {
		sb.WriteString(same)
		return
	}
	sb.WriteString(text)
}

// readBoard does the work of get_board. bundled: the digest of the brain is in the same message, do not repeat the map.
func readBoard(ctx context.Context, store *Store, hub *Hub, brain *Brain, in getBoardIn, bundled bool) (toolOut, error) {
	v, err := store.Get(in.Board)
	if err != nil {
		return toolOut{}, err
	}
	if in.Format == "mermaid" {
		els := v.Elements
		if len(in.Region) == 4 {
			els = slices.DeleteFunc(slices.Clone(els), func(e Element) bool {
				x, y := center(e)
				return x < in.Region[0] || y < in.Region[1] || x > in.Region[2] || y > in.Region[3]
			})
		}
		if text, kind := toMermaid(els); text != "" {
			return textOut("Mermaid (%s), copy it as it is:\n```mermaid\n%s```", kind, text), nil
		}
		return toolOut{}, fmt.Errorf("there is no box to turn into Mermaid (needs a box, an arrow, a sequence diagram or a table)")
	}
	extra := Op{}
	if len(in.Region) > 0 {
		if len(in.Region) != 4 || in.Region[2] <= in.Region[0] || in.Region[3] <= in.Region[1] {
			return toolOut{}, fmt.Errorf("region must be [x0, y0, x1, y1] (x1 > x0, y1 > y0)")
		}
		extra["region"] = in.Region
	}
	if in.Size != nil {
		extra["size"] = min(max(*in.Size, 300), 2000)
	} else if in.small {
		extra["size"] = 800.0
	}
	brain.Touch(v)
	viewer := viewerOf(ctx)
	var list, sb, part strings.Builder
	listElements(&list, viewer, v, in.Region, in.Full)
	fmt.Fprintf(&sb, "board: %s · %q · project %s · rev %d · %d elements\nsource_version: %s\n", v.ID, v.Title, v.Project, v.Rev, len(v.Elements), v.DrawingVersion)
	m, stale := brain.BoardMapFor(v.ID, v.DrawingVersion)
	mapLines(&part, m, stale, bundled) // if this viewer got the map in the same form a single line (changes when a new answer comes)
	once(&sb, viewer, v.ID, "map", part.String(), in.Full || bundled, "map: the same since you last looked (again: full:true)\n")
	if len(v.Selection) > 0 {
		fmt.Fprintf(&sb, "elements the user selected: %s\n", strings.Join(v.Selection, ", "))
	}
	speechLines(&sb, viewer, v, in.Full)
	rules := brain.Rules()
	ruleHintLine(&sb, rules, userWords(m, v))
	sb.WriteString(list.String())
	markLines(&sb, rules, v.Elements)
	part.Reset()
	codeLines(&part, store.CodeStates(v), v, in.Region)
	once(&sb, viewer, v.ID, "code", part.String(), in.Full || bundled, "code links: the same since you last looked\n")
	tourLine(&sb, v)
	pencilLines(&sb, viewer, v, in.Full)
	out := toolOut{}
	want := in.Image != nil && *in.Image || len(in.Region) > 0 || in.Size != nil
	if in.Image == nil && !want {
		last, ok := seen.get(viewer, v.ID)
		switch {
		case !needsEyes(v.Elements):
			sb.WriteString("(no picture: nothing drawn by hand, the list is enough)")
		case ok && v.UserRev <= last:
			sb.WriteString("(no picture: the user changed nothing since the last picture)")
		default:
			want = true
		}
	}
	if want && (in.Image == nil || *in.Image) {
		extra["source_version"] = v.DrawingVersion
		png, err := hub.RequestSnapshot(ctx, v.ID, 5*time.Second, extra)
		if err != nil {
			sb.WriteString("(the picture could not be taken: " + err.Error() + ")")
		} else if len(png) == 0 {
			sb.WriteString("(the picture could not be taken: the board changed; read it again)")
		} else {
			out.PNG = png
			seen.set(viewer, v.ID, v.Rev)
		}
	}
	out.Text = sb.String()
	return out, nil
}

// mapBundle is ready information added to a Map request: board + brain. The server saves Claude two tool turns.
func mapBundle(ctx context.Context, store *Store, hub *Hub, brain *Brain, board string) toolOut {
	out, err := readBoard(ctx, store, hub, brain, getBoardIn{Board: board}, true)
	if err != nil {
		return textOut("(the board could not be read: %v)", err)
	}
	out.Text = "BOARD\n" + out.Text + "\n\n" + brain.BoardContext(board)
	return out
}
