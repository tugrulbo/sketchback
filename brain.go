package main

// Brain: the map above all projects. When Claude finishes a board it maps it in its own words
// (summary, concepts, decisions, open questions); what it learns in general is kept as notes.
// It reads the brain before starting new work. The server does the "cheap" part: indexes the text on
// the boards, marks boards whose map is out of date, joins concepts across projects.
// It does not call any AI; the meaning comes from Claude.
//
// 	<data>/brain.json   readable JSON (you may look at it; do not edit it while the server runs)

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

type BoardMap struct {
	Summary       string    `json:"summary"`
	Concepts      []string  `json:"concepts,omitempty"`
	Decisions     []string  `json:"decisions,omitempty"`
	Open          []string  `json:"open,omitempty"`
	Links         []Link    `json:"links,omitempty"`   // concept → verb → concept
	Same          []Alias   `json:"same,omitempty"`    // names of the same thing (proof.go)
	Changes       []Change  `json:"changes,omitempty"` // decisions that no longer hold; mapping does not delete them
	Recall        []Recall  `json:"recall,omitempty"`  // to be asked to the user days later
	Mapped        time.Time `json:"mapped"`
	SourceVersion string    `json:"source_version,omitempty"`

	Reading     []Reading       `json:"reading,omitempty"`     // how it read the drawing ("How I read it")
	Unsure      []string        `json:"unsure,omitempty"`      // places it is not sure it read correctly
	Suggestions []string        `json:"suggestions,omitempty"` // Claude's comment
	Order       []OrderQuestion `json:"order,omitempty"`       // which comes first? (order.go)
	Ordered     []string        `json:"ordered,omitempty"`     // questions about the order the user answered
	Replies     []Reply         `json:"replies,omitempty"`     // the user's answers; worked in at the next mapping
	Confirmed   bool            `json:"confirmed,omitempty"`   // the user said "correct"
}

type ProjectMap struct {
	Summary   string     `json:"summary"`
	Updated   time.Time  `json:"updated"`
	Facts     []Fact     `json:"facts,omitempty"`     // project facts and waiting proposals (review.go)
	Dismissed []string   `json:"dismissed,omitempty"` // proposals the user did not want
	Reviewed  *time.Time `json:"reviewed,omitempty"`
}

type Note struct {
	ID       string    `json:"id"`
	Text     string    `json:"text"`
	Concepts []string  `json:"concepts,omitempty"`
	Project  string    `json:"project,omitempty"`
	Created  time.Time `json:"created"`
}

type brainFile struct {
	Version  int                    `json:"version"`
	Projects map[string]*ProjectMap `json:"projects"`
	Boards   map[string]*BoardMap   `json:"boards"`
	Notes    []*Note                `json:"notes"`
	Requests map[string]time.Time   `json:"requests,omitempty"` // the user pressed Map, not mapped yet
	Reviews  map[string]time.Time   `json:"reviews,omitempty"`  // the user pressed Review (project)
	Seen     map[string]time.Time   `json:"seen,omitempty"`     // when the board was last looked at
	Archived map[string]time.Time   `json:"archived,omitempty"`

	Skills          []*Skill   `json:"skills,omitempty"` // skills.go
	SkillsDismissed []string   `json:"skills_dismissed,omitempty"`
	Learned         *time.Time `json:"learned,omitempty"` // when Claude last looked at the reactions

	Rules          []*Rule  `json:"rules,omitempty"` // rules.go
	RulesDismissed []string `json:"rules_dismissed,omitempty"`
	RulesSeeded    bool     `json:"rules_seeded,omitempty"`

	Glossary          []*Term  `json:"glossary,omitempty"` // glossary.go
	GlossaryDismissed []string `json:"glossary_dismissed,omitempty"`
}

type Brain struct {
	mu        sync.Mutex
	path      string
	data      brainFile
	store     *Store
	hub       *Hub
	saveTimer *time.Timer
}

func NewBrain(dir string, store *Store, hub *Hub) (*Brain, error) {
	b := &Brain{path: filepath.Join(dir, "brain.json"), store: store, hub: hub}
	b.data = brainFile{Version: 1, Projects: map[string]*ProjectMap{}, Boards: map[string]*BoardMap{}, Notes: []*Note{}}
	data, err := os.ReadFile(b.path)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		if err := json.Unmarshal(data, &b.data); err != nil {
			return nil, fmt.Errorf("brain.json could not be read: %w", err)
		}
		for _, r := range b.data.Rules {
			if r.Mark != nil {
				r.Mark.Color = either(oldRuleColors[r.Mark.Color], r.Mark.Color)
			}
		}
		for _, m := range b.data.Boards {
			for i := range m.Replies {
				m.Replies[i] = oldReply(m.Replies[i])
			}
		}
	}
	if b.data.Projects == nil {
		b.data.Projects = map[string]*ProjectMap{}
	}
	if b.data.Boards == nil {
		b.data.Boards = map[string]*BoardMap{}
	}
	if b.data.Notes == nil {
		b.data.Notes = []*Note{}
	}
	if !b.data.RulesSeeded {
		b.seedRulesLocked()
		b.changedLocked()
	}
	b.versionOldMaps()
	return b, nil
}

// versionOldMaps gives the maps from before source_version the version of their drawing if the board did not change after the map.
// Without it they count as out of date for ever and could not be approved. When in doubt the map stays out of date.
func (b *Brain) versionOldMaps() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.store.mu.Lock()
	defer b.store.mu.Unlock()
	changed := false
	for id, m := range b.data.Boards {
		if board := b.store.boards[id]; board != nil && m.SourceVersion == "" && !board.Updated.After(m.Mapped) {
			m.SourceVersion, changed = board.versionLocked(), true
		}
	}
	if changed {
		b.changedLocked()
	}
}

func (b *Brain) writeLocked() {
	data, err := json.MarshalIndent(b.data, "", "  ")
	if err == nil {
		tmp := b.path + ".tmp"
		if err = os.WriteFile(tmp, append(data, '\n'), 0o644); err == nil {
			err = os.Rename(tmp, b.path)
		}
	}
	if err != nil {
		log.Printf("the brain could not be saved: %v", err)
	}
}

// Flush writes a waiting brain write to disk at once (when closing).
func (b *Brain) Flush() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.saveTimer != nil && b.saveTimer.Stop() {
		b.saveTimer = nil
		b.writeLocked()
	}
}

func (b *Brain) changedLocked() {
	if b.saveTimer != nil {
		b.saveTimer.Stop()
	}
	b.saveTimer = time.AfterFunc(300*time.Millisecond, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.saveTimer = nil
		b.writeLocked()
	})
	b.hub.Broadcast("", Op{"type": "brain"})
}

func cleanList(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// ---------- writing ----------

// MapBoard updates the map: fields not given and old decisions stay, those given are added. Returns the user's answers on the previous map (so that they are not lost before they are worked in).
func (b *Brain) MapBoard(in mapBoardIn) ([]Reply, error) {
	if in.SourceVersion == "" {
		return nil, errors.New("source_version is required: take the version of the board you read from get_board or from the Map context")
	}
	v, err := b.store.Get(in.Board)
	if err != nil {
		return nil, err
	}
	if in.SourceVersion != v.DrawingVersion {
		return nil, ErrStaleMap
	}
	links, err := cleanLinks(in.Links)
	if err != nil {
		return nil, err
	}
	for i := range links {
		links[i].Elements = keepOn(v.Elements, links[i].Elements)
	}
	m := &BoardMap{Summary: strings.TrimSpace(in.Summary), Concepts: cleanList(in.Concepts),
		Decisions: cleanList(in.Decisions), Open: cleanList(in.Open), Links: links, Mapped: time.Now(),
		Unsure: cleanList(in.Unsure), Suggestions: cleanList(in.Suggestions), SourceVersion: in.SourceVersion}
	m.Order = cleanOrder(v.Elements, in.Order)
	for _, r := range in.Reading {
		if r.Text = strings.TrimSpace(r.Text); r.Text == "" {
			continue
		}
		r.Elements = keepOn(v.Elements, r.Elements)
		if err := b.checkFit(&r); err != nil {
			return nil, err
		}
		m.Reading = append(m.Reading, r)
	}
	siblings, err := b.boardsOf(v.Project)
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	old := b.data.Boards[in.Board]
	if m.Summary == "" && old == nil {
		return nil, errors.New("the first map needs a summary")
	}
	if old != nil {
		if !m.Mapped.After(old.Mapped) {
			m.Mapped = old.Mapped.Add(time.Nanosecond)
		}
		if err := m.mergeOld(old, cleanList(in.Remove)); err != nil {
			return nil, err
		}
	}
	// the map of this board is not written yet: the names on the other boards and the remaining ones of this one count
	names := bookOf(append(b.projectMapsLocked(slices.DeleteFunc(slices.Clone(siblings), func(id string) bool { return id == in.Board })), m))
	same, err := cleanSame(in.Same, names)
	if err != nil {
		return nil, err
	}
	m.Same = append(m.Same, same...)
	findProofs(m.Links, v.Elements, names)
	if old != nil {
		m.Reading = keepReading(m.Reading, old.Reading, in.Changed)
		m.settleOrder(old)
		m.Confirmed = old.Confirmed && !old.stale(in.SourceVersion) && len(in.Reading)+len(m.Unsure)+len(m.Order)+len(in.Changed)+len(same) == 0 && len(m.Decisions) == len(old.Decisions) &&
			!slices.ContainsFunc(m.Links, func(l Link) bool { return l.Confirmed == nil })
	}
	changes, commit, err := b.applyChangesLocked(v.Project, in.Board, m, in.Changed)
	if err != nil {
		return nil, err
	}
	var replies []Reply
	var recall []Recall
	if old != nil {
		replies, recall = old.Replies, old.Recall
	}
	if m.Recall, err = nextRecall(recall, in.Recall, m.Decisions, changes, m.Mapped); err != nil {
		return nil, err
	}
	for i := range m.Recall {
		m.Recall[i].Elements = keepOn(v.Elements, m.Recall[i].Elements)
	}
	b.store.mu.Lock()
	defer b.store.mu.Unlock()
	if current := b.store.boards[in.Board]; current == nil || current.versionLocked() != in.SourceVersion || current.Project != v.Project {
		return nil, ErrStaleMap
	}
	commit() // nothing below can fail
	b.data.Boards[in.Board] = m
	b.doubtLocked(v.Project, changes)
	b.repeatLocked(v.Project, in.Board, siblings)
	delete(b.data.Requests, in.Board)
	b.changedLocked()
	return replies, nil
}

// MapProject writes the summary. With facts (even an empty list) it is a review; returns the proposals that were not taken.
func (b *Brain) MapProject(project, summary string, facts []factIn) (skipped []string, err error) {
	boards, err := b.boardsOf(project)
	if err != nil {
		return nil, err
	}
	if summary = strings.TrimSpace(summary); summary == "" {
		return nil, errors.New("summary cannot be empty")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	pm := b.projectLocked(project)
	now := time.Now()
	if facts != nil {
		if skipped, err = b.proposeLocked(pm, boards, facts); err != nil {
			return nil, err
		}
		pm.Reviewed = &now
		delete(b.data.Reviews, project)
	}
	pm.Summary, pm.Updated = summary, now
	b.changedLocked()
	return skipped, nil
}

func (b *Brain) Remember(text string, concepts []string, project string) (string, error) {
	if strings.TrimSpace(text) == "" {
		return "", errors.New("text cannot be empty")
	}
	n := &Note{ID: "note-" + newID()[:6], Text: strings.TrimSpace(text), Concepts: cleanList(concepts),
		Project: project, Created: time.Now()}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.data.Notes = append(b.data.Notes, n)
	b.changedLocked()
	return n.ID, nil
}

func (b *Brain) Forget(id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	i := slices.IndexFunc(b.data.Notes, func(n *Note) bool { return n.ID == id })
	if i < 0 {
		return fmt.Errorf("there is no note with the id %q", id)
	}
	b.data.Notes = slices.Delete(b.data.Notes, i, i+1)
	b.changedLocked()
	return nil
}

// ---------- reading ----------

type BrainBoard struct {
	BoardInfo
	Map   *BoardMap `json:"map,omitempty"`
	Stale bool      `json:"stale"` // changed after the map
	Asked bool      `json:"asked"` // the user pressed Map, waiting
	Texts []string  `json:"-"`

	Changed []Change `json:"changed,omitempty"` // decisions of this board changed on other boards

	Idle       int  `json:"idle"`                 // days since it was last touched
	Faded      bool `json:"faded,omitempty"`      // faded: not used for a long time
	Archivable bool `json:"archivable,omitempty"` // archiving is suggested
	Approvable bool `json:"approvable,omitempty"` // its map waits for the user's "correct" on the Review card (review.go)
	Archived   bool `json:"archived,omitempty"`
}

type BrainProject struct {
	ID      string       `json:"id"`
	Title   string       `json:"title"`
	Summary string       `json:"summary,omitempty"`
	Boards  []BrainBoard `json:"boards"`
	Links   []BoardLink  `json:"links,omitempty"`

	Facts     []Fact     `json:"facts,omitempty"` // project fact; a proposal unless confirmed
	Reviewed  *time.Time `json:"reviewed,omitempty"`
	Reviewing bool       `json:"reviewing,omitempty"` // the user pressed Review, waiting

	names nameBook
}

type BrainConcept struct {
	Name   string   `json:"name"`
	Boards []string `json:"boards"`
	Notes  []string `json:"notes,omitempty"`
}

type BrainView struct {
	Projects []BrainProject `json:"projects"`
	Concepts []BrainConcept `json:"concepts"`
	Notes    []*Note        `json:"notes"`
	Tuning   Tuning         `json:"tuning"`
	Skills   []SkillView    `json:"skills,omitempty"`
	Rules    []Rule         `json:"rules"`
	Glossary []Term         `json:"glossary"`
}

// boardTexts collects the text on the board (text, label, note) in reading order: the cheap index of the server.
func boardTexts(els []Element) []string {
	var out []string
	for _, e := range els {
		for _, k := range []string{"text", "label"} {
			if s, _ := e[k].(string); strings.TrimSpace(s) != "" {
				out = append(out, strings.Join(strings.Fields(s), " "))
			}
		}
	}
	return out
}

func (b *Brain) View() BrainView {
	v := b.view()
	for i := range v.Projects { // the proofs look at the boards: outside the lock
		p := &v.Projects[i]
		p.Links = b.mergeLinks(p.Boards, p.names)
		for j := range p.Boards {
			if bv, err := b.store.Get(p.Boards[j].ID); err == nil {
				p.Boards[j].Texts = boardTexts(bv.Elements)
			}
		}
	}
	return v
}

func (b *Brain) view() BrainView {
	projects := b.store.Projects()
	b.mu.Lock()
	defer b.mu.Unlock()
	v := BrainView{Projects: make([]BrainProject, 0, len(projects)), Concepts: []BrainConcept{}, Notes: slices.Clone(b.data.Notes), Tuning: tuning(), Skills: b.skillViews(), Rules: []Rule{}, Glossary: []Term{}}
	for _, r := range b.data.Rules {
		v.Rules = append(v.Rules, *r)
	}
	for _, t := range b.data.Glossary {
		v.Glossary = append(v.Glossary, *t)
	}
	concepts := map[string]*BrainConcept{}
	changed := map[string][]Change{}
	for id, m := range b.data.Boards {
		for _, c := range m.Changes {
			if c.Board != id {
				changed[c.Board] = append(changed[c.Board], c)
			}
		}
	}
	addConcept := func(names nameBook, name, board, note string) {
		name = names.of(name)
		k := foldText(name)
		c := concepts[k]
		if c == nil {
			c = &BrainConcept{Name: strings.TrimSpace(name), Boards: []string{}}
			concepts[k] = c
		}
		if board != "" && !slices.Contains(c.Boards, board) {
			c.Boards = append(c.Boards, board)
		}
		if note != "" {
			c.Notes = append(c.Notes, note)
		}
	}
	books := map[string]nameBook{}
	for _, p := range projects {
		maps := make([]*BoardMap, len(p.Boards))
		for i, bi := range p.Boards {
			maps[i] = b.data.Boards[bi.ID]
		}
		names := bookOf(maps)
		books[p.ID] = names
		bp := BrainProject{ID: p.ID, Title: p.Title, Boards: make([]BrainBoard, 0, len(p.Boards)), names: names}
		if pm := b.data.Projects[p.ID]; pm != nil {
			bp.Summary, bp.Facts, bp.Reviewed = pm.Summary, slices.Clone(pm.Facts), pm.Reviewed
		}
		_, bp.Reviewing = b.data.Reviews[p.ID]
		for _, bi := range p.Boards {
			bb := BrainBoard{BoardInfo: bi, Changed: changed[bi.ID]}
			_, bb.Asked = b.data.Requests[bi.ID]
			if m := b.data.Boards[bi.ID]; m != nil {
				mc := *m
				bb.Map = &mc
				bb.Stale = m.stale(bi.DrawingVersion)
				for _, c := range m.Concepts {
					addConcept(names, c, bi.ID, "")
				}
				for _, l := range m.Links {
					addConcept(names, l.From, bi.ID, "")
					addConcept(names, l.To, bi.ID, "")
				}
			}
			b.ageLocked(&bb)
			bb.Approvable = approvable(bb)
			bp.Boards = append(bp.Boards, bb)
		}
		v.Projects = append(v.Projects, bp)
	}
	for _, n := range b.data.Notes {
		for _, c := range n.Concepts {
			addConcept(books[n.Project], c, "", n.ID)
		}
	}
	for _, c := range concepts {
		v.Concepts = append(v.Concepts, *c)
	}
	sort.Slice(v.Concepts, func(i, j int) bool {
		a, c := v.Concepts[i], v.Concepts[j]
		if la, lc := len(a.Boards)+len(a.Notes), len(c.Boards)+len(c.Notes); la != lc {
			return la > lc
		}
		return a.Name < c.Name
	})
	return v
}

func shorten(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// matches looks for q (already through foldText) in the fields.
func matches(q string, fields ...string) bool {
	for _, f := range fields {
		if strings.Contains(foldText(f), q) {
			return true
		}
	}
	return false
}

// BoardMapFor is the short map information added to the output of get_board.
func (b *Brain) BoardMapFor(id, version string) (*BoardMap, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	m := b.data.Boards[id]
	if m == nil {
		return nil, false
	}
	mc := *m
	return &mc, m.stale(version)
}

func (m *BoardMap) stale(version string) bool {
	return m.SourceVersion == "" || m.SourceVersion != version
}
