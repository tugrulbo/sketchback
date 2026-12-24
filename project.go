package main

// Project area (native/area.go): file tree, editor, blame and timeline of a board that has a code folder.
// All of it is code; no tokens. Nothing outside the root is read.

import (
	"bufio"
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	projectMaxFiles = 4000 // most entries in the tree
	projectMaxLines = 6000 // largest file in the editor
	journalMax      = 1 << 20
	stepTextMax     = 6000 // Edit / Write text in the chat log
	stepOutMax      = 4000 // command output
	diffMaxLines    = 3000
)

// ---------- board journal: who, when, which elements ----------

type journalEntry struct {
	Time time.Time `json:"t"`
	By   string    `json:"by"` // user | claude
	IDs  []string  `json:"ids"`
	Add  int       `json:"add,omitempty"`
	Edit int       `json:"edit,omitempty"`
	Del  int       `json:"del,omitempty"`
}

func (s *Store) journalPath(board string) string {
	return filepath.Join(s.dir, "history", board+".jsonl")
}

// journalLocked is called from applyLocked: adds a real change of the board to the journal (sizes written back do not count).
func (s *Store) journalLocked(b *Board, author string, out []Op, added []string, prev []Element) {
	e := journalEntry{Time: time.Now(), By: "user"}
	if author == "claude" {
		e.By = "claude"
	}
	seen := map[string]bool{}
	var gone []string
	whole := false // replace / order: the whole order
	id := func(v string) {
		if v != "" && !seen[v] {
			seen[v] = true
			e.IDs = append(e.IDs, v)
		}
	}
	for _, op := range out {
		switch op["op"] {
		case "put":
			if el, ok := op["element"].(Element); ok {
				id(str(el, "id"))
			} else if m, ok := op["element"].(map[string]any); ok {
				id(str(m, "id"))
			}
		case "update":
			if v, ok := op["id"].(string); ok {
				id(v)
			}
		case "remove":
			if v, ok := op["id"].(string); ok {
				e.Del++
				gone = append(gone, v)
			}
			if list, ok := op["ids"].([]any); ok {
				for _, v := range list {
					if v, ok := v.(string); ok {
						e.Del++
						seen[v] = true
						gone = append(gone, v)
					}
				}
			} else if list, ok := op["ids"].([]string); ok {
				e.Del += len(list)
				gone = append(gone, list...)
			}
		case "replace", "order":
			whole = true
		}
	}
	for _, v := range e.IDs {
		if slices.Contains(added, v) {
			e.Add++
		} else {
			e.Edit++
		}
	}
	if whole && len(e.IDs) == 0 && e.Del == 0 {
		e.Edit = 1 // only the order changed
	}
	if len(e.IDs) == 0 && e.Del == 0 && !whole {
		return
	}
	path := s.journalPath(b.ID)
	if info, err := os.Stat(path); err == nil && info.Size() > journalMax {
		_ = os.Rename(path, path+".old")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	line, _ := json.Marshal(e)
	f.Write(append(line, '\n'))
	f.Close() // the window renews the timeline on the "ops" event (native/area.go)
	s.undoLocked(b, e.Time, prev, append(slices.Clone(e.IDs), gone...), whole)
}

// ---------- earlier state: the elements before every change (a separate file; the timeline does not read it) ----------

// undoEntry is what taking a change back needs: the earlier state of the changed elements (null: not there), their old place, the whole order if needed.
type undoEntry struct {
	Time   time.Time                  `json:"t"`
	Before map[string]json.RawMessage `json:"before,omitempty"`
	At     map[string]int             `json:"at,omitempty"`
	Order  []string                   `json:"order,omitempty"`
	Cut    bool                       `json:"cut,omitempty"` // it was too large and was not kept: before this moment the state is approximate
}

const undoMax = 4 << 20 // over this size the file becomes .old (about the last few hundred changes per board)
const undoEntryMax = 512 << 10

func (s *Store) undoPath(board string) string {
	return filepath.Join(s.dir, "history", board+".undo.jsonl")
}

func (s *Store) undoLocked(b *Board, t time.Time, prev []Element, ids []string, whole bool) {
	old := make(map[string]int, len(prev))
	for i, e := range prev {
		old[str(e, "id")] = i
	}
	u := undoEntry{Time: t, Before: map[string]json.RawMessage{}, At: map[string]int{}}
	if whole {
		for _, e := range b.Elements {
			ids = append(ids, str(e, "id"))
		}
		for _, e := range prev {
			ids = append(ids, str(e, "id"))
			u.Order = append(u.Order, str(e, "id"))
		}
	}
	size := 0
	for _, id := range ids {
		if _, ok := u.Before[id]; ok || id == "" {
			continue
		}
		i, had := old[id]
		if !had {
			u.Before[id] = json.RawMessage("null")
			continue
		}
		raw := marshalElement(prev[i])
		if whole { // keep only what really changed
			if j := indexOf(b.Elements, id); j >= 0 && string(marshalElement(b.Elements[j])) == string(raw) {
				continue
			}
		}
		u.Before[id], u.At[id] = raw, i
		size += len(raw)
	}
	if size > undoEntryMax {
		u = undoEntry{Time: t, Cut: true}
	}
	path := s.undoPath(b.ID)
	if info, err := os.Stat(path); err == nil && info.Size() > undoMax {
		_ = os.Rename(path, path+".old")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	line, _ := json.Marshal(u)
	f.Write(append(line, '\n'))
	f.Close()
}

// BoardAt is the state of the board at time t (including the change at that moment): every change is taken back from today's elements.
// exact false: a change in between was not recorded (old journal, very large change); what is shown is approximate.
func (s *Store) BoardAt(board string, t time.Time) ([]Element, bool, error) {
	v, err := s.Get(board)
	if err != nil {
		return nil, false, err
	}
	els := slices.Clone(v.Elements)
	var undo []undoEntry
	for _, p := range []string{s.undoPath(board) + ".old", s.undoPath(board)} {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64<<10), 8<<20)
		for sc.Scan() {
			var u undoEntry
			if json.Unmarshal(sc.Bytes(), &u) == nil && u.Time.After(t) {
				undo = append(undo, u)
			}
		}
		f.Close()
	}
	exact := true
	later := 0
	for _, j := range s.Journal(board) {
		if j.Time.After(t) {
			later++
		}
	}
	if later > len(undo) {
		exact = false
	}
	slices.SortStableFunc(undo, func(a, b undoEntry) int { return b.Time.Compare(a.Time) })
	for _, u := range undo {
		if u.Cut {
			exact = false
			continue
		}
		// first what the change added goes out, then changed ones return to their old state, last deleted ones go back to their old places (lowest first)
		var back []string
		for id, raw := range u.Before {
			j := indexOf(els, id)
			switch {
			case string(raw) == "null":
				if j >= 0 {
					els = slices.Delete(els, j, j+1)
				}
			case j < 0:
				back = append(back, id)
			default:
				var e Element
				if json.Unmarshal(raw, &e) == nil {
					els[j] = e
				}
			}
		}
		slices.SortFunc(back, func(a, b string) int { return u.At[a] - u.At[b] })
		for _, id := range back {
			var e Element
			if json.Unmarshal(u.Before[id], &e) == nil {
				els = slices.Insert(els, min(max(u.At[id], 0), len(els)), e)
			}
		}
		if len(u.Order) > 0 {
			pos := make(map[string]int, len(u.Order))
			for k, id := range u.Order {
				pos[id] = k
			}
			slices.SortStableFunc(els, func(a, b Element) int {
				pa, oka := pos[str(a, "id")]
				pb, okb := pos[str(b, "id")]
				if !oka {
					pa = len(pos)
				}
				if !okb {
					pb = len(pos)
				}
				return pa - pb
			})
		}
	}
	return els, exact, nil
}

// Journal is the journal of the board, oldest first.
func (s *Store) Journal(board string) []journalEntry {
	var out []journalEntry
	for _, p := range []string{s.journalPath(board) + ".old", s.journalPath(board)} {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64<<10), 4<<20)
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

// ---------- root ----------

// boardRoot is the code folder of the board's project; "" if none.
func (s *Store) boardRoot(board string) (string, BoardView, error) {
	v, err := s.Get(board)
	if err != nil {
		return "", v, err
	}
	root := s.ProjectRoot(v.Project)
	if root == "" || !isDir(root) {
		return "", v, nil
	}
	return root, v, nil
}

// inRoot turns a relative path into a full path inside the root.
func inRoot(root, path string) (string, string, error) {
	if root == "" {
		return "", "", errors.New(tr("the project of this board has no code folder"))
	}
	rel := relFile(root, path)
	abs := filepath.Join(root, filepath.FromSlash(rel))
	if rel == "" || rel == "." || !inDir(root, abs) {
		return "", "", fmt.Errorf(tr("%s is outside the project folder"), path)
	}
	return rel, abs, nil
}

// ---------- file tree ----------

type projectFiles struct {
	Root    string       `json:"root"`
	Name    string       `json:"name"`
	Branch  string       `json:"branch,omitempty"`
	Git     bool         `json:"git"`
	Changed []fileChange `json:"changed"`
	All     []string     `json:"all"`
	Linked  []string     `json:"linked,omitempty"`
	Cut     bool         `json:"cut,omitempty"`
}

func (s *Store) ProjectFiles(board string) (projectFiles, error) {
	root, v, err := s.boardRoot(board)
	if err != nil {
		return projectFiles{}, err
	}
	if root == "" {
		return projectFiles{}, errors.New(tr("the project of this board has no code folder"))
	}
	out := projectFiles{Root: root, Name: filepath.Base(root), Changed: []fileChange{}}
	if b, err := gitRun(root, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		out.Git, out.Branch = true, strings.TrimSpace(b)
		if c, err := gitChanges(root, "HEAD"); err == nil {
			out.Changed = c
		}
		if list, err := gitRun(root, "ls-files", "-z", "--cached", "--others", "--exclude-standard"); err == nil {
			for _, f := range strings.Split(list, "\x00") {
				if f != "" && !slices.Contains(out.All, f) {
					out.All = append(out.All, f)
				}
			}
		}
	} else {
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			name := d.Name()
			if d.IsDir() && p != root && (strings.HasPrefix(name, ".") || name == "node_modules" || name == "vendor") {
				return filepath.SkipDir
			}
			if !d.IsDir() {
				out.All = append(out.All, relFile(root, p))
			}
			return nil
		})
	}
	slices.Sort(out.All)
	if len(out.All) > projectMaxFiles {
		out.All, out.Cut = out.All[:projectMaxFiles], true
	}
	for _, e := range v.Elements {
		if m, ok := e["code"].(map[string]any); ok {
			if f := str(m, "file"); f != "" && !slices.Contains(out.Linked, f) {
				out.Linked = append(out.Linked, f)
			}
		}
	}
	return out, nil
}

// ---------- editor: file + changed lines + blame ----------

type blameRange struct {
	From int       `json:"from"`
	To   int       `json:"to"`
	Rev  string    `json:"rev,omitempty"`  // short commit; empty if not committed
	Who  string    `json:"who"`            // author of the commit | Claude | not committed
	Time time.Time `json:"time,omitzero"`  // the commit or Claude's step
	Text string    `json:"text,omitempty"` // commit message or step
	Step int       `json:"step,omitempty"` // step in the chat log (from 1)
}

type fileView struct {
	File    string       `json:"file"`
	Lines   []string     `json:"lines"`
	Changed [][2]int     `json:"changed,omitempty"`
	Removed []codeGone   `json:"removed,omitempty"` // uncommitted deleted lines, with their places
	Blame   []blameRange `json:"blame,omitempty"`
	Bin     bool         `json:"bin,omitempty"`
	Cut     bool         `json:"cut,omitempty"`
	Hash    string       `json:"hash,omitempty"` // of the file as read; saving sends it back to catch edits made meanwhile
}

func fileHash(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:8])
}

// SaveFile writes the user's edit from the editor. base is the hash the editor read: if the file changed
// since (Claude or another program wrote it), nothing is written and the user is told. Line endings and the
// final newline follow the file as it was. Only text files inside the project's root.
func (s *Store) SaveFile(board, path, text, base string) (string, error) {
	root, _, err := s.boardRoot(board)
	if err != nil {
		return "", err
	}
	rel, abs, err := inRoot(root, path)
	if err != nil {
		return "", err
	}
	if len(text) > maxCodeFile {
		return "", fmt.Errorf(tr("%s is too large"), rel)
	}
	old, err := os.ReadFile(abs)
	if err != nil {
		return "", fmt.Errorf(tr("%s could not be read"), rel)
	}
	if fileHash(old) != base {
		return "", fmt.Errorf(tr("%s changed after you opened it: open it again, then make your change"), rel)
	}
	if slices.Contains(old[:min(len(old), 8000)], 0) || strings.ContainsRune(text, 0) {
		return "", fmt.Errorf(tr("%s is a binary file: it cannot be edited"), rel)
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if len(old) == 0 || bytes.HasSuffix(old, []byte("\n")) {
		text = strings.TrimSuffix(text, "\n") + "\n"
	}
	if bytes.Contains(old, []byte("\r\n")) {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	info, _ := os.Stat(abs)
	if err := os.WriteFile(abs, []byte(text), info.Mode().Perm()); err != nil {
		return "", err
	}
	return fileHash([]byte(text)), nil
}

// claudeStep is what Claude wrote to a file according to the chat log.
type claudeStep struct {
	n    int
	time time.Time
	text string
	what string
}

func (s *Store) FileView(board, path string, steps []ChatEntry) (fileView, error) {
	root, _, err := s.boardRoot(board)
	if err != nil {
		return fileView{}, err
	}
	rel, abs, err := inRoot(root, path)
	if err != nil {
		return fileView{}, err
	}
	out := fileView{File: rel}
	data, err := os.ReadFile(abs)
	if err != nil {
		return out, fmt.Errorf(tr("%s could not be read"), rel)
	}
	out.Hash = fileHash(data)
	if len(data) > maxCodeFile {
		return out, fmt.Errorf(tr("%s is too large"), rel)
	}
	if slices.Contains(data[:min(len(data), 8000)], 0) {
		out.Bin = true
		return out, nil
	}
	text := strings.TrimSuffix(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	out.Lines = strings.Split(text, "\n")
	if len(out.Lines) > projectMaxLines {
		out.Lines, out.Cut = out.Lines[:projectMaxLines], true
	}
	out.Changed, out.Removed = fileDiff(root, rel, "HEAD", len(out.Lines))
	var mine []claudeStep
	for i, e := range steps {
		if e.Role == "tool" && editTools[e.Tool] && e.File == rel && e.New != "" {
			mine = append(mine, claudeStep{i + 1, e.Time, e.New, stepTitle(e)})
		}
	}
	out.Blame = blame(root, rel, out.Lines, mine)
	return out, nil
}

var blameHead = regexp.MustCompile(`^([0-9a-f]{40}) \d+ (\d+)`)

// blame is who wrote each line: the commit (git blame), or for uncommitted ones Claude's last step that wrote the line.
func blame(root, rel string, lines []string, steps []claudeStep) []blameRange {
	type info struct {
		author, summary string
		at              time.Time
	}
	per := make([]blameRange, len(lines))
	commits := map[string]*info{}
	if outText, err := gitRun(root, "blame", "--porcelain", "--", rel); err == nil {
		cur, line := "", 0
		for _, l := range strings.Split(outText, "\n") {
			if m := blameHead.FindStringSubmatch(l); m != nil {
				cur = m[1]
				line, _ = strconv.Atoi(m[2])
				if commits[cur] == nil {
					commits[cur] = &info{}
				}
				continue
			}
			c := commits[cur]
			switch {
			case c == nil:
			case strings.HasPrefix(l, "author "):
				c.author = strings.TrimPrefix(l, "author ")
			case strings.HasPrefix(l, "author-time "):
				t, _ := strconv.ParseInt(strings.TrimPrefix(l, "author-time "), 10, 64)
				c.at = time.Unix(t, 0)
			case strings.HasPrefix(l, "summary "):
				c.summary = strings.TrimPrefix(l, "summary ")
			case strings.HasPrefix(l, "\t") && line >= 1 && line <= len(per):
				if strings.Trim(cur, "0") != "" {
					per[line-1] = blameRange{Rev: cur[:7], Who: c.author, Time: c.at, Text: c.summary}
				}
			}
		}
	}
	for i, l := range lines {
		if per[i].Rev != "" {
			continue
		}
		per[i] = blameRange{Who: tr("not committed")}
		t := strings.TrimSpace(l)
		if len([]rune(t)) < 2 {
			continue
		}
		for k := len(steps) - 1; k >= 0; k-- {
			if strings.Contains(steps[k].text, t) {
				per[i] = blameRange{Who: "Claude", Time: steps[k].time, Text: steps[k].what, Step: steps[k].n}
				break
			}
		}
	}
	// empty lines join their neighbour, so that the blame column does not fall to pieces
	for i := range per {
		if strings.TrimSpace(lines[i]) == "" && per[i].Rev == "" && per[i].Step == 0 && i > 0 {
			per[i] = per[i-1]
		}
	}
	var out []blameRange
	for i, b := range per {
		if n := len(out); n > 0 && out[n-1].Rev == b.Rev && out[n-1].Step == b.Step && out[n-1].Who == b.Who {
			out[n-1].To = i + 1
			continue
		}
		b.From, b.To = i+1, i+1
		out = append(out, b)
	}
	return out
}

// ---------- timeline ----------

type timeEvent struct {
	Time   time.Time `json:"t"`
	Kind   string    `json:"kind"` // claude | read | ask | user | commit
	Title  string    `json:"title"`
	Detail string    `json:"detail,omitempty"`
	File   string    `json:"file,omitempty"`
	State  string    `json:"state,omitempty"`  // ok | fail | wait (waiting for permission) | run (running) | denied (refused)
	Step   int       `json:"step,omitempty"`   // step in the chat log (from 1): diff / output
	Perm   string    `json:"perm,omitempty"`   // card of the step waiting for permission (cli.go Permission.ID)
	Rev    string    `json:"rev,omitempty"`    // commit
	IDs    []string  `json:"ids,omitempty"`    // elements that changed in that step
	Helper string    `json:"helper,omitempty"` // box of the part, when a helper did it (helpers.go)
	At     string    `json:"at"`               // for the state of the board then (BoardAt): time of the last change in the event, ns
}

// stepTitle is one step of the timeline on one line.
func stepTitle(e ChatEntry) string {
	switch {
	case editTools[e.Tool] && e.File != "":
		add, del := lineCount(e.New), lineCount(e.Old)
		if e.Tool == "Write" {
			return fmt.Sprintf(tr("✎ %s · written +%d"), e.File, add)
		}
		return fmt.Sprintf("✎ %s +%d −%d", e.File, add, del)
	case (e.Tool == "Bash" || e.Tool == "PowerShell") && strings.Contains(e.Text, " · "):
		_, cmd, _ := strings.Cut(e.Text, " · ")
		return "▶ " + cmd
	case e.Tool == "ask_approval" && containsAny(e.Out, "approved the plan", "onayladı"): // the second one: chat logs from before the English texts
		return tr("✓ Plan approved")
	case e.Tool == "ask_approval" && containsAny(e.Out, "asked for a correction", "düzelt"):
		return tr("✎ Plan corrected")
	}
	return toolLabel(e.Text)
}

func containsAny(s string, parts ...string) bool {
	return slices.ContainsFunc(parts, func(p string) bool { return strings.Contains(s, p) })
}

func lineCount(s string) int {
	if s == "" {
		return 0
	}
	return strings.Count(strings.TrimSuffix(s, "\n"), "\n") + 1
}

var readTools = map[string]bool{"Read": true, "Grep": true, "Glob": true, "LS": true, "ToolSearch": true, "get_board": true, "get_brain": true, "list_boards": true}

// Timeline is the chat log (Claude's steps, the user's requests), the board journal and the commits; oldest first.
func (s *Store) Timeline(board string, chat []ChatEntry) []timeEvent {
	var out []timeEvent
	root, _, _ := s.boardRoot(board) // old steps have full paths in their text: shortened to the project root
	helpers := helperTitles(chat)
	for i, e := range chat {
		if e.Time.IsZero() {
			continue
		}
		switch e.Role {
		case "user":
			out = append(out, timeEvent{Time: e.Time, Kind: "ask", Title: tr("you: ") + shorten(strings.Join(strings.Fields(e.Text), " "), 90)})
		case "tool":
			short, _, _ := strings.Cut(e.Text, " · ")
			tool := either(e.Tool, short)
			if tool == "ask_approval" && (strings.HasPrefix(e.Out, "no answer yet") || strings.HasPrefix(e.Out, "henüz cevap yok")) {
				continue // returns of the gate while waiting
			}
			ev := timeEvent{Time: e.Time, Kind: "claude", Title: relTo(root, stepTitle(e)), File: e.File, Step: i + 1}
			if readTools[tool] {
				ev.Kind = "read"
			}
			if h := cmp.Or(e.Helper, helpers[e.By]); h != nil {
				if e.Helper != nil {
					ev.Title = h.title()
				} else {
					ev.Title = h.name() + " · " + ev.Title
				}
				if h.Box != "" {
					ev.IDs, ev.Helper = []string{h.Box}, h.Box
				}
			}
			if e.Out != "" || e.Err {
				ev.State = "ok"
				if e.Err {
					ev.State = "fail"
				}
			}
			out = append(out, ev)
		}
	}
	// board journal: consecutive edits of the user are one event; Claude's join the step of that time
	counts := map[int]journalEntry{} // journal-made events: summed counts, titled at the end
	steps := map[int]bool{}          // Claude's steps that drew: the names are added to their title
	for _, j := range s.Journal(board) {
		if j.By == "claude" {
			k := -1
			for i := range out {
				if out[i].Kind == "claude" && !out[i].Time.After(j.Time.Add(time.Second)) && j.Time.Sub(out[i].Time) < 2*time.Minute {
					k = i
				}
			}
			if k >= 0 {
				out[k].IDs = union(out[k].IDs, j.IDs)
				out[k].At = later(out[k].At, j.Time)
				if c, ok := counts[k]; ok {
					counts[k] = addCounts(c, j)
				} else {
					steps[k] = true
				}
				continue
			}
		}
		if n := len(out); n > 0 && out[n-1].Kind == j.By && j.By == "user" && j.Time.Sub(out[n-1].Time) < 90*time.Second && len(out[n-1].IDs) > 0 {
			out[n-1].IDs = union(out[n-1].IDs, j.IDs)
			out[n-1].Time = j.Time
			out[n-1].At = ""
			counts[n-1] = addCounts(counts[n-1], j)
			continue
		}
		kind := "user"
		if j.By == "claude" {
			kind = "claude"
		}
		counts[len(out)] = j
		out = append(out, timeEvent{Time: j.Time, Kind: kind, IDs: j.IDs})
	}
	// "Claude drew: added 16" said nothing: name what was drawn, from the board as it is now
	if len(counts)+len(steps) > 0 {
		names := map[string]Element{}
		if v, err := s.Get(board); err == nil {
			for _, e := range withPencil(v.Elements, v.Pencil) {
				names[str(e, "id")] = e
			}
		}
		for k, j := range counts {
			out[k].Title = journalTitle(j, out[k].IDs, names)
		}
		for k := range steps {
			out[k].Title += ": " + nameList(out[k].IDs, names)
		}
	}
	if root, _, _ := s.boardRoot(board); root != "" {
		if log, err := gitRun(root, "log", "-n", "30", "--format=%h%x1f%an%x1f%at%x1f%s"); err == nil {
			for _, l := range strings.Split(strings.TrimSpace(log), "\n") {
				p := strings.Split(l, "\x1f")
				if len(p) != 4 {
					continue
				}
				t, _ := strconv.ParseInt(p[2], 10, 64)
				out = append(out, timeEvent{Time: time.Unix(t, 0), Kind: "commit", Title: p[0] + " " + p[3], Detail: p[1], Rev: p[0]})
			}
		}
	}
	for i := range out {
		if out[i].At == "" {
			out[i].At = strconv.FormatInt(out[i].Time.UnixNano(), 10)
		}
	}
	slices.SortStableFunc(out, func(a, b timeEvent) int { return a.Time.Compare(b.Time) })
	if len(out) > 300 {
		out = out[len(out)-300:]
	}
	return out
}

// later moves the "state then" time of the event forward by the board change added to it.
func later(at string, t time.Time) string {
	n, _ := strconv.ParseInt(at, 10, 64)
	return strconv.FormatInt(max(n, t.UnixNano()), 10)
}

func either(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func union(a, b []string) []string {
	for _, v := range b {
		if !slices.Contains(a, v) {
			a = append(a, v)
		}
	}
	return a
}

func addCounts(a, b journalEntry) journalEntry {
	a.Add, a.Edit, a.Del = a.Add+b.Add, a.Edit+b.Edit, a.Del+b.Del
	return a
}

// journalTitle: who did what to which parts, e.g. "▦ Claude drew: Sign-in, Cart and 13 more parts".
func journalTitle(j journalEntry, ids []string, els map[string]Element) string {
	did := [2]string{tr("▦ Claude changed: "), tr("you changed: ")}
	switch {
	case j.Del > 0 && j.Add == 0 && j.Edit == 0:
		did = [2]string{tr("▦ Claude deleted: "), tr("you deleted: ")}
	case j.Add > 0 && j.Add >= j.Edit && j.Del == 0:
		did = [2]string{tr("▦ Claude drew: "), tr("you added: ")}
	}
	if j.By == "claude" {
		return did[0] + nameList(ids, els)
	}
	return did[1] + nameList(ids, els)
}

// nameList names up to two parts by the first line of their label or text; the rest (unnamed, deleted) are counted.
func nameList(ids []string, els map[string]Element) string {
	var names []string
	rest := 0
	for _, id := range ids {
		e, ok := els[id]
		name := ""
		if ok {
			first, _, _ := strings.Cut(strings.TrimSpace(either(str(e, "label"), str(e, "text"))), "\n")
			name = strings.Join(strings.Fields(first), " ")
			if str(e, "type") == "comment" && name != "" {
				name = tr("note: ") + name
			}
		}
		if name == "" || len(names) == 2 {
			rest++
			continue
		}
		names = append(names, "“"+shorten(name, 28)+"”")
	}
	switch {
	case len(names) == 0:
		return fmt.Sprintf(tr("%d parts"), rest)
	case rest > 0:
		return strings.Join(names, ", ") + fmt.Sprintf(tr(" and %d more parts"), rest)
	}
	return strings.Join(names, ", ")
}

// ---------- diff ----------

// Diff is the difference of the working folder against HEAD (with untracked files) or the diff of a commit.
func (s *Store) Diff(board, rev string) (string, bool, error) {
	root, _, err := s.boardRoot(board)
	if err != nil {
		return "", false, err
	}
	if root == "" {
		return "", false, errors.New(tr("the project of this board has no code folder"))
	}
	var text string
	if rev != "" {
		if rev, err = checkRev(rev); err != nil {
			return "", false, err
		}
		text, err = gitRun(root, "show", "--no-color", "--no-ext-diff", "--format=%h %an · %s%n", rev)
	} else {
		text, err = gitRun(root, "diff", "--no-color", "--no-ext-diff", "HEAD")
	}
	if err != nil {
		return "", false, err
	}
	// stops at the line limit; the text grows in one buffer (+= copied the whole text on every line: a 200 KB diff allocated 230 MB)
	var out strings.Builder
	n, cut := 0, false
	add := func(line string) bool {
		if n >= diffMaxLines {
			cut = true
			return false
		}
		n++
		out.WriteString(strings.TrimSuffix(line, "\r"))
		out.WriteByte('\n')
		return true
	}
	for line := range strings.Lines(text) {
		if !add(strings.TrimSuffix(line, "\n")) {
			break
		}
	}
	if rev == "" && !cut {
		others, _ := gitRun(root, "ls-files", "--others", "--exclude-standard", "-z")
		for f := range strings.SplitSeq(others, "\x00") {
			if f == "" || !add("+++ b/"+f+tr(" (new)")) {
				continue
			}
			b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f)))
			if err != nil || len(b) >= maxCodeFile || slices.Contains(b[:min(len(b), 8000)], 0) {
				continue
			}
			for line := range strings.Lines(string(b)) {
				if !add("+" + strings.TrimSuffix(line, "\n")) {
					break
				}
			}
		}
	}
	return strings.TrimSuffix(out.String(), "\n"), cut, nil
}

// permDiff is the difference shown on the permission card: old / new lines of an Edit, the start of a Write.
func permDiff(tool string, input json.RawMessage, dir string) []string {
	var in struct {
		File    string `json:"file_path"`
		Old     string `json:"old_string"`
		New     string `json:"new_string"`
		Content string `json:"content"`
		Edits   []struct {
			Old string `json:"old_string"`
			New string `json:"new_string"`
		} `json:"edits"`
	}
	if json.Unmarshal(input, &in) != nil {
		return nil
	}
	var out []string
	add := func(prefix, text string) {
		if text == "" {
			return
		}
		for _, l := range strings.Split(strings.TrimSuffix(strings.ReplaceAll(text, "\r\n", "\n"), "\n"), "\n") {
			out = append(out, prefix+l)
		}
	}
	switch tool {
	case "Edit":
		add("-", in.Old)
		add("+", in.New)
	case "MultiEdit":
		for i, e := range in.Edits {
			if i > 0 {
				out = append(out, "⋯")
			}
			add("-", e.Old)
			add("+", e.New)
		}
	case "Write":
		abs := in.File
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(dir, abs)
		}
		if old, err := readCodeLines(abs); err == nil {
			out = append(out, fmt.Sprintf(tr("the whole file is written again: %d lines (now %d)"), lineCount(in.Content), len(old)))
		}
		add("+", in.Content)
	default:
		return nil
	}
	if len(out) > 40 {
		out = append(out[:40], fmt.Sprintf(tr("… %d more lines"), len(out)-40))
	}
	return out
}

// ---------- HTTP ----------

func (a *API) projectFiles(w http.ResponseWriter, r *http.Request) {
	defer relax()
	v, err := a.store.ProjectFiles(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, v)
}

func (a *API) projectFile(w http.ResponseWriter, r *http.Request) {
	defer relax()
	board := r.PathValue("id")
	var chat []ChatEntry
	if cf, err := a.agent.load(board); err == nil {
		chat = cf.Display
	}
	v, err := a.store.FileView(board, r.URL.Query().Get("path"), chat)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, v)
}

// saveFile: the user saved an edit in the project editor (native/area.go).
func (a *API) saveFile(w http.ResponseWriter, r *http.Request) {
	defer relax()
	var in struct {
		Text string `json:"text"`
		Base string `json:"base"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxCodeFile+4096)).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": tr("invalid request")})
		return
	}
	hash, err := a.store.SaveFile(r.PathValue("id"), r.URL.Query().Get("path"), in.Text, in.Base)
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]string{"hash": hash})
}

func (a *API) timeline(w http.ResponseWriter, r *http.Request) {
	defer relax()
	board := r.PathValue("id")
	var chat []ChatEntry
	if cf, err := a.agent.load(board); err == nil {
		chat = cf.Display
	}
	a.agent.mu.Lock()
	running := a.agent.runs[board] != nil
	a.agent.mu.Unlock()
	writeJSON(w, 200, map[string]any{"events": markLive(a.store.Timeline(board, chat), chat, permissions.list(board), running)})
}

// step is the detail of a step: the diff written to a file or the output of a command.
func (a *API) step(w http.ResponseWriter, r *http.Request) {
	n, _ := strconv.Atoi(r.PathValue("n"))
	cf, err := a.agent.load(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	if n < 1 || n > len(cf.Display) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": tr("no such step")})
		return
	}
	e := cf.Display[n-1]
	root, _, _ := a.store.boardRoot(r.PathValue("id")) // paths relative to the project root
	writeJSON(w, 200, map[string]any{"title": relTo(root, stepTitle(e)), "tool": e.Tool, "file": e.File, "old": e.Old, "new": e.New,
		"out": relTo(root, e.Out), "err": e.Err, "text": relTo(root, e.Text), "time": e.Time})
}

// boardAt is the board at the moment picked on the timeline (shown read-only).
func (a *API) boardAt(w http.ResponseWriter, r *http.Request) {
	defer relax()
	n, err := strconv.ParseInt(r.URL.Query().Get("t"), 10, 64)
	if err != nil {
		writeErr(w, errors.New("t: time in ns"))
		return
	}
	els, exact, err := a.store.BoardAt(r.PathValue("id"), time.Unix(0, n))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"elements": els, "exact": exact})
}

func (a *API) projectDiff(w http.ResponseWriter, r *http.Request) {
	defer relax()
	text, cut, err := a.store.Diff(r.PathValue("id"), r.URL.Query().Get("rev"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"text": text, "cut": cut})
}

// markLive does not show steps without a result as if they were done: while the work runs a step without a result after the last request is
// "waiting for permission" (the open permission card is matched by tool, newest first) or "running"; a refused step is "refused".
func markLive(events []timeEvent, chat []ChatEntry, perms []*Permission, running bool) []timeEvent {
	lastAsk := -1
	for i, e := range chat {
		if e.Role == "user" {
			lastAsk = i
		}
	}
	used := make([]bool, len(perms))
	for k := len(events) - 1; k >= 0; k-- {
		ev := &events[k]
		if ev.Step < 1 || ev.Step > len(chat) {
			continue
		}
		e := chat[ev.Step-1]
		switch {
		case e.Err && containsAny(e.Out, "did not allow it", "izin vermedi"):
			ev.State, ev.Detail = "denied", tr("refused: you did not allow it")
		case running && e.Tool != "" && e.Out == "" && !e.Err && ev.Step-1 > lastAsk:
			ev.State, ev.Detail = "run", tr("running")
			for p := len(perms) - 1; p >= 0; p-- {
				if !used[p] && perms[p].name == e.Tool {
					used[p] = true
					ev.State, ev.Detail, ev.Perm = "wait", tr("waiting for permission: Claude ")+perms[p].Tool, perms[p].ID
					break
				}
			}
		}
	}
	return events
}
