package main

import (
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// Mermaid: from the board to text (export: README, PR, document) and from text to a diagram (import: on paste). Code, no tokens.
// Boxes and arrows → flowchart (lane → subgraph), sequence diagram → sequenceDiagram, tables → erDiagram.

var (
	notIdent   = regexp.MustCompile(`[^\p{L}\p{N}_]+`)
	importedID = regexp.MustCompile(`^m[0-9a-z]{4}-`) // prefix of what was imported: dropped on export
	laneID     = regexp.MustCompile(`-lane-\d+$`)
	frameID    = regexp.MustCompile(`-frame-\d+$`)
	elseID     = regexp.MustCompile(`-frame-\d+-else-\d+$`)
	reserved   = map[string]bool{"end": true, "graph": true, "flowchart": true, "subgraph": true, "style": true, "class": true, "classdef": true,
		"click": true, "linkstyle": true, "default": true, "direction": true, "participant": true, "actor": true, "note": true, "loop": true,
		"alt": true, "else": true, "opt": true, "par": true, "and": true}
)

// mmNames makes a valid, unique Mermaid name from the element id.
type mmNames struct{ by, used map[string]string }

func (n *mmNames) of(id, base string) string {
	if v, ok := n.by[id]; ok {
		return v
	}
	s := strings.Trim(notIdent.ReplaceAllString(importedID.ReplaceAllString(base, ""), "_"), "_")
	if s == "" || s[0] >= '0' && s[0] <= '9' || reserved[strings.ToLower(s)] {
		s = "n_" + s
	}
	name := s
	for k := 2; n.used[name] != ""; k++ {
		name = fmt.Sprintf("%s_%d", s, k)
	}
	n.by[id], n.used[name] = name, id
	return name
}

func newNames() *mmNames { return &mmNames{map[string]string{}, map[string]string{}} }

var mmEscape = strings.NewReplacer(`"`, "#quot;", "|", "#124;", "\n", "<br>")

func mmText(s string) string { return mmEscape.Replace(strings.TrimSpace(s)) }

func center(e Element) (float64, float64) {
	return num(e, "x", 0) + num(e, "w", 0)/2, num(e, "y", 0) + num(e, "h", 0)/2
}

func inside(e Element, x, y float64) bool {
	ex, ey := num(e, "x", 0), num(e, "y", 0)
	return x >= ex && y >= ey && x <= ex+num(e, "w", 0) && y <= ey+num(e, "h", 0)
}

// toMermaid turns the selected elements into Mermaid; empty if there is no box to turn.
func toMermaid(els []Element) (text, kind string) {
	seq, rest := splitSequence(els)
	var parts, kinds []string
	if len(seq) > 0 {
		parts, kinds = append(parts, seqMermaid(seq)), append(kinds, "sequence")
	}
	tables, nodes := 0, 0
	for _, e := range rest {
		if mmNode(e) {
			nodes++
			if str(e, "shape") == "table" {
				tables++
			}
		}
	}
	if nodes > tables {
		flow := slices.DeleteFunc(slices.Clone(rest), func(e Element) bool { return str(e, "shape") == "table" })
		parts, kinds = append(parts, flowMermaid(flow)), append(kinds, "flowchart")
	}
	if tables > 0 {
		parts, kinds = append(parts, erMermaid(rest)), append(kinds, "er")
	}
	switch len(parts) {
	case 0:
		return "", ""
	case 1:
		return parts[0], kinds[0]
	}
	// more than one diagram: separate blocks in Markdown (GitHub and document tools draw all of them)
	for i, p := range parts {
		parts[i] = "```mermaid\n" + p + "```\n"
	}
	return strings.Join(parts, "\n"), "mixed"
}

// The elements of the sequence diagram (participants, parts of their drawing, arrows between them) and the rest.
func splitSequence(els []Element) (seq, rest []Element) {
	lives, groups := map[string]bool{}, map[string]bool{}
	for _, e := range els {
		if str(e, "shape") == "lifeline" {
			lives[str(e, "id")] = true
			if g := str(e, "group"); g != "" {
				groups[g] = true
			}
		}
	}
	for _, e := range els {
		if lives[str(e, "id")] || groups[str(e, "group")] || lives[str(e, "from")] && lives[str(e, "to")] {
			seq = append(seq, e)
		} else {
			rest = append(rest, e)
		}
	}
	return seq, rest
}

func mmNode(e Element) bool {
	switch str(e, "type") {
	case "rect", "ellipse", "diamond":
	default:
		return false
	}
	s := str(e, "shape")
	return !strings.HasSuffix(s, "-chart") && !slices.Contains([]string{"phone", "browser", "image", "model", "lifeline", "dropdown"}, s) &&
		!laneID.MatchString(str(e, "id")) && !(strings.HasSuffix(str(e, "id"), "-title") && laneID.MatchString(strings.TrimSuffix(str(e, "id"), "-title")))
}

func flowMermaid(els []Element) string {
	names := newNames()
	byID := map[string]Element{}
	var nodes, lanes, edges []Element
	titles := map[string]string{}
	for _, e := range els {
		id := str(e, "id")
		switch {
		case laneID.MatchString(id) && str(e, "type") == "rect":
			lanes = append(lanes, e)
		case strings.HasSuffix(id, "-title") && laneID.MatchString(strings.TrimSuffix(id, "-title")):
			titles[strings.TrimSuffix(id, "-title")] = str(e, "label")
		case mmNode(e):
			nodes, byID[id] = append(nodes, e), e
		}
	}
	if len(nodes) == 0 {
		return ""
	}
	across, down := 0.0, 0.0
	for _, e := range els {
		a, b := byID[str(e, "from")], byID[str(e, "to")]
		if str(e, "type") != "arrow" || a == nil || b == nil {
			continue
		}
		edges = append(edges, e)
		ax, ay := center(a)
		bx, by := center(b)
		across, down = across+math.Abs(bx-ax), down+math.Abs(by-ay)
	}
	dir := "TD"
	if across > down*1.2 {
		dir = "LR"
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "flowchart %s\n", dir)
	node := func(e Element) string { return names.of(str(e, "id"), str(e, "id")) + mmShape(e) }
	placed := map[string]bool{}
	for _, l := range lanes {
		var in []Element
		for _, n := range nodes {
			if cx, cy := center(n); !placed[str(n, "id")] && inside(l, cx, cy) {
				in, placed[str(n, "id")] = append(in, n), true
			}
		}
		if len(in) == 0 {
			continue
		}
		title := orElse(titles[str(l, "id")], "kulvar")
		fmt.Fprintf(&sb, "    subgraph %s[\"%s\"]\n", names.of(str(l, "id"), str(l, "id")), mmText(title))
		for _, n := range in {
			fmt.Fprintf(&sb, "        %s\n", node(n))
		}
		sb.WriteString("    end\n")
	}
	for _, n := range nodes {
		if !placed[str(n, "id")] {
			fmt.Fprintf(&sb, "    %s\n", node(n))
		}
	}
	for _, e := range edges {
		fmt.Fprintf(&sb, "    %s %s %s\n", names.of(str(e, "from"), str(e, "from")), mmLink(e), names.of(str(e, "to"), str(e, "to")))
	}
	// colours: the most used one becomes the class "default", those that differ are written one by one
	style := func(n Element) string {
		var st []string
		if f := str(n, "fill"); f != "" && f != "transparent" {
			st = append(st, "fill:"+f)
		}
		if s := str(n, "stroke"); s != "" && s != "#1e1e1e" {
			st = append(st, "stroke:"+s)
		}
		return strings.Join(st, ",")
	}
	count, common := map[string]int{}, ""
	for _, n := range nodes {
		if s := style(n); s != "" {
			if count[s]++; count[s] > count[common] {
				common = s
			}
		}
	}
	if count[common] > 1 {
		fmt.Fprintf(&sb, "    classDef default %s\n", common)
	} else {
		common = ""
	}
	for _, n := range nodes {
		if s := style(n); s != common {
			fmt.Fprintf(&sb, "    style %s %s\n", names.of(str(n, "id"), ""), orElse(s, "fill:#fff,stroke:#1e1e1e"))
		}
	}
	return sb.String()
}

func orElse(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

func mmShape(e Element) string {
	label := str(e, "label")
	if str(e, "shape") == "table" {
		label, _, _ = strings.Cut(label, "\n")
	}
	t := `"` + orElse(mmText(label), " ") + `"`
	switch str(e, "shape") {
	case "pill":
		return "([" + t + "])"
	case "cylinder":
		return "[(" + t + ")]"
	case "subroutine":
		return "[[" + t + "]]"
	case "hexagon":
		return "{{" + t + "}}"
	case "data":
		return "[/" + t + "/]"
	}
	switch {
	case str(e, "type") == "ellipse":
		return "((" + t + "))"
	case str(e, "type") == "diamond":
		return "{" + t + "}"
	}
	// a box with round corners is the usual box of a diagram (draw_diagram always draws it so): plain [ ]
	return "[" + t + "]"
}

func mmLink(e Element) string {
	head := str(e, "head") != "none"
	l := map[bool]string{false: "---", true: "-->"}[head]
	switch {
	case str(e, "strokeStyle") == "dashed" || str(e, "strokeStyle") == "dotted":
		l = map[bool]string{false: "-.-", true: "-.->"}[head]
	case num(e, "strokeWidth", 2) >= 4:
		l = map[bool]string{false: "===", true: "==>"}[head]
	}
	if head && str(e, "tail") == "arrow" {
		l = "<" + l
	}
	if s := str(e, "label"); s != "" {
		l += "|" + mmText(s) + "|"
	}
	return l
}

var (
	erLeft  = map[string]string{"one": "||", "zero-one": "|o", "many": "}|", "zero-many": "}o"}
	erRight = map[string]string{"one": "||", "zero-one": "o|", "many": "|{", "zero-many": "o{"}
	erType  = regexp.MustCompile(`[^\p{L}\p{N}_()\[\]-]+`)
)

func erMermaid(els []Element) string {
	names := newNames()
	tables := map[string]bool{}
	var sb strings.Builder
	sb.WriteString("erDiagram\n")
	for _, e := range els {
		if str(e, "shape") != "table" || !mmNode(e) {
			continue
		}
		rows := strings.Split(str(e, "label"), "\n")
		tables[str(e, "id")] = true
		fmt.Fprintf(&sb, "    %s {\n", names.of(str(e, "id"), orElse(rows[0], str(e, "id"))))
		for _, r := range rows[1:] {
			f := strings.Fields(r)
			if len(f) == 0 {
				continue
			}
			typ, keys := "any", []string{}
			for _, w := range f[1:] {
				if k := strings.FieldsFunc(strings.ToUpper(w), func(c rune) bool { return c == '|' || c == ',' }); len(k) > 0 && !slices.ContainsFunc(k, func(s string) bool { return s != "PK" && s != "FK" && s != "UK" }) {
					keys = append(keys, k...)
				} else if typ == "any" {
					typ = erType.ReplaceAllString(w, "_")
				}
			}
			line := typ + " " + strings.Trim(notIdent.ReplaceAllString(f[0], "_"), "_")
			if len(keys) > 0 {
				line += " " + strings.Join(keys, ", ")
			}
			fmt.Fprintf(&sb, "        %s\n", line)
		}
		sb.WriteString("    }\n")
	}
	if len(tables) == 0 {
		return ""
	}
	for _, e := range els {
		a, b := str(e, "from"), str(e, "to")
		if str(e, "type") != "arrow" || !tables[a] || !tables[b] {
			continue
		}
		link := orElse(erLeft[str(e, "tail")], "||") + "--" + orElse(erRight[str(e, "head")], "||")
		if str(e, "strokeStyle") == "dashed" {
			link = strings.Replace(link, "--", "..", 1)
		}
		fmt.Fprintf(&sb, "    %s %s %s : \"%s\"\n", names.of(a, ""), link, names.of(b, ""), strings.ReplaceAll(str(e, "label"), `"`, "'"))
	}
	return sb.String()
}

func seqMermaid(els []Element) string {
	names := newNames()
	var lives []Element
	for _, e := range els {
		if str(e, "shape") == "lifeline" {
			lives = append(lives, e)
		}
	}
	sort.SliceStable(lives, func(i, j int) bool { a, _ := center(lives[i]); b, _ := center(lives[j]); return a < b })
	isLife := map[string]bool{}
	var sb strings.Builder
	sb.WriteString("sequenceDiagram\n")
	for _, l := range lives {
		isLife[str(l, "id")] = true
		name, label := names.of(str(l, "id"), str(l, "id")), mmText(str(l, "label"))
		if label == "" || label == name {
			fmt.Fprintf(&sb, "    participant %s\n", name)
		} else {
			fmt.Fprintf(&sb, "    participant %s as %s\n", name, label)
		}
	}
	type event struct {
		y, top float64
		rank   int // at the same y: frame opens, message, frame closes
		line   string
	}
	var evs []event
	byID := map[string]Element{}
	for _, e := range els {
		byID[str(e, "id")] = e
	}
	for _, e := range els {
		id, y := str(e, "id"), num(e, "y", 0)
		switch {
		case str(e, "type") == "arrow" && isLife[str(e, "from")] && isLife[str(e, "to")]:
			arrow := "->>"
			if str(e, "strokeStyle") == "dashed" {
				arrow = "-->>"
			}
			evs = append(evs, event{y, 0, 1, fmt.Sprintf("%s%s%s: %s", names.of(str(e, "from"), ""), arrow, names.of(str(e, "to"), ""), mmText(str(e, "label")))})
		case str(e, "type") == "rect" && str(e, "fill") == "#fff9db": // not
			var over []string
			for _, l := range lives {
				if cx, _ := center(l); cx >= num(e, "x", 0) && cx <= num(e, "x", 0)+num(e, "w", 0) {
					over = append(over, names.of(str(l, "id"), ""))
				}
			}
			if len(over) == 0 && len(lives) > 0 {
				over = []string{names.of(str(lives[0], "id"), "")}
			}
			if len(over) > 2 {
				over = []string{over[0], over[len(over)-1]}
			}
			evs = append(evs, event{y, 0, 1, fmt.Sprintf("Note over %s: %s", strings.Join(over, ","), mmText(str(e, "label")))})
		case frameID.MatchString(id) && str(e, "type") == "rect":
			title := strings.Fields(str(byID[id+"-title"], "label"))
			if len(title) == 0 {
				continue
			}
			evs = append(evs, event{y, y, 0, strings.Join(title, " ")}, event{y + num(e, "h", 0), y, 2, "end"})
		case elseID.MatchString(id):
			kind := "else"
			if f := strings.Fields(str(byID[strings.Split(id, "-else-")[0]+"-title"], "label")); len(f) > 0 && f[0] == "par" {
				kind = "and"
			}
			cond := strings.Trim(str(byID[id+"-title"], "label"), "[]")
			evs = append(evs, event{y, 0, 1, strings.TrimSpace(kind + " " + cond)})
		}
	}
	sort.SliceStable(evs, func(i, j int) bool {
		a, b := evs[i], evs[j]
		if a.y != b.y {
			return a.y < b.y
		}
		if a.rank != b.rank {
			return a.rank < b.rank
		}
		if a.rank == 2 {
			return a.top > b.top // the inner frame closes first
		}
		return a.top < b.top
	})
	depth := 1
	for _, e := range evs {
		if e.rank == 2 || strings.HasPrefix(e.line, "else") || strings.HasPrefix(e.line, "and") {
			depth = max(1, depth-1)
		}
		fmt.Fprintf(&sb, "%s%s\n", strings.Repeat("    ", depth), e.line)
		if e.rank == 0 || strings.HasPrefix(e.line, "else") || strings.HasPrefix(e.line, "and") {
			depth++
		}
	}
	return sb.String()
}

// ---------- import ----------

// fromMermaid turns Mermaid text into the input of a diagram: *diagramIn or *sequenceIn.
func fromMermaid(text string) (any, error) {
	var lines []string
	inFront := false
	for i, l := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		l = strings.TrimSpace(l)
		if l == "---" && (i == 0 || inFront) { // front matter block
			inFront = !inFront
			continue
		}
		if c := strings.Index(l, "%%"); c >= 0 {
			l = strings.TrimSpace(l[:c])
		}
		if inFront || l == "" {
			continue
		}
		lines = append(lines, l)
	}
	if len(lines) == 0 {
		return nil, errors.New(tr("empty text"))
	}
	head := strings.Fields(lines[0])
	prefix := "m" + base36(rand.IntN(36*36*36*36)) + "-"
	switch strings.ToLower(head[0]) {
	case "flowchart", "graph":
		dir := ""
		if len(head) > 1 {
			dir = strings.ToUpper(head[1])
		}
		return flowFrom(lines[1:], dir, prefix)
	case "sequencediagram":
		return seqFrom(lines[1:], prefix)
	case "erdiagram":
		return erFrom(lines[1:], prefix)
	}
	return nil, fmt.Errorf(tr("%q was not recognised: it must start with flowchart, graph, sequenceDiagram or erDiagram"), head[0])
}

func base36(n int) string {
	const digits = "0123456789abcdefghijklmnopqrstuvwxyz"
	b := make([]byte, 4)
	for i := 3; i >= 0; i-- {
		b[i], n = digits[n%36], n/36
	}
	return string(b)
}

var mmUnescape = strings.NewReplacer("<br>", "\n", "<br/>", "\n", "<br />", "\n", "#quot;", `"`, "#124;", "|", "#59;", ";")

func mmLabel(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		s = s[1 : len(s)-1]
	}
	return strings.TrimSpace(mmUnescape.Replace(strings.Trim(s, "`")))
}

var (
	flowIDRe  = regexp.MustCompile(`^[\p{L}\p{N}_]+(?:-[\p{L}\p{N}_]+)*`)
	inlineRe  = regexp.MustCompile(`^(<)?(--|==|-\.)\s+(.+?)\s+(-{2,}|={2,}|\.+-)(>|o|x)?`)
	linkRe    = regexp.MustCompile(`^(<)?(-{2,}|={2,}|-\.+-)(>|o|x)?`)
	pipeRe    = regexp.MustCompile(`^\s*\|([^|]*)\|`)
	classRe   = regexp.MustCompile(`^:::[\w-]+`)
	openers   = []string{"(((", "([", "((", "[[", "[(", "[/", `[\`, "{{", "(", "[", "{", ">"}
	closers   = map[string][]string{"(((": {")))"}, "([": {"])"}, "((": {"))"}, "[[": {"]]"}, "[(": {")]"}, "[/": {"/]", `\]`}, `[\`: {`\]`, "/]"}, "{{": {"}}"}, "(": {")"}, "[": {"]"}, "{": {"}"}, ">": {"]"}}
	mmShapes  = map[string]string{"([": "pill", "((": "ellipse", "(((": "ellipse", "[[": "subroutine", "[(": "cylinder", "[/": "data", `[\`: "data", "{{": "hexagon", "{": "diamond"}
	skipFlows = []string{"style ", "classdef ", "class ", "linkstyle ", "click ", "direction ", "accTitle", "accDescr"}
)

func flowFrom(lines []string, dir, prefix string) (*diagramIn, error) {
	in := &diagramIn{ID: strings.TrimSuffix(prefix, "-"), Direction: "down"}
	if dir == "LR" || dir == "RL" {
		in.Direction = "right"
	}
	index := map[string]int{}
	var lanes []string
	node := func(s string) (string, string, bool) { // id, rest, ok
		id := flowIDRe.FindString(s)
		if id == "" {
			return "", s, false
		}
		rest := s[len(id):]
		label, shape, has := "", "rect", false
		for _, o := range openers {
			if !strings.HasPrefix(rest, o) {
				continue
			}
			body := rest[len(o):]
			end := -1
			var cl string
			if strings.HasPrefix(strings.TrimSpace(body), `"`) { // do not fall for a closing bracket inside a quoted text
				q := strings.Index(body, `"`)
				if r := strings.Index(body[q+1:], `"`); r >= 0 {
					for _, c := range closers[o] {
						if k := strings.Index(body[q+r+2:], c); k >= 0 && (end < 0 || q+r+2+k < end) {
							end, cl = q+r+2+k, c
						}
					}
				}
			} else {
				for _, c := range closers[o] {
					if k := strings.Index(body, c); k >= 0 && (end < 0 || k < end) {
						end, cl = k, c
					}
				}
			}
			if end < 0 {
				return "", s, false
			}
			label, shape, has, rest = mmLabel(body[:end]), orElse(mmShapes[o], "rect"), true, body[end+len(cl):]
			break
		}
		rest = classRe.ReplaceAllString(rest, "")
		k, ok := index[id]
		if !ok {
			k = len(in.Nodes)
			index[id] = k
			in.Nodes = append(in.Nodes, diagramNode{ID: prefix + id, Label: id, Shape: "rect"})
		}
		if has {
			in.Nodes[k].Label, in.Nodes[k].Shape = orElse(label, id), shape
		}
		if len(lanes) > 0 && in.Nodes[k].Lane == "" {
			in.Nodes[k].Lane = lanes[len(lanes)-1]
		}
		return id, rest, true
	}
	group := func(s string) ([]string, string, bool) { // a & b & c
		var ids []string
		for {
			id, rest, ok := node(strings.TrimSpace(s))
			if !ok {
				return nil, s, false
			}
			ids, s = append(ids, id), strings.TrimSpace(rest)
			if !strings.HasPrefix(s, "&") {
				return ids, s, true
			}
			s = s[1:]
		}
	}
	for _, raw := range lines {
		for _, l := range strings.Split(raw, ";") {
			l = strings.TrimSpace(l)
			low := strings.ToLower(l)
			switch {
			case l == "":
				continue
			case strings.HasPrefix(low, "subgraph"):
				t := strings.TrimSpace(l[len("subgraph"):])
				if _, b, ok := strings.Cut(t, "["); ok && strings.HasSuffix(b, "]") {
					t = b[:len(b)-1]
				}
				lanes = append(lanes, orElse(mmLabel(t), "kulvar"))
				continue
			case low == "end":
				if len(lanes) > 0 {
					lanes = lanes[:len(lanes)-1]
				}
				continue
			case slices.ContainsFunc(skipFlows, func(p string) bool { return strings.HasPrefix(low, strings.ToLower(p)) }):
				continue
			}
			from, rest, ok := group(l)
			if !ok {
				return nil, fmt.Errorf(tr("could not be read: %q"), l)
			}
			for rest != "" {
				var m []string
				label := ""
				if m = inlineRe.FindStringSubmatch(rest); m != nil {
					label = m[3]
					m = []string{m[0], m[1], m[2] + m[4], m[5]}
				} else if m = linkRe.FindStringSubmatch(rest); m == nil {
					return nil, fmt.Errorf(tr("the arrow could not be read: %q"), rest)
				}
				rest = rest[len(m[0]):]
				if p := pipeRe.FindStringSubmatch(rest); p != nil {
					label, rest = p[1], rest[len(p[0]):]
				}
				to, after, ok := group(rest)
				if !ok {
					return nil, fmt.Errorf(tr("the end of the arrow could not be read: %q"), rest)
				}
				for _, a := range from {
					for _, b := range to {
						e := diagramEdge{From: prefix + a, To: prefix + b, Label: mmLabel(label), Dashed: strings.Contains(m[2], ".")}
						if m[3] == "" {
							e.Head = "none"
						}
						if m[1] == "<" {
							e.Tail = "arrow"
						}
						in.Edges = append(in.Edges, e)
					}
				}
				from, rest = to, strings.TrimSpace(after)
			}
		}
	}
	if len(in.Nodes) == 0 {
		return nil, errors.New(tr("there is no box"))
	}
	return in, nil
}

var (
	seqMsgRe  = regexp.MustCompile(`^(.+?)\s*(<<-->>|<<->>|-->>|->>|--x|-x|--\)|-\)|-->|->)\s*[+-]?\s*(.+?)\s*:(.*)$`)
	seqNoteRe = regexp.MustCompile(`(?i)^note\s+(?:over|left of|right of)\s+([^:]+):(.*)$`)
	seqPartRe = regexp.MustCompile(`(?i)^(?:participant|actor)\s+(.+?)(?:\s+as\s+(.+))?$`)
)

func seqFrom(lines []string, prefix string) (*sequenceIn, error) {
	in := &sequenceIn{ID: strings.TrimSuffix(prefix, "-")}
	ids := map[string]string{}
	part := func(name, label string) string {
		name = strings.TrimSpace(name)
		if id, ok := ids[name]; ok {
			if label != "" {
				in.Participants[slices.IndexFunc(in.Participants, func(p seqPart) bool { return p.ID == id })].Label = mmLabel(label)
			}
			return id
		}
		id := prefix + strings.Trim(notIdent.ReplaceAllString(name, "_"), "_")
		for k := 2; slices.ContainsFunc(in.Participants, func(p seqPart) bool { return p.ID == id }); k++ {
			id = fmt.Sprintf("%s%s_%d", prefix, notIdent.ReplaceAllString(name, "_"), k)
		}
		ids[name] = id
		in.Participants = append(in.Participants, seqPart{ID: id, Label: orElse(mmLabel(label), name)})
		return id
	}
	var blocks []bool // open blocks: true = a frame of ours, false = skipped (rect, box, critical …)
	for _, l := range lines {
		low := strings.ToLower(l)
		word, rest, _ := strings.Cut(l, " ")
		rest = strings.TrimSpace(rest)
		switch w := strings.ToLower(word); {
		case seqPartRe.MatchString(l):
			m := seqPartRe.FindStringSubmatch(l)
			part(m[1], m[2])
		case w == "loop" || w == "alt" || w == "opt" || w == "par":
			in.Steps, blocks = append(in.Steps, seqStep{Kind: w, Label: mmLabel(rest)}), append(blocks, true)
		case w == "critical" || w == "break":
			in.Steps, blocks = append(in.Steps, seqStep{Kind: "opt", Label: mmLabel(w + " " + rest)}), append(blocks, true)
		case w == "rect" || w == "box":
			blocks = append(blocks, false)
		case w == "else" || w == "and" || w == "option":
			in.Steps = append(in.Steps, seqStep{Kind: "else", Label: mmLabel(rest)})
		case low == "end":
			if n := len(blocks); n > 0 {
				if blocks[n-1] {
					in.Steps = append(in.Steps, seqStep{Kind: "end"})
				}
				blocks = blocks[:n-1]
			}
		case seqNoteRe.MatchString(l):
			m := seqNoteRe.FindStringSubmatch(l)
			who := strings.Split(m[1], ",")
			s := seqStep{Kind: "note", From: part(who[0], ""), Label: mmLabel(m[2])}
			if len(who) > 1 {
				s.To = part(who[1], "")
			}
			in.Steps = append(in.Steps, s)
		case seqMsgRe.MatchString(l):
			m := seqMsgRe.FindStringSubmatch(l)
			in.Steps = append(in.Steps, seqStep{From: part(m[1], ""), To: part(m[3], ""), Label: mmLabel(m[4]), Reply: strings.HasPrefix(m[2], "--")})
		case slices.Contains([]string{"activate", "deactivate", "autonumber", "title", "create", "destroy", "links", "link", "accTitle:", "accDescr:"}, w):
		default:
			return nil, fmt.Errorf(tr("could not be read: %q"), l)
		}
	}
	if len(in.Participants) == 0 {
		return nil, errors.New(tr("there is no participant"))
	}
	return in, nil
}

var (
	erRelRe    = regexp.MustCompile(`^([\p{L}\p{N}_-]+)\s*([|}][|o])(--|\.\.)([|o][|{])\s*([\p{L}\p{N}_-]+)\s*:?\s*(.*)$`)
	erEntityRe = regexp.MustCompile(`^([\p{L}\p{N}_-]+)(?:\s*\[[^\]]*\])?\s*\{(.*)$`)
	erLeftOf   = map[string]string{"||": "one", "|o": "zero-one", "}|": "many", "}o": "zero-many"}
	erRightOf  = map[string]string{"||": "one", "o|": "zero-one", "|{": "many", "o{": "zero-many"}
)

func erFrom(lines []string, prefix string) (*diagramIn, error) {
	in := &diagramIn{ID: strings.TrimSuffix(prefix, "-"), Direction: "right"}
	index := map[string]int{}
	table := func(name string) string {
		if _, ok := index[name]; !ok {
			index[name] = len(in.Nodes)
			in.Nodes = append(in.Nodes, diagramNode{ID: prefix + name, Label: name, Shape: "table"})
		}
		return prefix + name
	}
	// "NAME { type column" or "… }" may be on the same line: every piece on a line of its own
	var split []string
	for _, l := range lines {
		if m := erEntityRe.FindStringSubmatch(l); m != nil && !erRelRe.MatchString(l) {
			split, l = append(split, m[1]+" {"), strings.TrimSpace(m[2])
		}
		if rest, ok := strings.CutSuffix(l, "}"); ok && !erRelRe.MatchString(l) {
			if rest = strings.TrimSpace(rest); rest != "" {
				split = append(split, rest)
			}
			l = "}"
		}
		if l != "" {
			split = append(split, l)
		}
	}
	open := ""
	for _, l := range split {
		switch {
		case open != "" && l == "}":
			open = ""
		case open != "":
			f := strings.Fields(l)
			if len(f) < 2 {
				continue
			}
			col := f[1] + " " + f[0]
			var keys []string
			for _, w := range f[2:] {
				if strings.HasPrefix(w, `"`) {
					break
				}
				keys = append(keys, strings.Trim(w, ","))
			}
			if len(keys) > 0 {
				col += " " + strings.Join(keys, "|")
			}
			n := &in.Nodes[index[open]]
			n.Columns = append(n.Columns, col)
		case erEntityRe.MatchString(l):
			open = erEntityRe.FindStringSubmatch(l)[1]
			table(open)
		case erRelRe.MatchString(l):
			m := erRelRe.FindStringSubmatch(l)
			in.Edges = append(in.Edges, diagramEdge{From: table(m[1]), To: table(m[5]), Tail: erLeftOf[m[2]], Head: erRightOf[m[4]], Dashed: m[3] == "..", Label: mmLabel(m[6])})
		default:
			if f := strings.Fields(l); len(f) == 1 && flowIDRe.MatchString(f[0]) {
				table(f[0])
				continue
			}
			return nil, fmt.Errorf(tr("could not be read: %q"), l)
		}
	}
	if len(in.Nodes) == 0 {
		return nil, errors.New(tr("there is no table"))
	}
	return in, nil
}

// importMermaid turns the text into elements to draw (top left corner x, y); the elements are the user's, the window adds them.
func importMermaid(text string, x, y float64) ([]Element, string, error) {
	parsed, err := fromMermaid(text)
	if err != nil {
		return nil, "", err
	}
	var ops []Op
	var info string
	switch in := parsed.(type) {
	case *diagramIn:
		in.X, in.Y = &x, &y
		ops, _, info, err = buildDiagram(*in, nil)
	case *sequenceIn:
		in.X, in.Y = &x, &y
		ops, _, info, err = buildSequence(*in, nil)
	}
	if err != nil {
		return nil, "", err
	}
	var els []Element
	for _, op := range ops {
		if e, ok := op["element"].(Element); ok && op["op"] == "put" {
			els = append(els, e)
		}
	}
	return els, info, nil
}

// POST /api/mermaid {elements} → {text, kind}: Mermaid of the selection (or the board).
func (a *API) mermaidOut(w http.ResponseWriter, r *http.Request) {
	var in struct{ Elements []Element }
	if err := readJSON(r, 8<<20, &in); err != nil {
		writeErr(w, err)
		return
	}
	text, kind := toMermaid(in.Elements)
	writeJSON(w, 200, map[string]string{"text": text, "kind": kind})
}

// POST /api/mermaid/import {text, x, y} → {elements, info}: the window adds them as its own operation (Ctrl+Z takes it back).
func (a *API) mermaidIn(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Text string
		X, Y float64
	}
	if err := readJSON(r, 1<<20, &in); err != nil {
		writeErr(w, err)
		return
	}
	els, info, err := importMermaid(in.Text, in.X, in.Y)
	if err != nil {
		writeErr(w, fmt.Errorf("Mermaid: %w", err))
		return
	}
	writeJSON(w, 200, map[string]any{"elements": els, "info": info})
}
