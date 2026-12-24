package main

// Select and ask: the user selects elements on the board or lines in the editor and asks "what is this, why?".
// The server collects the evidence for the answer itself (no tokens): who made it, when and on which request
// (board journal + chat), what was said meanwhile, how Claude read it, knowledge links, connected arrows;
// for code the commit history (git log -L), the Claude step that wrote an uncommitted line, plan boxes linked
// to the code, the note on the file, definitions and their callers. The window shows it on the "Why" card;
// "Ask Claude" sends the question to the chat with this evidence; Claude Code gets the same with the why tool.

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type whyIn struct {
	Board string   `json:"board" jsonschema:"board id"`
	IDs   []string `json:"ids,omitempty" jsonschema:"elements asked about; left out, those the user selected"`
	File  string   `json:"file,omitempty" jsonschema:"code file, relative to the code folder (instead of elements)"`
	Lines string   `json:"lines,omitempty" jsonschema:"lines, with file, e.g. 120-160"`
}

// whyRow is one line of evidence. Kind: what | made | edit | ask | said | read | link | arrow | group | source | code |
// note | commit | claude | unsaved | box | def | caller | callee.
type whyRow struct {
	Kind  string    `json:"kind"`
	Text  string    `json:"text"`
	Time  time.Time `json:"time,omitzero"`
	ID    string    `json:"id,omitempty"` // element the line is about
	File  string    `json:"file,omitempty"`
	From  int       `json:"from,omitempty"`
	To    int       `json:"to,omitempty"`
	Board string    `json:"board,omitempty"` // box on another board
	URL   string    `json:"url,omitempty"`   // kaynak (sources.go)
}

type whyResult struct {
	Title string   `json:"title"`
	Rows  []whyRow `json:"rows"`
	Text  string   `json:"text"` // the form for Claude
}

const (
	whyMaxElements = 8
	whyMaxRows     = 60
	whyHistory     = 5 // commit history
)

// Why is the evidence for the selection. chat: chat log of the board (who did what on which request).
func (s *Store) Why(brain *Brain, in whyIn) (whyResult, error) {
	v, err := s.Get(in.Board)
	if err != nil {
		return whyResult{}, err
	}
	chat := s.chatEntries(in.Board)
	var res whyResult
	add := func(r whyRow) {
		if len(res.Rows) < whyMaxRows {
			res.Rows = append(res.Rows, r)
		}
	}
	if in.File != "" {
		a, z := parseLines(in.Lines)
		res.Title = codeRefOr(in.File, a, z)
		if err := s.whyCode(v, in.File, a, z, chat, "", add); err != nil {
			return res, err
		}
		res.Text = whyText(res)
		return res, nil
	}
	ids := in.IDs
	if len(ids) == 0 {
		ids = v.Selection
	}
	if len(ids) == 0 {
		return res, errors.New(tr("there is nothing to ask about: select an element or give a file"))
	}
	byID := map[string]Element{}
	for _, e := range v.Elements {
		byID[str(e, "id")] = e
	}
	var names []string
	journal := s.readJournal(in.Board)
	m, _ := brain.BoardMapFor(in.Board, "")
	for i, id := range ids {
		if i == whyMaxElements {
			add(whyRow{Kind: "what", Text: fmt.Sprintf(tr("and %d more elements"), len(ids)-i)})
			break
		}
		e, ok := byID[id]
		if !ok {
			add(whyRow{Kind: "what", ID: id, Text: id + tr(": not on the board (may have been deleted)")})
			continue
		}
		name := elementName(e)
		names = append(names, name)
		s.whyElement(v, e, name, byID, journal, chat, m, add)
	}
	res.Title = whyTitle(names, len(ids))
	res.Text = whyText(res)
	return res, nil
}

func whyTitle(names []string, n int) string {
	switch {
	case n == 1 && len(names) == 1:
		return names[0]
	case len(names) > 0:
		return fmt.Sprintf(tr("%d elements: %s"), n, gist(strings.Join(names, ", "), 80))
	}
	return fmt.Sprintf(tr("%d elements"), n)
}

// elementName is the short name of an element: its text, else its type.
func elementName(e Element) string {
	t := str(e, "label")
	if t == "" {
		t = str(e, "text")
	}
	t = strings.Join(strings.Fields(t), " ")
	if t == "" {
		return str(e, "type") + " " + str(e, "id")
	}
	return "“" + gist(t, 60) + "”"
}

func (s *Store) whyElement(v BoardView, e Element, name string, byID map[string]Element, journal []journalEntry, chat []ChatEntry, m *BoardMap, add func(whyRow)) {
	id := str(e, "id")
	what := str(e, "type")
	if sh := str(e, "shape"); sh != "" {
		what += " (" + sh + ")"
	}
	who := tr("the user")
	if str(e, "author") == "claude" {
		who = "Claude"
	}
	add(whyRow{Kind: "what", ID: id, Text: fmt.Sprintf(tr("%s · %s · drawn by %s"), name, what, who)})

	// board journal: first and last touch
	var first, last *journalEntry
	for i := range journal {
		if slices.Contains(journal[i].IDs, id) {
			if first == nil {
				first = &journal[i]
			}
			last = &journal[i]
		}
	}
	if first != nil {
		add(whyRow{Kind: "made", ID: id, Time: first.Time, Text: fmt.Sprintf(tr("%s added it"), byName(first.By))})
		if first.By == "claude" {
			if ask, at := requestBefore(chat, first.Time); ask != "" {
				add(whyRow{Kind: "ask", ID: id, Time: at, Text: tr("your request: ") + gist(ask, 220)})
			}
		}
		if last != first {
			add(whyRow{Kind: "edit", ID: id, Time: last.Time, Text: byName(last.By) + tr(" changed it last")})
		}
	}
	for _, sp := range v.Speech {
		if slices.Contains(sp.Elements, id) || slices.Contains(sp.Pointed, id) {
			add(whyRow{Kind: "said", ID: id, Time: sp.Time, Text: tr("what you said: ") + gist(sp.Text, 200)})
		}
	}
	if m != nil {
		for _, r := range m.Reading {
			if slices.Contains(r.Elements, id) {
				t := tr("Claude read it like this: ") + r.Text
				if m.Confirmed {
					t += tr(" (✓ you confirmed)")
				}
				add(whyRow{Kind: "read", ID: id, Text: t})
			}
		}
		for _, l := range m.Links {
			if slices.Contains(l.Elements, id) {
				t := fmt.Sprintf(tr("knowledge link: %s → %s → %s"), l.From, l.Verb, l.To)
				if l.Confirmed != nil {
					t += " ✓"
				}
				add(whyRow{Kind: "link", ID: id, Text: t})
			}
		}
	}
	// connected arrows: what is tied to what
	n := 0
	for _, a := range v.Elements {
		if str(a, "type") != "arrow" || n == 6 {
			continue
		}
		from, to := str(a, "from"), str(a, "to")
		other, dir := "", ""
		switch id {
		case from:
			other, dir = to, "→"
		case to:
			other, dir = from, "←"
		default:
			continue
		}
		o, ok := byID[other]
		if !ok {
			continue
		}
		t := dir + " " + elementName(o)
		if l := str(a, "label"); l != "" {
			t += " (" + gist(l, 40) + ")"
		}
		add(whyRow{Kind: "arrow", ID: id, Text: t})
		n++
	}
	// research with sources: the sources of the claim and whether the quote was found on the page
	if srcs, _ := e["sources"].([]any); len(srcs) > 0 {
		for _, raw := range srcs {
			src, _ := raw.(map[string]any)
			if src == nil {
				continue
			}
			t := tr("source: ")
			if title := str(src, "title"); title != "" {
				t += title + " — "
			}
			t += "“" + str(src, "quote") + "”"
			switch str(src, "check") {
			case "ok":
				t += tr(" ✓ the quote is on the page")
			case "missing":
				t += tr(" · the quote was not found on the page")
			case "unreachable":
				t += tr(" · the page could not be opened (") + str(src, "why") + ")"
			}
			add(whyRow{Kind: "source", ID: id, URL: str(src, "url"), Text: t})
		}
	} else if e["claim"] == true {
		add(whyRow{Kind: "source", ID: id, Text: tr("claim without a source: Claude gave none for it")})
	}
	if g := str(e, "group"); g != "" {
		add(whyRow{Kind: "group", ID: id, Text: fmt.Sprintf(tr("part of the “%s” drawing"), g)})
	}
	if st := str(e, "status"); st != "" {
		add(whyRow{Kind: "group", ID: id, Text: tr("status: ") + st})
	}
	// if it is linked to code, the history of the code too
	file, a, z := "", 0, 0
	if c, ok := e["code"].(map[string]any); ok {
		file, _ = c["file"].(string)
		a, z = linkLines(c)
		// if the code moved, its place today (like the </> tag on the board)
		st := checkLink(s.ProjectRoot(v.Project), c)
		switch st.State {
		case "moved", "changed":
			if st.Lines[0] > 0 {
				a, z = st.Lines[0], st.Lines[1]
			}
			if st.State == "changed" {
				add(whyRow{Kind: "group", ID: id, Text: tr("the linked code changed after the box was drawn")})
			}
		case "missing":
			add(whyRow{Kind: "group", ID: id, Text: tr("the linked code is gone: ") + codeRef(file, a, z)})
			file = ""
		}
	} else if f := str(e, "file"); f != "" { // a show_work box
		file = f
	}
	if file != "" {
		_ = s.whyCode(v, file, a, z, chat, id, add)
	}
}

func byName(by string) string {
	if by == "claude" {
		return "Claude"
	}
	return tr("you")
}

// requestBefore is the last message the user wrote in the chat before t (within 12 hours).
func requestBefore(chat []ChatEntry, t time.Time) (string, time.Time) {
	for i := len(chat) - 1; i >= 0; i-- {
		c := chat[i]
		if c.Role != "user" || c.Time.After(t.Add(time.Second)) {
			continue
		}
		if t.Sub(c.Time) > 12*time.Hour {
			break
		}
		return strings.Join(strings.Fields(c.Text), " "), c.Time
	}
	return "", time.Time{}
}

// whyCode is the evidence for a range of a file. a = 0: the whole file. id: the element the lines are about.
func (s *Store) whyCode(v BoardView, file string, a, z int, chat []ChatEntry, id string, add func(whyRow)) error {
	root := s.ProjectRoot(v.Project)
	if root == "" {
		if id == "" {
			return errors.New(tr("the project of this board is not linked to a code folder"))
		}
		return nil
	}
	fv, err := s.FileView(v.ID, file, chat)
	if err != nil {
		if id == "" {
			return err
		}
		return nil
	}
	rel := fv.File
	if a <= 0 || a > len(fv.Lines) {
		a, z = 1, len(fv.Lines)
	}
	z = min(max(z, a), len(fv.Lines))
	add(whyRow{Kind: "code", ID: id, File: rel, From: a, To: z, Text: codeRefOr(rel, a, z)})
	if note := s.CodeNotes(v.Project)[rel]; note != "" {
		add(whyRow{Kind: "note", ID: id, File: rel, Text: tr("note on the file: ") + note})
	}
	// uncommitted lines: Claude's step, or the writer is not known yet
	unsaved, steps := 0, map[int]bool{}
	for _, b := range fv.Blame {
		if b.To < a || b.From > z || b.Rev != "" {
			continue
		}
		if b.Step > 0 && !steps[b.Step] {
			steps[b.Step] = true
			t := tr("written by Claude, not committed: ") + b.Text
			if ask, _ := requestBefore(chat, b.Time); ask != "" {
				t += tr(" · your request: ") + gist(ask, 160)
			}
			add(whyRow{Kind: "claude", ID: id, Time: b.Time, File: rel, From: max(a, b.From), To: min(z, b.To), Text: t})
			continue
		}
		if b.Step == 0 {
			unsaved += min(z, b.To) - max(a, b.From) + 1
		}
	}
	if unsaved > 0 {
		add(whyRow{Kind: "unsaved", ID: id, File: rel, Text: fmt.Sprintf(tr("%d lines not committed yet"), unsaved)})
	}
	for _, c := range lineHistory(root, rel, a, z) {
		add(c)
	}
	s.whyBoxes(v.Project, rel, a, z, id, add)
	s.whyDefs(v.ID, rel, a, z, id, add)
	return nil
}

var logLine = regexp.MustCompile(`^([0-9a-f]{7,})\x1f([^\x1f]*)\x1f(\d+)\x1f(.*)$`)

// lineHistory are the last commits that changed the lines (git log -L), newest first.
func lineHistory(root, rel string, a, z int) []whyRow {
	out, err := gitRun(root, "log", "-L", fmt.Sprintf("%d,%d:%s", a, z, rel), "-s", "-n", strconv.Itoa(whyHistory), "--format=%h%x1f%an%x1f%at%x1f%s")
	if err != nil {
		return nil
	}
	var rows []whyRow
	for _, l := range strings.Split(out, "\n") {
		m := logLine.FindStringSubmatch(strings.TrimSpace(l))
		if m == nil {
			continue
		}
		at, _ := strconv.ParseInt(m[3], 10, 64)
		rows = append(rows, whyRow{Kind: "commit", Time: time.Unix(at, 0), File: rel, Text: fmt.Sprintf("%s %s: %s", m[1], m[2], m[4])})
	}
	return rows
}

// whyBoxes are plan boxes and "what I did" boxes on the project's boards linked to these lines.
func (s *Store) whyBoxes(project, rel string, a, z int, skip string, add func(whyRow)) {
	n := 0
	for _, bi := range s.List() {
		if bi.Project != project {
			continue
		}
		bv, err := s.Get(bi.ID)
		if err != nil {
			continue
		}
		for _, e := range bv.Elements {
			if n == 6 {
				return
			}
			id := str(e, "id")
			if id == skip {
				continue
			}
			file, la, lz := "", 0, 0
			if c, ok := e["code"].(map[string]any); ok {
				file, _ = c["file"].(string)
				la, lz = linkLines(c)
			} else {
				file = str(e, "file")
			}
			if file != rel || (la > 0 && (lz < a || la > z)) {
				continue
			}
			label := strings.Join(strings.Fields(str(e, "label")), " ")
			if label == "" {
				continue
			}
			add(whyRow{Kind: "box", Board: bi.ID, ID: id, File: rel, From: la, To: lz, Text: fmt.Sprintf("%s (%s)", gist(label, 160), bi.Title)})
			n++
		}
	}
}

// whyDefs are the definitions in the lines, their callers and what they call (call graph of trace.go).
func (s *Store) whyDefs(board, rel string, a, z int, id string, add func(whyRow)) {
	g, err := s.CallGraph(board)
	if err != nil {
		return
	}
	var defs []*fnNode
	for _, n := range g.nodes {
		if n.File == rel && n.Kind != "route" && n.From <= z && n.To >= a && n.To-n.From < 2000 {
			defs = append(defs, n)
		}
	}
	slices.SortFunc(defs, func(x, y *fnNode) int { return x.From - y.From })
	if len(defs) > 4 {
		defs = defs[:4]
	}
	for _, d := range defs {
		add(whyRow{Kind: "def", ID: id, File: d.File, From: d.From, To: d.To, Text: d.Name})
		k := 0
		for _, c := range g.callers([]string{g.key(d)}) {
			n := g.nodes[c]
			if n == nil || k == 5 {
				continue
			}
			e := g.edge(c, g.key(d))
			add(whyRow{Kind: "caller", ID: id, File: n.File, From: max(e.Line, n.From), To: max(e.Line, n.From), Text: tr("called by: ") + n.Name})
			k++
		}
		k = 0
		for _, e := range g.out[g.key(d)] {
			n := g.nodes[e.To]
			if n == nil || n.File == "" && n.Kind != "claude" || k == 5 {
				continue
			}
			add(whyRow{Kind: "callee", ID: id, File: n.File, From: n.From, To: n.To, Text: tr("calls: ") + n.Name})
			k++
		}
	}
}

// key is the key of the node in the graph.
func (g *callGraph) key(n *fnNode) string {
	if n.ID != "" {
		return n.ID
	}
	for k, v := range g.nodes {
		if v == n {
			return k
		}
	}
	return ""
}

func codeRefOr(file string, a, z int) string {
	if a <= 0 {
		return file
	}
	return codeRef(file, a, z)
}

var linesArg = regexp.MustCompile(`^(\d+)(?:\s*-\s*(\d+))?$`)

func parseLines(s string) (int, int) {
	m := linesArg.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, 0
	}
	a, _ := strconv.Atoi(m[1])
	z := a
	if m[2] != "" {
		z, _ = strconv.Atoi(m[2])
	}
	if z < a {
		a, z = z, a
	}
	return a, z
}

// whyText is the form for Claude: a heading per element, the evidence below it.
func whyText(res whyResult) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "SELECTION: %s\n", res.Title)
	for _, r := range res.Rows {
		ind := "  - "
		if r.Kind == "what" || r.Kind == "code" && r.ID == "" {
			ind = "• "
		}
		t := r.Text
		if r.File != "" && r.Kind != "code" && r.From > 0 {
			t += " [" + codeRef(r.File, r.From, r.To) + "]"
		}
		if r.URL != "" {
			t += " <" + r.URL + ">"
		}
		if !r.Time.IsZero() {
			t += " · " + r.Time.Local().Format(dateForm("2 Jan 15:04", "02.01 15:04"))
		}
		sb.WriteString(ind + t + "\n")
	}
	if len(res.Rows) == 0 {
		sb.WriteString("  (no evidence found)\n")
	}
	return sb.String()
}

// readJournal is the board journal (oldest first; .old before it).
func (s *Store) readJournal(board string) []journalEntry {
	var out []journalEntry
	for _, p := range []string{s.journalPath(board) + ".old", s.journalPath(board)} {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			var e journalEntry
			if json.Unmarshal(sc.Bytes(), &e) == nil {
				out = append(out, e)
			}
		}
		f.Close()
	}
	return out
}

// chatEntries is the part of the board's chat log shown on screen (the API history is not read).
func (s *Store) chatEntries(board string) []ChatEntry {
	data, err := os.ReadFile(filepath.Join(s.dir, "chats", board+".json"))
	if err != nil {
		return nil
	}
	var cf struct {
		Display []ChatEntry `json:"display"`
	}
	_ = json.Unmarshal(data, &cf)
	return cf.Display
}

// noteMessage: the user left a note (N) on the board: a question or a request to Claude. The answer also stays as a note next to it.
func noteMessage(board, id, note string) (text, shown string) {
	q := strings.TrimSpace(note)
	text = q + fmt.Sprintf("\n\n[note — the user left this on the board as a note (element %s). If it is a question answer it, if a request do it; "+
		"keep the answer short and also leave it next to the note with add_comment(board:%q, target:%q)]", id, board, id)
	return text, q + tr("\n↳ note on the board")
}

// askMessage is Select and ask: the user's question + the evidence for the selection (for Claude) and what the chat shows.
// If the selection is an element on the board the answer also stays next to it as a note (add_comment): it shows on the board even with the chat closed.
func askMessage(board, question string, res whyResult) (text, shown string) {
	q := strings.TrimSpace(question)
	text = q + "\n\n[selection — the user selected these and asks about them; the evidence is from the server, base your answer on it]\n" + res.Text
	for _, r := range res.Rows {
		if r.Kind == "what" && r.ID != "" {
			text += fmt.Sprintf("Keep the answer short and also leave it as a note next to the element with add_comment(board:%q, target:%q).\n", board, r.ID)
			break
		}
	}
	return text, q + tr("\n↳ selection: ") + res.Title
}

func whyTool(store *Store, brain *Brain, in whyIn) (toolOut, error) {
	defer relax()
	res, err := store.Why(brain, in)
	if err != nil {
		return toolOut{}, err
	}
	return toolOut{Text: res.Text + "This is evidence: base your answer on it; if the reason is not clear say that you are guessing."}, nil
}

// whyHandler GET …/why?ids=a,b or ?file=&lines=: the Why card of the window.
func (a *API) whyHandler(w http.ResponseWriter, r *http.Request) {
	defer relax()
	q := r.URL.Query()
	in := whyIn{Board: r.PathValue("id"), File: q.Get("file"), Lines: q.Get("lines")}
	if ids := q.Get("ids"); ids != "" {
		in.IDs = strings.Split(ids, ",")
	}
	res, err := a.store.Why(a.brain, in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
