package main

// Store: projects are folders, boards are like the chats in them.
//
// 	<data>/projects/<project>/project.json   title of the project
// 	<data>/projects/<project>/<board>.json   board (board ids are unique over all projects)
//
// Boards are kept in memory, changes are applied as operations (op) and written to the files with a
// delay. A change to the files from outside (edited by hand, moved) is noticed by a check once a second.

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

type Element = map[string]any
type Op = map[string]any

type Board struct {
	ID        string
	Project   string
	Title     string
	Elements  []Element
	Rev       int64
	Selection []string
	Updated   time.Time
	UserRev   int64 // rev of the user's last change (window or file); in memory only
	Pencil    []Op  // suggestions of Claude waiting for the user's decision (pencil.go)
	Rejected  []rejected
	Speech    []Speech // what the user said while drawing (speech.go); the slice is not changed in place
	Tour      *Tour    // Claude's step-by-step walkthrough (tour.go); not changed in place

	savedText string
	modTime   time.Time
	saveTimer *time.Timer

	drawingEpoch   string
	drawingVersion string
}

type Project struct {
	ID      string
	Title   string
	Created time.Time
	Root    string            // root of the relative paths of code links (code.go)
	Notes   map[string]string // what Claude wrote that files are for (codemap.go; project.json → code_notes)
	modTime time.Time
}

type BoardInfo struct {
	ID             string    `json:"id"`
	Project        string    `json:"project"`
	Title          string    `json:"title"`
	Count          int       `json:"count"`
	Pencil         int       `json:"pencil,omitempty"` // suggestion waiting for a decision
	Rev            int64     `json:"rev"`
	Updated        time.Time `json:"updated"`
	DrawingVersion string    `json:"-"`
}

type ProjectInfo struct {
	ID      string      `json:"id"`
	Title   string      `json:"title"`
	Updated time.Time   `json:"updated"`
	Boards  []BoardInfo `json:"boards"`
}

type BoardView struct {
	ID             string    `json:"id"`
	Project        string    `json:"project"`
	Title          string    `json:"title"`
	Rev            int64     `json:"rev"`
	Elements       []Element `json:"elements"`
	Selection      []string  `json:"selection"`
	Updated        time.Time `json:"updated"`
	UserRev        int64     `json:"-"`
	Pencil         []Op      `json:"pencil"`
	DrawingVersion string    `json:"drawing_version"`

	Rejected []rejected `json:"-"`
	Speech   []Speech   `json:"speech,omitempty"`
	Tour     *Tour      `json:"tour,omitempty"`
}

type Store struct {
	mu       sync.Mutex
	dir      string
	boards   map[string]*Board
	projects map[string]*Project
	hub      *Hub
	signals  *signalBook
	talk     *talkBook
}

var (
	idRe       = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	knownTypes = map[string]bool{
		"rect": true, "ellipse": true, "diamond": true, "line": true, "arrow": true,
		"pen": true, "text": true, "comment": true, "dim": true,
	}
	ErrNoBoard   error = phraseError("board not found")
	ErrNoProject error = phraseError("project not found")
	ErrBoardSave error = phraseError("the board could not be saved to disk")
)

func newID() string {
	const abc = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, 8)
	for i := range b {
		b[i] = abc[rand.IntN(len(abc))]
	}
	return string(b)
}

func slugify(s string) string {
	r := strings.NewReplacer("ç", "c", "ğ", "g", "ı", "i", "ö", "o", "ş", "s", "ü", "u",
		"Ç", "c", "Ğ", "g", "İ", "i", "Ö", "o", "Ş", "s", "Ü", "u")
	s = strings.ToLower(r.Replace(s))
	var b strings.Builder
	dash := false
	for _, c := range s {
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			b.WriteRune(c)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 48 {
		out = strings.Trim(out[:48], "-")
	}
	return out
}

// ---------- JSON format: every element on one line, important fields first ----------

var keyOrder = []string{"id", "type", "x", "y", "w", "h", "points", "text", "label"}

func jsonBytes(v any) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return bytes.TrimRight(buf.Bytes(), "\n")
}

func marshalElement(e Element) []byte {
	var b bytes.Buffer
	b.WriteByte('{')
	first := true
	write := func(k string, v any) {
		if !first {
			b.WriteByte(',')
		}
		first = false
		b.Write(jsonBytes(k))
		b.WriteByte(':')
		b.Write(jsonBytes(v))
	}
	seen := make(map[string]bool, len(keyOrder))
	for _, k := range keyOrder {
		if v, ok := e[k]; ok {
			write(k, v)
			seen[k] = true
		}
	}
	rest := make([]string, 0, len(e))
	for k := range e {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	for _, k := range rest {
		write(k, e[k])
	}
	b.WriteByte('}')
	return b.Bytes()
}

func formatBoard(b *Board) string {
	var sb strings.Builder
	sb.WriteString("{\n  \"version\": 1,\n  \"title\": ")
	sb.Write(jsonBytes(b.Title))
	if b.drawingEpoch != "" {
		sb.WriteString(",\n  \"drawing_epoch\": ")
		sb.Write(jsonBytes(b.drawingEpoch))
	}
	lines := func(name string, n int, line func(int) []byte) {
		sb.WriteString(",\n  \"" + name + "\": [\n")
		for i := range n {
			sb.WriteString("    ")
			sb.Write(line(i))
			if i < n-1 {
				sb.WriteByte(',')
			}
			sb.WriteByte('\n')
		}
		sb.WriteString("  ]")
	}
	lines("elements", len(b.Elements), func(i int) []byte { return marshalElement(b.Elements[i]) })
	if len(b.Pencil) > 0 {
		lines("pencil", len(b.Pencil), func(i int) []byte { return jsonBytes(b.Pencil[i]) })
	}
	if len(b.Rejected) > 0 {
		lines("rejected", len(b.Rejected), func(i int) []byte { return jsonBytes(b.Rejected[i]) })
	}
	if len(b.Speech) > 0 {
		lines("speech", len(b.Speech), func(i int) []byte { return jsonBytes(b.Speech[i]) })
	}
	if b.Tour != nil {
		formatTour(&sb, b.Tour)
	}
	sb.WriteString("\n}\n")
	return sb.String()
}

type boardFile struct {
	Version      int       `json:"version"`
	Title        string    `json:"title"`
	Elements     []Element `json:"elements"`
	Pencil       []Op      `json:"pencil"`
	DrawingEpoch string    `json:"drawing_epoch"`

	Rejected []rejected `json:"rejected"`
	Speech   []Speech   `json:"speech"`
	Tour     *Tour      `json:"tour"`
}

func parseBoard(data []byte) (*boardFile, error) {
	var f boardFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, err
	}
	if f.Elements == nil {
		f.Elements = []Element{}
	}
	pencil := []Op{}
	for _, it := range f.Pencil {
		if it, err := fixPencil(it); err == nil {
			pencil = append(pencil, it)
		}
	}
	f.Pencil = pencil
	return &f, nil
}

// fixElement fills in missing id / seed fields and checks the type.
func fixElement(e Element, author string) error {
	t, _ := e["type"].(string)
	if !knownTypes[t] {
		return fmt.Errorf("unknown element type %q (rect, ellipse, diamond, line, arrow, pen, text, comment, dim)", t)
	}
	if id, _ := e["id"].(string); id == "" {
		e["id"] = newID()
	}
	if _, ok := e["seed"].(float64); !ok {
		e["seed"] = float64(rand.IntN(1 << 31))
	}
	if author != "" {
		if _, ok := e["author"]; !ok {
			e["author"] = author
		}
	}
	fixTable(e)
	if err := checkShape(e); err != nil {
		return err
	}
	if err := checkPlan(e); err != nil {
		return err
	}
	return fixPicture(e)
}

func cloneMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func indexOf(els []Element, id string) int {
	for i, e := range els {
		if e["id"] == id {
			return i
		}
	}
	return -1
}

func toStrings(v any) []string {
	arr, _ := v.([]any)
	out := make([]string, 0, len(arr))
	for _, x := range arr {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	if s, ok := v.(string); ok {
		out = append(out, s)
	}
	return out
}

// ---------- store ----------

func NewStore(dir string, hub *Hub) (*Store, error) {
	s := &Store{dir: dir, boards: map[string]*Board{}, projects: map[string]*Project{}, hub: hub, signals: openSignals(dir),
		talk: &talkBook{boards: map[string]*talkState{}, silent: map[string]int{}}}
	if err := os.MkdirAll(filepath.Join(dir, "projects"), 0o755); err != nil {
		return nil, err
	}
	s.poll()
	return s, nil
}

func (s *Store) projDir(p string) string { return filepath.Join(s.dir, "projects", p) }
func (s *Store) path(b *Board) string    { return filepath.Join(s.projDir(b.Project), b.ID+".json") }

func validElements(in []Element) []Element {
	out := make([]Element, 0, len(in))
	for _, e := range in {
		if e != nil && fixElement(e, "") == nil {
			out = append(out, e)
		}
	}
	return out
}

func (s *Store) infoLocked(b *Board) BoardInfo {
	return BoardInfo{ID: b.ID, Project: b.Project, Title: b.Title, Count: len(b.Elements), Pencil: len(b.Pencil),
		Rev: b.Rev, Updated: b.Updated, DrawingVersion: b.versionLocked()}
}

// versionLocked: the identity does not change with sizes the window writes back or with a restart.
// The digest of the contents keeps an old identity from being used after the JSON file was edited by hand.
func (b *Board) versionLocked() string {
	if b.drawingVersion == "" {
		hash := sha256.New()
		enc := json.NewEncoder(hash)
		_ = enc.Encode(b.ID)
		_ = enc.Encode(b.drawingEpoch)
		for _, e := range b.Elements {
			if isNote(str(e, "type")) {
				_ = enc.Encode(measuredText(e))
				continue
			}
			c := cloneMap(e)
			delete(c, "seed")
			_ = enc.Encode(c)
		}
		b.drawingVersion = fmt.Sprintf("%x", hash.Sum(nil)[:12])
	}
	return b.drawingVersion
}

// List gives all boards as a flat list (last changed first).
func (s *Store) List() []BoardInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]BoardInfo, 0, len(s.boards))
	for _, b := range s.boards {
		out = append(out, s.infoLocked(b))
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Updated.Equal(out[j].Updated) {
			return out[i].Updated.After(out[j].Updated)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Projects is the tree of the side bar: projects and the boards in them, latest work first.
func (s *Store) Projects() []ProjectInfo {
	boards := s.List()
	s.mu.Lock()
	defer s.mu.Unlock()
	byID := make(map[string]*ProjectInfo, len(s.projects))
	out := make([]*ProjectInfo, 0, len(s.projects))
	for _, p := range s.projects {
		pi := &ProjectInfo{ID: p.ID, Title: p.Title, Updated: p.Created, Boards: []BoardInfo{}}
		byID[p.ID] = pi
		out = append(out, pi)
	}
	for _, b := range boards {
		if pi := byID[b.Project]; pi != nil {
			pi.Boards = append(pi.Boards, b)
			if b.Updated.After(pi.Updated) {
				pi.Updated = b.Updated
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Updated.After(out[j].Updated) })
	res := make([]ProjectInfo, len(out))
	for i, p := range out {
		res[i] = *p
	}
	return res
}

func (s *Store) Get(id string) (BoardView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.boards[id]
	if b == nil {
		return BoardView{}, fmt.Errorf("%w: %s", ErrNoBoard, id)
	}
	sel := slices.Clone(b.Selection)
	if sel == nil {
		sel = []string{}
	}
	return BoardView{ID: b.ID, Project: b.Project, Title: b.Title, Rev: b.Rev, Elements: slices.Clone(b.Elements), Selection: sel, Updated: b.Updated, UserRev: b.UserRev, DrawingVersion: b.versionLocked(),
		Pencil: append([]Op{}, b.Pencil...), Rejected: slices.Clone(b.Rejected), Speech: b.Speech, Tour: b.Tour}, nil
}

// projectOf is the project of the board; empty if there is no such board.
func (s *Store) projectOf(board string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if b := s.boards[board]; b != nil {
		return b.Project
	}
	return ""
}

func (s *Store) ProjectTitle(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.projects[id]; p != nil {
		return p.Title
	}
	return id
}

// uniqueID makes an id from the title; if it was not given explicitly a clash adds -2, -3 …
func uniqueID(id, title, fallback string, taken func(string) bool) (string, error) {
	explicit := id != ""
	if id == "" {
		id = slugify(title)
	}
	if id == "" {
		id = fallback + "-" + newID()[:4]
	}
	if !idRe.MatchString(id) || id == "project" {
		return "", fmt.Errorf("invalid id %q (lower case letters, digits, - and _)", id)
	}
	if taken(id) {
		if explicit {
			return "", fmt.Errorf("%q is there already", id)
		}
		for n := 2; ; n++ {
			if c := fmt.Sprintf("%s-%d", id, n); !taken(c) {
				return c, nil
			}
		}
	}
	return id, nil
}

func (s *Store) CreateProject(id, title string) (ProjectInfo, error) {
	s.mu.Lock()
	id, err := uniqueID(id, title, "untitled-project", func(c string) bool { return s.projects[c] != nil })
	if err != nil {
		s.mu.Unlock()
		return ProjectInfo{}, err
	}
	if title == "" {
		title = id
	}
	p := &Project{ID: id, Title: title, Created: time.Now()}
	if err := os.MkdirAll(s.projDir(id), 0o755); err != nil {
		s.mu.Unlock()
		return ProjectInfo{}, err
	}
	s.projects[id] = p
	s.saveProjectLocked(p)
	s.mu.Unlock()
	s.hub.Broadcast("", Op{"type": "boards"})
	return ProjectInfo{ID: id, Title: title, Updated: p.Created, Boards: []BoardInfo{}}, nil
}

func (s *Store) saveProjectLocked(p *Project) {
	fields := map[string]any{"version": 1, "title": p.Title, "created": p.Created.Format(time.RFC3339)}
	if p.Root != "" {
		fields["root"] = p.Root
	}
	if len(p.Notes) > 0 {
		fields["code_notes"] = p.Notes
	}
	data := jsonBytes(fields)
	path := filepath.Join(s.projDir(p.ID), "project.json")
	if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
		log.Printf("project %s could not be saved: %v", p.ID, err)
		return
	}
	if info, err := os.Stat(path); err == nil {
		p.modTime = info.ModTime()
	}
}

// defaultBoardTitle: a board without a name yet; at the first mapping Claude looks at the drawing and names it.
const defaultBoardTitle = "New board"

// unnamed says whether the board still has the name it was opened with, in either language.
func unnamed(title string) bool { return title == defaultBoardTitle || title == "Yeni tahta" }

func (s *Store) Create(project, id, title string) (BoardInfo, error) {
	s.mu.Lock()
	if s.projects[project] == nil {
		s.mu.Unlock()
		return BoardInfo{}, fmt.Errorf("%w: %q", ErrNoProject, project)
	}
	id, err := uniqueID(id, title, "untitled-board", func(c string) bool { return s.boards[c] != nil })
	if err != nil {
		s.mu.Unlock()
		return BoardInfo{}, err
	}
	if title == "" {
		title = tr(defaultBoardTitle)
	}
	b := &Board{ID: id, Project: project, Title: title, Elements: []Element{}, Updated: time.Now()}
	s.boards[id] = b
	s.saveLocked(b)
	info := s.infoLocked(b)
	s.mu.Unlock()
	s.hub.Broadcast("", Op{"type": "boards"})
	return info, nil
}

// UpdateBoard renames the board and/or moves it to another project.
func (s *Store) UpdateBoard(id, title, project string) (BoardInfo, error) {
	s.mu.Lock()
	b := s.boards[id]
	if b == nil {
		s.mu.Unlock()
		return BoardInfo{}, fmt.Errorf("%w: %s", ErrNoBoard, id)
	}
	if project != "" && project != b.Project {
		if s.projects[project] == nil {
			s.mu.Unlock()
			return BoardInfo{}, fmt.Errorf("%w: %q", ErrNoProject, project)
		}
		if b.saveTimer != nil {
			b.saveTimer.Stop()
			b.saveTimer = nil
		}
		s.saveLocked(b)
		old := s.path(b)
		b.Project = project
		if err := os.Rename(old, s.path(b)); err != nil {
			b.Project = filepath.Base(filepath.Dir(old))
			s.mu.Unlock()
			return BoardInfo{}, err
		}
		_ = os.Remove(strings.TrimSuffix(old, ".json") + ".png")
	}
	if title = strings.TrimSpace(title); title != "" && title != b.Title {
		b.Title = title
		s.saveLocked(b)
	}
	info := s.infoLocked(b)
	s.mu.Unlock()
	s.hub.Broadcast("", Op{"type": "boards"})
	return info, nil
}

func (s *Store) RenameProject(id, title string) error {
	title = strings.TrimSpace(title)
	s.mu.Lock()
	p := s.projects[id]
	if p == nil {
		s.mu.Unlock()
		return fmt.Errorf("%w: %q", ErrNoProject, id)
	}
	if title != "" && title != p.Title {
		p.Title = title
		s.saveProjectLocked(p)
	}
	s.mu.Unlock()
	s.hub.Broadcast("", Op{"type": "boards"})
	return nil
}

func (s *Store) SetSelection(id string, ids []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if b := s.boards[id]; b != nil {
		b.Selection = ids
	}
}

// Apply applies the operations in order and all together: if one is wrong none is applied.
//
//	{"op":"put","element":{...}}            add or replace completely
//	{"op":"update","id":"..","props":{..}}  change fields (null = remove the field)
//	{"op":"remove","id":".."} / {"op":"remove","ids":[..]}
//	{"op":"order","ids":[..]}               drawing order (those not listed go last)
//	{"op":"replace","elements":[..]} / {"op":"clear"}
func (s *Store) Apply(id string, ops []Op, origin, author string) (int64, []string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.boards[id]
	if b == nil {
		return 0, nil, fmt.Errorf("%w: %s", ErrNoBoard, id)
	}
	added, err := s.applyLocked(b, ops, origin, author, nil, false)
	return b.Rev, added, err
}

// Edit is a change from the window: operations together with decisions about the pencil layer (decideLocked).
func (s *Store) Edit(id string, ops []Op, origin string, decided []string, restored []Op) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.boards[id]
	if b == nil {
		return 0, fmt.Errorf("%w: %s", ErrNoBoard, id)
	}
	for i, it := range restored {
		fixed, err := fixPencil(it)
		if err != nil {
			return 0, err
		}
		restored[i] = fixed
	}
	next := *b
	next.Rejected = slices.Clone(b.Rejected)
	old := b.Elements
	var before, yes, no []Op
	if len(decided)+len(restored) > 0 {
		before = slices.Concat([]Op{}, b.Pencil, restored)
		yes, no = decideLocked(&next, decided, restored, ops)
	}
	if _, err := s.applyLocked(&next, ops, origin, "", before, true); err != nil {
		return 0, err
	}
	*b = next
	s.signals.decided(b, old, yes, no, restored)
	settled := idSet(restored)
	for _, id := range decided {
		settled[id] = true
	}
	s.signals.edited(b, old, b.Elements, touchedIDs(old, ops), settled)
	s.touchedLocked(b, old, ops)
	return b.Rev, nil
}

// touchedIDs are the elements the operations touch; order does not change the drawing.
func touchedIDs(old []Element, ops []Op) map[string]bool {
	ids := idSet(ops)
	for _, op := range ops {
		for _, id := range toStrings(op["ids"]) {
			ids[id] = ids[id] || op["op"] != "order"
		}
		if op["op"] == "replace" || op["op"] == "clear" {
			list, _ := op["elements"].([]any)
			for _, x := range list {
				if e, ok := x.(map[string]any); ok {
					ids[str(e, "id")] = true
				}
			}
			for _, e := range old {
				ids[str(e, "id")] = true
			}
		}
	}
	return ids
}

func idSet(ops []Op) map[string]bool {
	ids := map[string]bool{}
	for _, op := range ops {
		ids[pencilID(op)] = true
	}
	return ids
}

// runOps applies the operations to a copy of the elements; out are the plain operations for the windows.
func runOps(from []Element, ops []Op, author string) (els []Element, out []Op, added []string, err error) {
	els = slices.Clone(from)
	out = make([]Op, 0, len(ops))
	fail := func(format string, a ...any) ([]Element, []Op, []string, error) {
		return nil, nil, nil, fmt.Errorf(format, a...)
	}

	for i, op := range ops {
		kind, _ := op["op"].(string)
		switch kind {
		case "put", "add":
			src, ok := op["element"].(map[string]any)
			if !ok {
				return fail("operation %d (%s): needs an \"element\" object", i, kind)
			}
			el := cloneMap(src)
			if err := fixElement(el, author); err != nil {
				return fail("operation %d: %v", i, err)
			}
			eid := el["id"].(string)
			if j := indexOf(els, eid); j >= 0 {
				els[j] = el
			} else {
				els = append(els, el)
				added = append(added, eid)
			}
			out = append(out, Op{"op": "put", "element": el})
		case "update":
			eid, _ := op["id"].(string)
			props, ok := op["props"].(map[string]any)
			if !ok {
				return fail("operation %d: update needs props: {\"op\":\"update\",\"id\":\"…\",\"props\":{…}}", i)
			}
			j := indexOf(els, eid)
			if j < 0 {
				return fail("operation %d: there is no element with the id %q", i, eid)
			}
			el := setProps(els[j], props)
			if err := fixElement(el, ""); err != nil {
				return fail("operation %d: %v", i, err)
			}
			els[j] = el
			out = append(out, Op{"op": "put", "element": el})
		case "remove", "delete":
			ids := toStrings(op["ids"])
			ids = append(ids, toStrings(op["id"])...)
			for _, rid := range ids {
				if j := indexOf(els, rid); j >= 0 {
					els = slices.Delete(els, j, j+1)
					out = append(out, Op{"op": "remove", "id": rid})
				}
			}
		case "order":
			want := toStrings(op["ids"])
			pos := make(map[string]int, len(want))
			for k, w := range want {
				pos[w] = k
			}
			slices.SortStableFunc(els, func(a, c Element) int {
				pa, oka := pos[a["id"].(string)]
				pc, okc := pos[c["id"].(string)]
				switch {
				case oka && okc:
					return pa - pc
				case oka:
					return -1
				case okc:
					return 1
				}
				return 0
			})
			ids := make([]any, len(els))
			for k, e := range els {
				ids[k] = e["id"]
			}
			out = append(out, Op{"op": "order", "ids": ids})
		case "replace", "clear":
			arr, _ := op["elements"].([]any)
			els = make([]Element, 0, len(arr))
			for _, x := range arr {
				m, ok := x.(map[string]any)
				if !ok {
					continue
				}
				el := cloneMap(m)
				if err := fixElement(el, author); err != nil {
					return fail("operation %d: %v", i, err)
				}
				els = append(els, el)
			}
			out = append(out, Op{"op": "replace", "elements": slices.Clone(els)})
		default:
			return fail("operation %d: unknown op %q (put, update, remove, order, replace, clear)", i, kind)
		}
	}
	return els, out, added, nil
}

// applyLocked applies the operations, starts the save and the broadcast. before: the pencil layer before this change
// (nil if the caller did not touch the layer).
func (s *Store) applyLocked(b *Board, ops []Op, origin, author string, before []Op, saveNow bool) ([]string, error) {
	els, out, added, err := runOps(b.Elements, ops, author)
	if err != nil {
		return nil, err
	}

	// If Claude moved a shape draw the arrows tied to it again. The window routes the user's own edits
	// itself and sends them (same algorithm, native/geometry.go).
	if author == "claude" {
		for _, i := range routeArrows(els) {
			out = append(out, Op{"op": "put", "element": els[i]})
		}
	}

	// accepting or throwing away a suggestion is not drawing: Claude does not have to look again
	pencilled := func(op Op) bool {
		return slices.ContainsFunc(before, func(it Op) bool { return pencilID(it) == pencilID(op) })
	}
	byHand := slices.DeleteFunc(slices.Clone(out), pencilled)
	changed := author != "claude" && !onlyMeasured(b.Elements, out) || author == "claude" && len(out) > 0
	prev := b.Elements // never changes: operations copy an element and change the copy (earlier states in the timeline, project.go)
	b.Elements = els
	b.Rev++
	if author != "claude" && changed && len(byHand) > 0 {
		b.UserRev = b.Rev
	}
	had := len(b.Pencil) > 0
	if before != nil {
		had = len(before) > 0
	}
	msg := Op{"type": "ops", "board": b.ID, "rev": b.Rev, "origin": origin, "ops": out}
	if prunePencil(b) || before != nil {
		msg["pencil"] = append([]Op{}, b.Pencil...)
	}
	if changed { // the window writing sizes back must not make the board look "changed"
		b.Updated = time.Now()
		b.drawingEpoch, b.drawingVersion = newID(), ""
	}
	if saveNow {
		if err := s.saveLocked(b); err != nil {
			return nil, err
		}
	} else {
		s.scheduleSaveLocked(b)
	}
	if changed && origin != markOrigin { // timeline: only a change that lasts (a drawing of the window that could not be written is taken back)
		s.journalLocked(b, author, out, added, prev)
	}
	s.hub.Broadcast(b.ID, msg)
	if had != (len(b.Pencil) > 0) { // the ✎ in the side bar
		s.hub.Broadcast("", Op{"type": "boards"})
	}
	return added, nil
}

func (s *Store) scheduleSaveLocked(b *Board) {
	if b.saveTimer != nil {
		b.saveTimer.Stop()
	}
	id := b.ID
	b.saveTimer = time.AfterFunc(300*time.Millisecond, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if b := s.boards[id]; b != nil {
			b.saveTimer = nil
			s.saveLocked(b)
		}
	})
}

// Flush writes all delayed board writes to disk at once (when closing).
func (s *Store) Flush() {
	s.mu.Lock()
	s.flushLocked()
	s.mu.Unlock()
	s.signals.flush()
}

func (s *Store) flushLocked() {
	for _, b := range s.boards {
		if b.saveTimer != nil && b.saveTimer.Stop() {
			b.saveTimer = nil
			_ = s.saveLocked(b)
		}
	}
}

func (s *Store) saveLocked(b *Board) error {
	text := formatBoard(b)
	if text == b.savedText {
		return nil
	}
	p := s.path(b)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, []byte(text), 0o644); err != nil {
		log.Printf("%s could not be saved: %v", b.ID, err)
		return ErrBoardSave
	}
	if err := os.Rename(tmp, p); err != nil {
		log.Printf("%s could not be saved: %v", b.ID, err)
		return ErrBoardSave
	}
	b.savedText = text
	_ = os.Chtimes(p, b.Updated, b.Updated) // after a restart Updated is read from the date of the file
	if info, err := os.Stat(p); err == nil {
		b.modTime = info.ModTime()
	}
	return nil
}

// SaveSnapshot also writes the requested picture next to the board (so that Claude Code can read it from the file).
func (s *Store) SaveSnapshot(id string, png []byte) {
	s.mu.Lock()
	b := s.boards[id]
	s.mu.Unlock()
	if b != nil {
		_ = os.WriteFile(strings.TrimSuffix(s.path(b), ".json")+".png", png, 0o644)
	}
}

// poll catches changes to the files from outside (once a second; mostly only a stat).
func (s *Store) poll() {
	pdirs, err := os.ReadDir(filepath.Join(s.dir, "projects"))
	if err != nil {
		return
	}
	seenB, seenP := map[string]bool{}, map[string]bool{}
	listChanged := false
	for _, pd := range pdirs {
		pid := pd.Name()
		if !pd.IsDir() || !idRe.MatchString(pid) {
			continue
		}
		seenP[pid] = true
		if s.syncProject(pid) {
			listChanged = true
		}
		entries, err := os.ReadDir(s.projDir(pid))
		if err != nil {
			continue
		}
		for _, en := range entries {
			id, ok := strings.CutSuffix(en.Name(), ".json")
			if !ok || en.IsDir() || id == "project" || !idRe.MatchString(id) || seenB[id] {
				continue // if two projects have the same id the first one counts
			}
			seenB[id] = true
			if info, err := en.Info(); err == nil && s.syncBoard(pid, id, info) {
				listChanged = true
			}
		}
	}
	s.mu.Lock()
	for id, b := range s.boards {
		if !seenB[id] && b.saveTimer == nil {
			delete(s.boards, id)
			listChanged = true
		}
	}
	for id := range s.projects {
		if !seenP[id] {
			delete(s.projects, id)
			listChanged = true
		}
	}
	s.mu.Unlock()
	if listChanged {
		s.hub.Broadcast("", Op{"type": "boards"})
	}
}

func (s *Store) syncProject(pid string) bool {
	path := filepath.Join(s.projDir(pid), "project.json")
	var mt time.Time
	info, statErr := os.Stat(path)
	if statErr == nil {
		mt = info.ModTime()
	}
	s.mu.Lock()
	p := s.projects[pid]
	same := p != nil && mt.Equal(p.modTime)
	s.mu.Unlock()
	if same {
		return false
	}
	var f struct {
		Title   string            `json:"title"`
		Created time.Time         `json:"created"`
		Root    string            `json:"root"`
		Notes   map[string]string `json:"code_notes"`
	}
	if statErr == nil {
		data, err := os.ReadFile(path)
		if err != nil || json.Unmarshal(data, &f) != nil {
			return false // may be half written
		}
	}
	if f.Title == "" {
		f.Title = pid
	}
	if f.Created.IsZero() {
		f.Created = mt
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if p = s.projects[pid]; p == nil {
		s.projects[pid] = &Project{ID: pid, Title: f.Title, Created: f.Created, Root: f.Root, Notes: f.Notes, modTime: mt}
		return true
	}
	changed := p.Title != f.Title
	p.Title, p.Root, p.Notes, p.modTime = f.Title, f.Root, f.Notes, mt
	return changed
}

func (s *Store) syncBoard(pid, id string, info os.FileInfo) bool {
	s.mu.Lock()
	b := s.boards[id]
	same := b != nil && b.Project == pid && info.ModTime().Equal(b.modTime)
	var rev int64
	if b != nil {
		rev = b.Rev
	}
	s.mu.Unlock()
	if same {
		return false
	}
	data, err := os.ReadFile(filepath.Join(s.projDir(pid), id+".json"))
	if err != nil {
		return false
	}
	f, err := parseBoard(data)
	if err != nil {
		return false // may be half written; the next round looks again
	}
	title := f.Title
	if title == "" {
		title = id
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b = s.boards[id]
	if b != nil && b.Rev != rev {
		return false // the board changed while the file was read; the next scan looks at the current file
	}
	if b == nil {
		s.boards[id] = &Board{ID: id, Project: pid, Title: title, Elements: validElements(f.Elements),
			Pencil: f.Pencil, Rejected: f.Rejected, Speech: f.Speech, Tour: f.Tour,
			savedText: string(data), modTime: info.ModTime(), Updated: info.ModTime(), drawingEpoch: f.DrawingEpoch}
		return true
	}
	listChanged := b.Project != pid
	b.Project = pid
	b.modTime = info.ModTime()
	if string(data) == b.savedText {
		return listChanged
	}
	b.Elements, b.Pencil, b.Rejected, b.Speech, b.Tour = validElements(f.Elements), f.Pencil, f.Rejected, f.Speech, f.Tour
	b.drawingEpoch, b.drawingVersion = f.DrawingEpoch, ""
	if title != b.Title {
		b.Title = title
		listChanged = true
	}
	b.Rev++
	b.UserRev = b.Rev
	b.Updated = time.Now()
	b.savedText = string(data)
	s.hub.Broadcast(id, Op{"type": "ops", "board": id, "rev": b.Rev, "origin": "file",
		"ops": []Op{{"op": "replace", "elements": slices.Clone(b.Elements)}}, "pencil": append([]Op{}, b.Pencil...)})
	log.Printf("%s/%s.json was changed from outside", pid, id)
	return listChanged
}

// ---------- plain view for Claude ----------

var defaults = map[string]any{
	"stroke": "#1e1e1e", "fill": "transparent", "fillStyle": "hachure", "strokeWidth": 2.0,
	"strokeStyle": "solid", "roughness": 1.0,
}

func round1(v float64) float64 { return math.Round(v*10)/10 + 0 } // +0: 0 instead of -0

// compactElement drops default values and the seed, rounds numbers and thins out long pen strokes.
func compactElement(e Element) Element {
	out := make(Element, len(e))
	for k, v := range e {
		if k == "seed" {
			continue
		}
		if d, ok := defaults[k]; ok && d == v {
			continue
		}
		switch x := v.(type) {
		case float64:
			out[k] = round1(x)
		default:
			out[k] = v
		}
	}
	if pts, ok := e["points"].([]any); ok {
		step := 1
		if len(pts) > 40 {
			step = (len(pts) + 39) / 40
		}
		np := make([]any, 0, len(pts)/step+1)
		for i := 0; i < len(pts); i += step {
			np = append(np, roundPoint(pts[i]))
		}
		if (len(pts)-1)%step != 0 {
			np = append(np, roundPoint(pts[len(pts)-1]))
		}
		out["points"] = np
	}
	return out
}

func roundPoint(p any) any {
	arr, ok := p.([]any)
	if !ok || len(arr) < 2 {
		return p
	}
	x, _ := arr[0].(float64)
	y, _ := arr[1].(float64)
	return []any{math.Round(x), math.Round(y)}
}
