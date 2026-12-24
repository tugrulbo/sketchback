package main

// "What I did": when the work is done Claude gives the changed files with their reasons (show_work). The server finds from git which file
// changed how much, names files that were not explained and draws it on the board: a column per part (server / window / tests), box =
// file, linked to the largest change in the code. Selecting a box and pressing "Show code" in the window opens the code card
// (CodeView: lines + what changed in that work). All of it is code, no tokens; git must be installed on the computer.

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type workFile struct {
	File  string `json:"file" jsonschema:"file, relative to the code folder (as git writes it: cli.go, src/chat.js)"`
	Why   string `json:"why" jsonschema:"WHY it changed, short, in words the user understands and in their language (e.g. 'Brings the permission requests of Claude Code to the chat as cards'); write what it is good for, not what you did"`
	Part  string `json:"part,omitempty" jsonschema:"which part: name of the column (e.g. Server, Window, Tests, Docs); files of the same part go below each other"`
	Lines string `json:"lines,omitempty" jsonschema:"lines the box is linked to (e.g. 120-160); left out, the largest change in the file"`
}

type workIn struct {
	Board   string     `json:"board" jsonschema:"board to draw on: the board of the work itself (drawn next to the plan)"`
	ID      string     `json:"id,omitempty" jsonschema:"id of the drawing (default: work); calling again with the same id updates it"`
	Title   string     `json:"title" jsonschema:"name of the work, short (e.g. 'In-app Claude: the Claude Code way')"`
	Summary string     `json:"summary,omitempty" jsonschema:"1-2 sentences: what changed for the user, what they can do now"`
	Since   string     `json:"since,omitempty" jsonschema:"what git compares with: HEAD (default: changes not committed yet), a commit (a2c5f6a) or HEAD~1 (including the last commit)"`
	Root    string     `json:"root,omitempty" jsonschema:"full path of the code folder; needed only if the project is not linked to a folder yet"`
	Files   []workFile `json:"files" jsonschema:"every changed file with its reason; the server names files you did not explain"`
	Checks  []string   `json:"checks,omitempty" jsonschema:"checks you ran and their result (e.g. 'go test ✓', 'tried in the window ✓', 'RAM 7.5 MB'); do not write what you did not do"`
}

// fileChange is the change of a file against since; Hunks are the changed line ranges in the new state.
type fileChange struct {
	File    string   `json:"file"`
	Added   int      `json:"added,omitempty"`
	Deleted int      `json:"deleted,omitempty"`
	New     bool     `json:"new,omitempty"`
	Gone    bool     `json:"gone,omitempty"`
	Bin     bool     `json:"bin,omitempty"`
	Hunks   [][2]int `json:"-"`
}

const (
	workCol     = 380.0 // width of a column
	workGap     = 50.0  // between columns
	workFont    = 16.0
	workMaxView = 400 // at most this many lines on the code card
)

func gitRun(root string, args ...string) (string, error) {
	cmd := hidden(exec.Command("git", append([]string{"-C", root, "-c", "core.quotepath=off"}, args...)...))
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return "", fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(string(ee.Stderr)))
		}
		return "", fmt.Errorf(tr("could not run git: %v"), err)
	}
	return string(out), nil
}

var hunkRe = regexp.MustCompile(`^@@ -\d+(?:,\d+)? \+(\d+)(?:,(\d+))? @@`)

// diffHunks takes the changed line ranges of the new side per file from the output of git diff -U0.
func diffHunks(diff string) map[string][][2]int {
	out := map[string][][2]int{}
	file := ""
	for _, l := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(l, "+++ "):
			file = ""
			if p, ok := strings.CutPrefix(strings.TrimSuffix(l[4:], "\t"), "b/"); ok {
				file = p
			}
		case file != "" && strings.HasPrefix(l, "@@"):
			m := hunkRe.FindStringSubmatch(l)
			if m == nil {
				continue
			}
			start, _ := strconv.Atoi(m[1])
			n := 1
			if m[2] != "" {
				n, _ = strconv.Atoi(m[2])
			}
			if n > 0 {
				out[file] = append(out[file], [2]int{start, start + n - 1})
			}
		}
	}
	return out
}

func checkRev(since string) (string, error) {
	if since == "" {
		return "HEAD", nil
	}
	if strings.HasPrefix(since, "-") || strings.ContainsAny(since, " \t\n") {
		return "", fmt.Errorf("since %q: give a commit or a name like HEAD~1", since)
	}
	return since, nil
}

// gitChanges are the changes in the working folder against since, with new untracked files.
func gitChanges(root, since string) ([]fileChange, error) {
	since, err := checkRev(since)
	if err != nil {
		return nil, err
	}
	num, err := gitRun(root, "diff", "--numstat", "--no-renames", "-z", since, "--")
	if err != nil {
		return nil, err
	}
	diff, err := gitRun(root, "diff", "-U0", "--no-renames", "--no-color", "--no-ext-diff", since, "--")
	if err != nil {
		return nil, err
	}
	hunks := diffHunks(diff)
	var out []fileChange
	for _, rec := range strings.Split(num, "\x00") {
		parts := strings.SplitN(rec, "\t", 3)
		if len(parts) != 3 || parts[2] == "" {
			continue
		}
		c := fileChange{File: parts[2], Hunks: hunks[parts[2]]}
		c.Bin = parts[0] == "-"
		c.Added, _ = strconv.Atoi(parts[0])
		c.Deleted, _ = strconv.Atoi(parts[1])
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(c.File))); err != nil {
			c.Gone = true
		}
		out = append(out, c)
	}
	others, err := gitRun(root, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	for _, f := range strings.Split(others, "\x00") {
		if f == "" {
			continue
		}
		c := fileChange{File: f, New: true}
		if b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f))); err == nil && len(b) <= maxCodeFile {
			if bytes.IndexByte(b[:min(len(b), 8000)], 0) >= 0 {
				c.Bin = true
			} else if n := bytes.Count(b, []byte("\n")); len(b) > 0 {
				if b[len(b)-1] != '\n' {
					n++
				}
				c.Added, c.Hunks = n, [][2]int{{1, n}}
			}
		}
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b fileChange) int { return strings.Compare(a.File, b.File) })
	return out, nil
}

// gitTop is the root of the git repository of the folder.
func gitTop(dir string) (string, error) {
	top, err := gitRun(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	return filepath.Clean(filepath.FromSlash(strings.TrimSpace(top))), nil
}

// relFile makes the path Claude wrote relative to the root, with / as separator.
func relFile(root, f string) string {
	f = filepath.FromSlash(strings.TrimSpace(f))
	if filepath.IsAbs(f) {
		if r, err := filepath.Rel(root, f); err == nil {
			f = r
		}
	}
	return strings.TrimPrefix(filepath.ToSlash(filepath.Clean(f)), "./")
}

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

func fileSlug(f string) string {
	return strings.Trim(slugRe.ReplaceAllString(strings.ToLower(f), "-"), "-")
}

// biggestHunk is the range the box is linked to: the largest change, only its start if it is very long.
func biggestHunk(h [][2]int) (int, int) {
	best := -1
	for i, r := range h {
		if best < 0 || r[1]-r[0] > h[best][1]-h[best][0] {
			best = i
		}
	}
	if best < 0 {
		return 0, 0
	}
	from, to := h[best][0], h[best][1]
	return from, min(to, from+maxCodeLines-1)
}

func changeText(c fileChange) string {
	switch {
	case c.Gone:
		return fmt.Sprintf(tr("deleted −%d"), c.Deleted)
	case c.Bin && c.New:
		return tr("new (binary)")
	case c.Bin:
		return tr("binary file")
	case c.New:
		return fmt.Sprintf(tr("new +%d"), c.Added)
	}
	return fmt.Sprintf("+%d −%d", c.Added, c.Deleted)
}

// buildWork builds the "what I did" drawing. link ties a box to the code (makeLink).
func buildWork(in workIn, existing []Element, changes []fileChange, root string, link func(ref string) (map[string]any, error)) ([]Op, []string, string, error) {
	gid := in.ID
	if gid == "" {
		gid = "work"
	}
	if strings.TrimSpace(in.Title) == "" {
		return nil, nil, "", fmt.Errorf("title is required")
	}
	byFile := map[string]fileChange{}
	for _, c := range changes {
		byFile[c.File] = c
	}
	type box struct {
		file, why, part, lines string
		c                      fileChange
		known                  bool
	}
	var boxes []box
	var notChanged, unexplained []string
	seen := map[string]bool{}
	for _, f := range in.Files {
		rel := relFile(root, f.File)
		if seen[rel] {
			continue
		}
		seen[rel] = true
		c, ok := byFile[rel]
		if !ok {
			notChanged = append(notChanged, rel)
			continue
		}
		boxes = append(boxes, box{file: rel, why: strings.TrimSpace(f.Why), part: strings.TrimSpace(f.Part), lines: f.Lines, c: c, known: true})
	}
	// A file named in an earlier "what I did" drawing on the same board comes up again because it is not committed yet: it does not belong
	// to this work and is named in a single box (if Claude changed it again in this work it writes it in files, then it is a normal box).
	earlier := map[string]bool{}
	for _, e := range existing {
		if f := str(e, "file"); f != "" && str(e, "group") != gid {
			earlier[f] = true
		}
	}
	var prev []fileChange
	for _, c := range changes {
		switch {
		case seen[c.File]:
		case earlier[c.File]:
			prev = append(prev, c)
		default:
			unexplained = append(unexplained, c.File)
			boxes = append(boxes, box{file: c.File, part: tr("Not explained"), c: c})
		}
	}
	if len(boxes) == 0 {
		return nil, nil, "", fmt.Errorf("no changed file against since %q (given: %s); use since to name the commit the work started from", in.Since, strings.Join(notChanged, ", "))
	}

	var parts []string
	for i := range boxes {
		if boxes[i].part == "" {
			boxes[i].part = tr("Changes")
		}
		if !slices.Contains(parts, boxes[i].part) {
			parts = append(parts, boxes[i].part)
		}
	}
	ox, oy := placeGroup(existing, gid, nil, nil)
	total := float64(len(parts))*workCol + float64(len(parts)-1)*workGap
	added, deleted := 0, 0
	for _, b := range boxes {
		added, deleted = added+b.c.Added, deleted+b.c.Deleted
	}

	keep := map[string]bool{}
	var puts []Op
	var touched []string
	put := func(e Element) {
		e["group"], e["seed"] = gid, 1.0
		keep[str(e, "id")] = true
		touched = append(touched, str(e, "id"))
		puts = append(puts, Op{"op": "put", "element": e})
	}
	y := oy
	put(Element{"id": gid + "-title", "type": "text", "x": ox, "y": y, "text": tr("What I did · ") + strings.TrimSpace(in.Title), "fontSize": 28.0})
	y += 48
	head := fmt.Sprintf(tr("%d files · +%d −%d"), len(boxes), added, deleted)
	if len(prev) > 0 {
		head += fmt.Sprintf(tr(" (plus %d files from earlier work)"), len(prev))
	}
	if since, _ := checkRev(in.Since); since != "HEAD" {
		head += " · " + fmt.Sprintf(tr("since %s"), since)
	}
	if s := strings.TrimSpace(in.Summary); s != "" {
		head = wrapText(s, 18, max(total, 600)) + "\n" + head
	}
	for _, c := range in.Checks {
		if c = strings.TrimSpace(c); c != "" {
			head += "\n" + c
		}
	}
	_, hh := textSize(head, 18)
	put(Element{"id": gid + "-summary", "type": "text", "x": ox, "y": y, "text": head, "fontSize": 18.0, "stroke": "#495057"})
	y += hh + 24

	// what the box colours mean, in one row above the columns
	legend := []struct{ key, color, text string }{
		{"changed", "blue", tr("changed")}, {"new", "green", tr("new file")}, {"gone", "red", tr("deleted")}, {"unexplained", "gray", tr("no reason given")},
	}
	if len(prev) > 0 {
		legend = append(legend, struct{ key, color, text string }{"earlier", "", tr("from earlier work, not committed yet")})
	}
	lx := ox
	put(Element{"id": gid + "-legend", "type": "text", "x": lx, "y": y, "text": tr("Colours:"), "fontSize": 16.0, "stroke": "#868e96"})
	w, _ := textSize(tr("Colours:"), 16)
	lx += w + 14
	for _, l := range legend {
		chip := Element{"id": gid + "-legend-" + l.key, "type": "rect", "x": lx, "y": y + 1, "w": 20.0, "h": 20.0, "fillStyle": "solid",
			"roughness": 0.0, "round": true, "strokeWidth": 1.0}
		if l.color == "" { // the earlier-work box: dashed grey
			chip["stroke"], chip["fill"], chip["strokeStyle"] = palette["gray"][0], "#f8f9fa", "dashed"
		} else {
			chip["stroke"], chip["fill"] = palette[l.color][0], palette[l.color][1]
		}
		put(chip)
		put(Element{"id": gid + "-legend-" + l.key + "-text", "type": "text", "x": lx + 28, "y": y, "text": l.text, "fontSize": 16.0, "stroke": "#495057"})
		w, _ := textSize(l.text, 16)
		lx += 28 + w + 26
	}
	y += 40

	if len(prev) > 0 {
		parts = append(parts, tr("From earlier work"))
	}
	colY := make([]float64, len(parts))
	for k, p := range parts {
		x := ox + float64(k)*(workCol+workGap)
		put(Element{"id": fmt.Sprintf("%s-part-%d", gid, k+1), "type": "rect", "x": x, "y": y, "w": workCol, "h": 40.0, "label": p,
			"fontSize": 18.0, "fill": "#e9ecef", "fillStyle": "solid", "stroke": "#868e96", "labelColor": "#343a40", "roughness": 0.0, "strokeWidth": 1.0})
		colY[k] = y + 56
	}
	var linkErrs []string
	for _, b := range boxes {
		k := slices.Index(parts, b.part)
		why := b.why
		if !b.known {
			why = tr("(not explained)")
		}
		label := b.file + "  ·  " + changeText(b.c)
		if w, _ := textSize(label, workFont); w > workCol-28 && strings.Contains(b.file, "/") { // long path: the folder on a line of its own
			i := strings.LastIndex(b.file, "/")
			label = b.file[:i+1] + "\n" + b.file[i+1:] + "  ·  " + changeText(b.c)
		}
		if why != "" {
			label += "\n" + wrapText(why, workFont, workCol-28)
		}
		_, th := textSize(label, workFont)
		color := "blue"
		switch {
		case !b.known:
			color = "gray"
		case b.c.Gone:
			color = "red"
		case b.c.New:
			color = "green"
		}
		el := Element{"id": gid + "-file-" + fileSlug(b.file), "file": b.file, "type": "rect", "x": ox + float64(k)*(workCol+workGap), "y": colY[k],
			"w": workCol, "h": math.Ceil(th + 24), "label": label, "fontSize": workFont, "align": "left",
			"stroke": palette[color][0], "fill": palette[color][1], "fillStyle": "solid", "roughness": 0.0, "round": true}
		if !b.c.Gone && !b.c.Bin {
			from, to := biggestHunk(b.c.Hunks)
			if b.lines != "" {
				if m := lineRangeRe.FindStringSubmatch(b.lines); m != nil {
					from, _ = strconv.Atoi(m[1])
					to = from
					if m[2] != "" {
						to, _ = strconv.Atoi(m[2])
					}
				}
			}
			if from > 0 && to >= from {
				l, err := link(codeRef(b.file, from, to))
				if err != nil {
					linkErrs = append(linkErrs, err.Error())
				} else if l != nil {
					if since, _ := checkRev(in.Since); since != "HEAD" {
						l["base"] = since
					}
					el["code"] = l
				}
			}
		}
		put(el)
		colY[k] += num(el, "h", 0) + 20
	}
	if len(prev) > 0 {
		k := len(parts) - 1
		label := tr("not committed yet, explained on this board\nin an earlier drawing:")
		for _, c := range prev {
			label += "\n" + c.File + "  ·  " + changeText(c)
		}
		_, th := textSize(label, workFont)
		put(Element{"id": gid + "-earlier", "type": "rect", "x": ox + float64(k)*(workCol+workGap), "y": colY[k], "w": workCol, "h": math.Ceil(th + 24),
			"label": label, "fontSize": workFont, "align": "left", "stroke": palette["gray"][0], "fill": "#f8f9fa", "fillStyle": "solid",
			"roughness": 0.0, "round": true, "strokeStyle": "dashed", "labelColor": "#868e96"})
	}
	ops, gone := dropOld(existing, gid, keep, puts)
	info := fmt.Sprintf("what I did was drawn: %d files, +%d −%d%s", len(boxes), added, deleted, gone)
	if len(prev) > 0 {
		var names []string
		for _, c := range prev {
			names = append(names, c.File)
		}
		info += "\nFROM EARLIER WORK (in one box, not committed): " + strings.Join(names, ", ") + " → if you changed them again in this work add them to files"
	}
	if len(unexplained) > 0 {
		info += "\nNOT EXPLAINED (they are in the grey column): " + strings.Join(unexplained, ", ") + " → add them to files with their reason and call again with the same id"
	}
	if len(notChanged) > 0 {
		info += "\nNOT CHANGED (not drawn): " + strings.Join(notChanged, ", ") + " → if the path is wrong correct it; if the work is in earlier commits give since"
	}
	if len(linkErrs) > 0 {
		info += "\ncould not link to the code: " + strings.Join(linkErrs, "; ")
	}
	return ops, touched, info, nil
}

// workRoot is the project's code folder: the known one, else the git root of the given path (written to the project).
func (s *Store) workRoot(board, given string) (string, error) {
	project := s.projectOf(board)
	if project == "" {
		return "", fmt.Errorf("%w: %s", ErrNoBoard, board)
	}
	if root := s.ProjectRoot(project); root != "" {
		return root, nil
	}
	if given == "" {
		return "", fmt.Errorf("the code folder of the project is not known yet: give its full path with root")
	}
	top, err := gitTop(filepath.Clean(given))
	if err != nil {
		return "", fmt.Errorf("root %q is not a git repository: %v", given, err)
	}
	s.SetProjectRoot(project, top)
	return top, nil
}

// showWork does the work of the show_work tool.
func showWork(store *Store, in workIn) (toolOut, error) {
	v, err := store.Get(in.Board)
	if err != nil {
		return toolOut{}, err
	}
	root, err := store.workRoot(in.Board, in.Root)
	if err != nil {
		return toolOut{}, err
	}
	changes, err := gitChanges(root, in.Since)
	if err != nil {
		return toolOut{}, err
	}
	self := "/" + in.Board + ".json" // the board's own file changes with every drawing: it is not linked to the code
	link := func(ref string) (map[string]any, error) {
		if file, _, _, _ := splitCodeRef(ref); strings.HasSuffix("/"+file, self) {
			return nil, nil
		}
		return store.makeLink(in.Board, ref)
	}
	ops, touched, info, err := buildWork(in, withPencil(v.Elements, v.Pencil), changes, root, link)
	if err != nil {
		return toolOut{}, err
	}
	d, err := store.Draw(in.Board, ops)
	if err != nil {
		return toolOut{}, err
	}
	return textOut("%s · rev %d · source_version %s%s%s", info, d.Rev, d.Version, d.Note, review(d.Elements, touched)), nil
}

// codeView is the code card: where the link points now and every place in the file that changed in that work, with its surroundings (piece by piece).
type codeView struct {
	File    string     `json:"file"`
	State   string     `json:"state"`
	Parts   []codePart `json:"parts"`
	Link    [2]int     `json:"link"`              // lines of the link
	Changed []int      `json:"changed,omitempty"` // numbers of the changed lines (in the visible pieces)
	Base    string     `json:"base"`
	Cut     bool       `json:"cut,omitempty"`     // not all of it fits: the first workMaxView lines
	Removed []codeGone `json:"removed,omitempty"` // deleted lines, in place within the visible pieces (red)
}

// codeGone are lines that were in the base and are gone: they stand before the line numbered Before in the new file (at the end of the file: last line + 1).
type codeGone struct {
	Before int      `json:"before"`
	Lines  []string `json:"lines"`
	More   int      `json:"more,omitempty"` // number of deleted lines that did not fit
}

const maxGone = 40 // deleted lines shown in one place

type codePart struct {
	Start int      `json:"start"` // line number of Lines[0]
	Lines []string `json:"lines"`
}

const codeContext = 3 // lines shown around a change

// CodeView reads the code link of an element on the board. Nothing outside the root is read.
func (s *Store) CodeView(board, id string) (codeView, error) {
	v, err := s.Get(board)
	if err != nil {
		return codeView{}, err
	}
	i := slices.IndexFunc(v.Elements, func(e Element) bool { return str(e, "id") == id })
	if i < 0 {
		return codeView{}, fmt.Errorf("%w: element %s", ErrNoBoard, id)
	}
	m, ok := v.Elements[i]["code"].(map[string]any)
	if !ok {
		return codeView{}, fmt.Errorf(tr("element %s has no code link"), id)
	}
	root := s.ProjectRoot(v.Project)
	st := checkLink(root, m)
	out := codeView{File: str(m, "file"), State: st.State, Link: st.Lines, Base: str(m, "base")}
	if out.Base == "" {
		out.Base = "HEAD"
	}
	if st.State == "missing" {
		return out, nil
	}
	lines, err := readCodeLines(filepath.Join(root, filepath.FromSlash(out.File)))
	if err != nil {
		out.State = "missing"
		return out, nil
	}
	hunks, gone := fileDiff(root, out.File, out.Base, len(lines))
	spans := append([][2]int{st.Lines}, hunks...) // the link first: always visible
	for i := range spans {
		spans[i] = [2]int{max(1, spans[i][0]-codeContext), min(len(lines), spans[i][1]+codeContext)}
	}
	slices.SortFunc(spans, func(a, b [2]int) int { return a[0] - b[0] })
	var merged [][2]int
	for _, s := range spans {
		if n := len(merged); n > 0 && s[0] <= merged[n-1][1]+1 {
			merged[n-1][1] = max(merged[n-1][1], s[1])
		} else if s[0] <= s[1] {
			merged = append(merged, s)
		}
	}
	shown := 0
	for _, m := range merged {
		if shown >= workMaxView {
			out.Cut = true
			break
		}
		if m[1]-m[0]+1 > workMaxView-shown {
			m[1], out.Cut = m[0]+workMaxView-shown-1, true
		}
		out.Parts = append(out.Parts, codePart{Start: m[0], Lines: lines[m[0]-1 : m[1]]})
		shown += m[1] - m[0] + 1
		for _, h := range hunks {
			for n := max(h[0], m[0]); n <= min(h[1], m[1]); n++ {
				out.Changed = append(out.Changed, n)
			}
		}
		for _, g := range gone {
			if g.Before >= m[0] && g.Before <= m[1]+1 {
				out.Removed = append(out.Removed, g)
			}
		}
	}
	return out, nil
}

// fileHunks are the changed line ranges of the file against base; empty without git or a repository.
func fileHunks(root, file, base string, total int) [][2]int {
	hunks, _ := fileDiff(root, file, base, total)
	return hunks
}

// fileDiff are the changed (added) line ranges and the deleted lines with their places. In a new untracked file everything is new and nothing deleted.
func fileDiff(root, file, base string, total int) ([][2]int, []codeGone) {
	base, err := checkRev(base)
	if err != nil {
		return nil, nil
	}
	if tracked, err := gitRun(root, "ls-files", "--", file); err != nil {
		return nil, nil
	} else if strings.TrimSpace(tracked) == "" {
		return [][2]int{{1, total}}, nil
	}
	diff, err := gitRun(root, "diff", "-U0", "--no-color", "--no-ext-diff", base, "--", file)
	if err != nil {
		return nil, nil
	}
	var out [][2]int
	for _, h := range diffHunks(diff) {
		out = append(out, h...)
	}
	return out, diffGone(diff)
}

// diffGone are the deleted lines of a -U0 diff. Header "@@ -a,b +c,d @@": with d = 0 the deleted lines come after c (before c+1),
// otherwise before c, which replaced them.
func diffGone(diff string) []codeGone {
	var out []codeGone
	var cur *codeGone
	for _, l := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(l, "@@"):
			cur = nil
			m := hunkRe.FindStringSubmatch(l)
			if m == nil {
				continue
			}
			c, _ := strconv.Atoi(m[1])
			if m[2] == "0" {
				c++
			}
			out = append(out, codeGone{Before: c})
			cur = &out[len(out)-1]
		case cur != nil && strings.HasPrefix(l, "-"): // the file header (--- a/…) comes before the first @@
			if len(cur.Lines) < maxGone {
				cur.Lines = append(cur.Lines, strings.TrimSuffix(l[1:], "\r"))
			} else {
				cur.More++
			}
		}
	}
	return slices.DeleteFunc(out, func(g codeGone) bool { return len(g.Lines) == 0 })
}
