package main

// Plan boxes: status and code link (code). Claude draws the plan, changes the status of a box while the code is written and
// ties the box to its place in the code. The link is file path + line range + the digest of those lines; if the code changes later the box says
// "changed" (the drawing does not come loose from the code). The state is worked out when read, not stored; all of it is code, no tokens.
//
// In apply_ops Claude writes code:"path:120-160" (the full path the first time: the root of the project is found from its git repository, project.json
// → root). The server turns this into a {file, lines, hash, anchor} object. States: ok · moved (the same lines are somewhere else) ·
// changed (the code changed) · missing (no such file).

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
)

var planStatus = map[string]string{"todo": "to do", "doing": "in progress", "done": "done", "blocked": "blocked"}

const (
	maxCodeFile  = 4 << 20 // no links to files larger than this
	maxCodeLines = 3000
)

var lineRangeRe = regexp.MustCompile(`^(\d+)(?:-(\d+))?$`)

// checkPlan, from fixElement: the form of the fields status and code.
func checkPlan(e Element) error {
	if s, ok := e["status"]; ok {
		if _, known := planStatus[fmt.Sprint(s)]; !known {
			return fmt.Errorf("status %q bilinmiyor: todo | doing | done | blocked", fmt.Sprint(s))
		}
	}
	if c, ok := e["code"]; ok {
		m, _ := c.(map[string]any)
		if m == nil || str(m, "file") == "" || str(m, "hash") == "" {
			return errors.New(`code must be written as "file:line" (e.g. "C:/repo/store.go:120-160"); only with apply_ops`)
		}
	}
	return nil
}

// splitCodeRef "path:120-160" | "path:120" | "path" → path and range (0 = the whole file). The "C:" of a Windows path is not split.
func splitCodeRef(ref string) (path string, from, to int, err error) {
	ref = strings.TrimSpace(ref)
	if i := strings.LastIndex(ref, ":"); i > 1 {
		if m := lineRangeRe.FindStringSubmatch(ref[i+1:]); m != nil {
			from, _ = strconv.Atoi(m[1])
			to = from
			if m[2] != "" {
				to, _ = strconv.Atoi(m[2])
			}
			if from < 1 || to < from {
				return "", 0, 0, fmt.Errorf("code %q: the line range must look like 120-160", ref)
			}
			if to-from >= maxCodeLines {
				return "", 0, 0, fmt.Errorf("code %q: at most %d lines can be linked; give the place the box is about", ref, maxCodeLines)
			}
			ref = ref[:i]
		}
	}
	if ref == "" {
		return "", 0, 0, errors.New("code: the file path is empty")
	}
	return ref, from, to, nil
}

// gitRoot is the root of the git repository the file is in; without a repository the folder of the file.
func gitRoot(file string) string {
	dir := filepath.Dir(file)
	for d := dir; ; {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			return d
		}
		up := filepath.Dir(d)
		if up == d {
			return dir
		}
		d = up
	}
}

func readCodeLines(abs string) ([]string, error) {
	info, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, fmt.Errorf(tr("%s is a folder, give a file"), filepath.Base(abs))
	}
	if info.Size() > maxCodeFile {
		return nil, fmt.Errorf(tr("%s is too large (over %d MB)"), filepath.Base(abs), maxCodeFile>>20)
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return nil, err
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	return strings.Split(strings.TrimSuffix(text, "\n"), "\n"), nil
}

// blockHash is the digest of the lines; spaces at the end of a line do not count.
func blockHash(lines []string) string {
	h := sha256.New()
	for _, l := range lines {
		h.Write([]byte(strings.TrimRight(l, " \t")))
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

// anchorOf is the first line of the block that is not empty, and its place in the block; when code moves the block is looked for with it.
func anchorOf(lines []string) (string, int) {
	for i, l := range lines {
		if t := strings.TrimSpace(l); t != "" {
			return shorten(t, 200), i
		}
	}
	return "", 0
}

// linkCode turns the text code:"path:line" in Claude's apply_ops operations into a link object.
func (s *Store) linkCode(board string, ops []Op) error {
	for _, op := range ops {
		var e map[string]any
		switch str(op, "op") {
		case "put":
			e, _ = op["element"].(map[string]any)
		case "update":
			e, _ = op["props"].(map[string]any)
		}
		ref, ok := e["code"].(string)
		if !ok {
			continue
		}
		link, err := s.makeLink(board, ref)
		if err != nil {
			return err
		}
		e["code"] = link
	}
	return nil
}

func (s *Store) makeLink(board, ref string) (map[string]any, error) {
	path, from, to, err := splitCodeRef(ref)
	if err != nil {
		return nil, err
	}
	project := s.projectOf(board)
	if project == "" {
		return nil, fmt.Errorf("%w: %s", ErrNoBoard, board)
	}
	root := s.ProjectRoot(project)
	abs := filepath.FromSlash(path)
	if !filepath.IsAbs(abs) {
		if root == "" {
			return nil, fmt.Errorf("code %q: the code folder of the project is not known yet; give the full path of the file the first time", ref)
		}
		abs = filepath.Join(root, abs)
	}
	abs = filepath.Clean(abs)
	if root == "" {
		root = gitRoot(abs)
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, fmt.Errorf("code %q: the file is outside the code folder of the project (%s)", ref, root)
	}
	lines, err := readCodeLines(abs)
	if err != nil {
		return nil, fmt.Errorf("code %q: %v", ref, err)
	}
	if from == 0 {
		if len(lines) > maxCodeLines {
			return nil, fmt.Errorf("code %q: the file has %d lines; give a line range instead of the whole file", ref, len(lines))
		}
		from, to = 1, len(lines)
	}
	if to > len(lines) {
		return nil, fmt.Errorf("code %q: the file has %d lines", ref, len(lines))
	}
	block := lines[from-1 : to]
	link := map[string]any{"file": filepath.ToSlash(rel), "lines": []any{float64(from), float64(to)}, "hash": blockHash(block)}
	if a, at := anchorOf(block); a != "" {
		link["anchor"] = a
		if at > 0 {
			link["at"] = float64(at)
		}
	}
	if s.ProjectRoot(project) == "" {
		s.SetProjectRoot(project, root)
	}
	return link, nil
}

// codeRef is the short name in the list and in the window: store.go:120-160
func codeRef(file string, from, to int) string {
	if from == to {
		return fmt.Sprintf("%s:%d", file, from)
	}
	return fmt.Sprintf("%s:%d-%d", file, from, to)
}

type codeState struct {
	State string `json:"state"` // ok | moved | changed | missing
	Lines [2]int `json:"lines"` // where the code is now (changed: the most likely place)
}

func linkLines(m map[string]any) (int, int) {
	ls, _ := m["lines"].([]any)
	if len(ls) != 2 {
		return 0, 0
	}
	a, _ := ls[0].(float64)
	b, _ := ls[1].(float64)
	return int(a), int(b)
}

// codeCache: the same link is not read again while the file does not change.
var codeCache = struct {
	sync.Mutex
	m map[string]codeState
}{m: map[string]codeState{}}

// checkLink is the state of the link now.
func checkLink(root string, m map[string]any) codeState {
	from, to := linkLines(m)
	file, hash := str(m, "file"), str(m, "hash")
	abs := filepath.Join(root, filepath.FromSlash(file))
	info, err := os.Stat(abs)
	if rel, _ := filepath.Rel(root, abs); root == "" || err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return codeState{State: "missing", Lines: [2]int{from, to}}
	}
	key := fmt.Sprint(abs, info.ModTime().UnixNano(), info.Size(), hash, from, to)
	codeCache.Lock()
	st, ok := codeCache.m[key]
	codeCache.Unlock()
	if ok {
		return st
	}
	st = locate(abs, m, from, to)
	codeCache.Lock()
	if len(codeCache.m) > 512 {
		clear(codeCache.m)
	}
	codeCache.m[key] = st
	codeCache.Unlock()
	return st
}

func locate(abs string, m map[string]any, from, to int) codeState {
	lines, err := readCodeLines(abs)
	if err != nil {
		return codeState{State: "missing", Lines: [2]int{from, to}}
	}
	hash, n := str(m, "hash"), to-from+1
	if from >= 1 && to <= len(lines) && blockHash(lines[from-1:to]) == hash {
		return codeState{State: "ok", Lines: [2]int{from, to}}
	}
	anchor, at := str(m, "anchor"), int(num(m, "at", 0))
	guess := -1
	if anchor != "" {
		for i, l := range lines {
			start := i - at
			if strings.TrimSpace(l) != anchor || start < 0 {
				continue
			}
			if start+n <= len(lines) && blockHash(lines[start:start+n]) == hash {
				return codeState{State: "moved", Lines: [2]int{start + 1, start + n}}
			}
			if guess < 0 || absInt(start+1-from) < absInt(guess+1-from) {
				guess = start
			}
		}
	}
	if key := anchorKey(anchor); guess < 0 && key != "" { // the first line changed too: a line starting with the same name (func Load( …)
		for i, l := range lines {
			if start := i - at; start >= 0 && strings.HasPrefix(strings.TrimSpace(l), key) && (guess < 0 || absInt(start+1-from) < absInt(guess+1-from)) {
				guess = start
			}
		}
	}
	if guess >= 0 {
		return codeState{State: "changed", Lines: [2]int{guess + 1, min(guess+n, len(lines))}}
	}
	return codeState{State: "changed", Lines: [2]int{from, min(to, len(lines))}}
}

// anchorKey is the name of the definition: up to the first "(", "{", "=" or ":" ("func Load(", "class Box{"); short ones are not looked for.
func anchorKey(anchor string) string {
	i := strings.IndexAny(anchor, "({=:")
	if i < 6 {
		return ""
	}
	return anchor[:i+1]
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// CodeStates is the state of all links on the board (element id → state).
func (s *Store) CodeStates(v BoardView) map[string]codeState {
	out := map[string]codeState{}
	root := s.ProjectRoot(v.Project)
	for _, e := range v.Elements {
		if m, ok := e["code"].(map[string]any); ok {
			out[str(e, "id")] = checkLink(root, m)
		}
	}
	return out
}

// codeLines is the code link part of get_board: short, with details only where Claude has to look. Boxes whose lines moved (same code)
// and "what I did" boxes (code.base: the record of a past difference, changing later is normal) are only counted; if a region
// was given only the boxes in it.
func codeLines(sb *strings.Builder, states map[string]codeState, v BoardView, region []float64) {
	if len(states) == 0 {
		return
	}
	files := map[string]string{}
	record := map[string]bool{}
	ids := make([]string, 0, len(states))
	for _, e := range v.Elements {
		m, ok := e["code"].(map[string]any)
		id := str(e, "id")
		if _, known := states[id]; !ok || !known || len(region) == 4 && !intersects(elemBounds(e), region) {
			continue
		}
		files[id] = str(m, "file")
		record[id] = str(m, "base") != ""
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return
	}
	slices.Sort(ids)
	var bad []string
	moved, records := 0, 0
	for _, id := range ids {
		st := states[id]
		ref := codeRef(files[id], st.Lines[0], st.Lines[1])
		if st.State != "ok" && record[id] {
			records++
			continue
		}
		switch st.State {
		case "moved":
			moved++
		case "changed":
			bad = append(bad, fmt.Sprintf("%s CHANGED → %s (read the code: is the box still right? if so write its code again, else correct the box or ask)", id, ref))
		case "missing":
			bad = append(bad, fmt.Sprintf("%s MISSING: %s was deleted or moved", id, files[id]))
		}
	}
	shift := ""
	if moved > 0 { // the code is the same, only its lines moved: nothing for Claude to do
		shift = fmt.Sprintf(" (the lines of %d moved, same code)", moved)
	}
	if records > 0 {
		shift += fmt.Sprintf(" (the files of %d \"what I did\" boxes changed later: normal)", records)
	}
	if len(bad) == 0 {
		fmt.Fprintf(sb, "code links: %d, all up to date%s\n", len(ids), shift)
		return
	}
	fmt.Fprintf(sb, "code links: %d, %d of them out of date%s:\n- %s\n", len(ids), len(bad), shift, strings.Join(bad, "\n- "))
}

// ---------- project root ----------

func (s *Store) ProjectRoot(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.projects[id]
	if p == nil {
		return ""
	}
	s.upgradeRootLocked(p)
	return p.Root
}

// upgradeRootLocked: if the first code link was made before the folder had a git repo, the root
// was set to the file's own folder (gitRoot). Once that folder ends up inside a repo, the root
// moves to the repo's top and the relative paths of the project's links are rewritten against it,
// so no link breaks.
func (s *Store) upgradeRootLocked(p *Project) {
	if p.Root == "" {
		return
	}
	if _, err := os.Stat(filepath.Join(p.Root, ".git")); err == nil {
		return // already the repo's top
	}
	top := gitRoot(filepath.Join(p.Root, "x"))
	if top == p.Root {
		return // still no repo
	}
	prefix, err := filepath.Rel(top, p.Root)
	if err != nil || strings.HasPrefix(prefix, "..") {
		return
	}
	prefix = filepath.ToSlash(prefix) + "/"
	for _, b := range s.boards {
		if b.Project != p.ID {
			continue
		}
		var out []Element
		for i, e := range b.Elements {
			link, ok := e["code"].(map[string]any)
			file, _ := link["file"].(string)
			if !ok || file == "" {
				continue
			}
			if out == nil { // elements are shared with other views: never edit in place
				out = slices.Clone(b.Elements)
			}
			moved := maps.Clone(link)
			moved["file"] = prefix + file
			ne := maps.Clone(e)
			ne["code"] = moved
			out[i] = ne
		}
		if out != nil {
			b.Elements = out
			b.drawingVersion = ""
			s.scheduleSaveLocked(b)
		}
	}
	p.Root = top
	s.saveProjectLocked(p)
}

func (s *Store) SetProjectRoot(id, root string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.projects[id]; p != nil && p.Root != root {
		p.Root = root
		s.saveProjectLocked(p)
	}
}
