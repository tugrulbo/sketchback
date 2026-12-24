package main

// Knowledge map: concepts are linked with a verb ("stock → feeds → sales"), newly read things are compared with what is known
// (new / fits / contradicts) and the old version of a changed decision is kept with the reason. Claude writes the meaning;
// the server only joins, makes sure that no decision gets lost silently, and lays the map out.

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Link is the one relation between two concepts, with its proof.
type Link struct {
	From      string     `json:"from"`
	Verb      string     `json:"verb"`
	To        string     `json:"to"`
	Elements  []string   `json:"elements,omitempty"`  // elements that tell the link
	Confirmed *time.Time `json:"confirmed,omitempty"` // confirmed by the user
}

type linkIn struct {
	From     string   `json:"from" jsonschema:"concept (short name, e.g. stock); if it is in the brain use the same name"`
	Verb     string   `json:"verb" jsonschema:"relation, a short verb (e.g. feeds, needs, blocks, part of)"`
	To       string   `json:"to" jsonschema:"concept"`
	Elements []string `json:"elements,omitempty" jsonschema:"proof: ids of the elements that tell this. The server finds an arrow joining two named shapes itself, leave it out then"`
}

func (l Link) String() string { return l.From + " → " + l.Verb + " → " + l.To }

func (l Link) key() string {
	return foldText(l.From) + "\x00" + foldText(l.Verb) + "\x00" + foldText(l.To)
}

// BoardLink is a link in the project + the boards and the proof it came with.
type BoardLink struct {
	From   string   `json:"from"`
	Verb   string   `json:"verb"`
	To     string   `json:"to"`
	Boards []string `json:"boards"`
	Proofs []Proof  `json:"proofs"`
}

func (l BoardLink) String() string { return l.From + " → " + l.Verb + " → " + l.To }

// Change is a decision that no longer holds; an empty New means it was dropped and nothing replaced it.
type Change struct {
	Old   string    `json:"old"`
	New   string    `json:"new,omitempty"`
	Why   string    `json:"why,omitempty"`
	Board string    `json:"board"` // board on which the new decision was drawn
	Time  time.Time `json:"time"`
}

func (c Change) String() string {
	s := fmt.Sprintf("%q → ", c.Old)
	if c.New == "" {
		s += "dropped"
	} else {
		s += fmt.Sprintf("%q", c.New)
	}
	if c.Why != "" {
		s += " (reason: " + c.Why + ")"
	}
	return s + " · " + c.Time.Format("2006-01-02")
}

func joinChanges(cs []Change) string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.String()
	}
	return strings.Join(out, " · ")
}

type changeIn struct {
	Old   string `json:"old" jsonschema:"the old decision, as written in the map"`
	New   string `json:"new,omitempty" jsonschema:"the decision that replaces it; empty only if it was dropped"`
	Why   string `json:"why,omitempty" jsonschema:"why it changed (what the user said; leave it empty if you do not know)"`
	Board string `json:"board,omitempty" jsonschema:"if the old decision is in the map of another board, the id of that board"`
}

const (
	fitNew       = "new"
	fitKnown     = "fits"
	fitConflicts = "conflicts"
)

// foldText is a key for comparing: case, the Turkish i/ı and differences in spaces do not count.
var foldLetters = strings.NewReplacer("İ", "i", "I", "i", "ı", "i")

func foldText(s string) string {
	return strings.ToLower(foldLetters.Replace(strings.Join(strings.Fields(s), " ")))
}

func sameDecision(a, b string) bool {
	return strings.TrimRight(foldText(a), ".") == strings.TrimRight(foldText(b), ".")
}

func findDecision(list []string, d string) int {
	return slices.IndexFunc(list, func(o string) bool { return sameDecision(o, d) })
}

func cleanLinks(in []linkIn) ([]Link, error) {
	var out []Link
	for _, r := range in {
		l := Link{From: strings.TrimSpace(r.From), Verb: strings.TrimSpace(r.Verb), To: strings.TrimSpace(r.To), Elements: r.Elements}
		if l.From == "" || l.Verb == "" || l.To == "" {
			return nil, fmt.Errorf("incomplete link: %q (from, verb and to are required)", l.String())
		}
		if foldText(l.From) == foldText(l.To) {
			return nil, fmt.Errorf("the link ties a concept to itself: %q", l.String())
		}
		out = addLink(out, l)
	}
	return out, nil
}

// addLink: if the link is there already only its proof is renewed; its confirmation stays.
func addLink(list []Link, l Link) []Link {
	i := slices.IndexFunc(list, func(o Link) bool { return o.key() == l.key() })
	if i < 0 {
		return append(list, l)
	}
	if len(l.Elements) > 0 {
		list[i].Elements = l.Elements
	}
	return list
}

// checkFit checks the relation of a reading to what is known.
func (b *Brain) checkFit(r *Reading) error {
	r.Against, r.AgainstBoard = strings.TrimSpace(r.Against), strings.TrimSpace(r.AgainstBoard)
	switch r.Fit {
	case fitConflicts:
		if r.Against == "" {
			return fmt.Errorf("%q: if it conflicts write in against what it contradicts", r.Text)
		}
		if _, err := b.store.Get(r.AgainstBoard); err != nil {
			r.AgainstBoard = ""
		}
	case "", fitNew, fitKnown:
		r.Against, r.AgainstBoard = "", ""
	default:
		return fmt.Errorf("fit cannot be %q: new, fits or conflicts", r.Fit)
	}
	return nil
}

// mergeOld takes what was not given from the old map: decisions always stay (only changed drops them), the others leave with remove.
func (m *BoardMap) mergeOld(old *BoardMap, remove []string) error {
	if m.Summary == "" {
		m.Summary = old.Summary
	}
	gone := map[string]bool{}
	for _, r := range remove {
		if findDecision(old.Decisions, r) >= 0 {
			return fmt.Errorf("remove: %q is a decision; if the user changed it write the old one and the reason with changed", r)
		}
		gone[foldText(strings.TrimRight(strings.ReplaceAll(r, "->", "→"), " ✓✎"))] = true
	}
	merge := func(was, add []string) []string {
		out := slices.DeleteFunc(slices.Clone(was), func(s string) bool { return gone[foldText(s)] })
		for _, s := range add {
			if findDecision(out, s) < 0 {
				out = append(out, s)
			}
		}
		return out
	}
	m.Decisions, m.Concepts, m.Open = merge(old.Decisions, m.Decisions), merge(old.Concepts, m.Concepts), merge(old.Open, m.Open)
	links := slices.DeleteFunc(slices.Clone(old.Links), func(l Link) bool { return gone[foldText(l.String())] })
	for _, l := range m.Links {
		links = addLink(links, l)
	}
	m.Links = links
	m.Same = append(slices.DeleteFunc(slices.Clone(old.Same), func(a Alias) bool { return gone[foldText(a.String())] }), m.Same...)
	return nil
}

// keepReading keeps the old reading if no new one was given; a contradiction solved with changed no longer counts as one.
func keepReading(next, old []Reading, changed []changeIn) []Reading {
	if len(next) > 0 {
		return next
	}
	next = slices.Clone(old)
	for i, r := range next {
		if r.Fit == fitConflicts && slices.ContainsFunc(changed, func(c changeIn) bool { return sameDecision(c.Old, r.Against) }) {
			next[i].Fit, next[i].Against, next[i].AgainstBoard = fitNew, "", ""
		}
	}
	return next
}

// applyChangesLocked works the decision changes from changed into the new map (m) and the history.
// Returns the new changes of this call and the last step (commit), which touches the maps of other boards.
func (b *Brain) applyChangesLocked(project, board string, m *BoardMap, changed []changeIn) (changes []Change, commit func(), err error) {
	old := b.data.Boards[board]
	if old != nil {
		m.Changes = slices.Clone(old.Changes)
	}
	type removal struct {
		target *BoardMap
		change Change
	}
	var elsewhere []removal
	facts := map[string]string{} // project fact that changes directly: id → new text (empty: it goes)
	var retired []string
	for _, c := range changed {
		ch := Change{Old: strings.TrimSpace(c.Old), New: strings.TrimSpace(c.New), Why: strings.TrimSpace(c.Why), Board: board, Time: time.Now()}
		if ch.Old == "" {
			return nil, nil, errors.New("changed: old cannot be empty")
		}
		if sameDecision(ch.Old, ch.New) {
			return nil, nil, fmt.Errorf("changed: the old and the new decision are the same: %q", ch.Old)
		}
		from, target := strings.TrimSpace(c.Board), old
		if from == "" {
			from = board
		}
		if from != board {
			target = b.data.Boards[from]
		}
		if f := b.factNamed(project, ch.Old); f != nil && (target == nil || findDecision(target.Decisions, ch.Old) < 0) {
			facts[f.ID] = ch.New
			m.Changes = append(m.Changes, ch)
			if ch.New != "" && findDecision(m.Decisions, ch.New) < 0 {
				m.Decisions = append(m.Decisions, ch.New)
			}
			continue
		}
		if target == nil {
			return nil, nil, fmt.Errorf("changed: the board %q has no map", from)
		}
		at := findDecision(target.Decisions, ch.Old)
		known := slices.ContainsFunc(target.Changes, func(o Change) bool { return sameDecision(o.Old, ch.Old) && sameDecision(o.New, ch.New) })
		switch {
		case at >= 0:
			ch.Old = target.Decisions[at]
			changes = append(changes, ch)
			if from == board {
				m.Changes = append(m.Changes, ch)
			} else {
				elsewhere = append(elsewhere, removal{target, ch})
			}
		case !known: // known: map_board was called a second time with the same change, it is in the history already
			return nil, nil, fmt.Errorf("changed: the decision %q is not in the map of %s; the decisions there: %s", ch.Old, from, strings.Join(target.Decisions, " · "))
		}
		if from == board {
			retired = append(retired, ch.Old)
		}
		if ch.New != "" && findDecision(m.Decisions, ch.New) < 0 {
			m.Decisions = append(m.Decisions, ch.New)
		}
	}
	replacement := func(d string) bool {
		return slices.ContainsFunc(changed, func(c changeIn) bool { return sameDecision(c.New, d) })
	}
	m.Decisions = slices.DeleteFunc(m.Decisions, func(d string) bool { return findDecision(retired, d) >= 0 && !replacement(d) })
	return changes, func() {
		b.replaceFactsLocked(project, facts)
		for _, r := range elsewhere {
			// View gives the maps as shallow copies that can be read outside the lock: do not change a slice in place.
			if at := findDecision(r.target.Decisions, r.change.Old); at >= 0 {
				r.target.Decisions = append(slices.Clone(r.target.Decisions[:at]), r.target.Decisions[at+1:]...)
			}
			r.target.Changes = append(slices.Clone(r.target.Changes), r.change)
			r.target.Recall = slices.DeleteFunc(slices.Clone(r.target.Recall), func(q Recall) bool { return q.About != "" && sameDecision(q.About, r.change.Old) })
		}
	}, nil
}

// openConflicts are the contradictions the user has not decided yet.
func (m *BoardMap) openConflicts() []string {
	var out []string
	for _, r := range m.Reading {
		if r.Fit == fitConflicts {
			s := fmt.Sprintf("%q ↔ earlier %q", r.Text, r.Against)
			if r.AgainstBoard != "" {
				s += " (" + r.AgainstBoard + ")"
			}
			out = append(out, s)
		}
	}
	return out
}

// relatedLinks are the links matching the search and those one step away from them (remembering by association).
func relatedLinks(links []BoardLink, q string, names nameBook) []BoardLink {
	near, named := map[string]bool{}, foldText(names.of(q))
	for _, l := range links {
		if matches(q, l.From, l.Verb, l.To) || matches(named, l.From, l.To) {
			near[foldText(l.From)], near[foldText(l.To)] = true, true
		}
	}
	var out []BoardLink
	for _, l := range links {
		if near[foldText(l.From)] || near[foldText(l.To)] {
			out = append(out, l)
		}
	}
	return out
}

// Knowledge is the knowledge map of the project as placed elements (drawn in the brain view).
func (b *Brain) Knowledge(project string) ([]Element, error) {
	v := b.View()
	i := slices.IndexFunc(v.Projects, func(p BrainProject) bool { return p.ID == project })
	if i < 0 {
		return nil, fmt.Errorf("%w: %q", ErrNoProject, project)
	}
	links := v.Projects[i].Links
	if len(links) == 0 {
		return []Element{}, nil
	}
	in := diagramIn{ID: "knowledge", Direction: "right"}
	names := v.Projects[i].names
	ids, boards := map[string]string{}, map[string][]string{}
	node := func(name string, from []string) string {
		k := foldText(name)
		if ids[k] == "" {
			ids[k] = fmt.Sprintf("concept-%d", len(ids))
			in.Nodes = append(in.Nodes, diagramNode{ID: ids[k], Label: wrapWords(name, 18), Shape: "ellipse"})
		}
		for _, f := range from {
			if !slices.Contains(boards[k], f) {
				boards[k] = append(boards[k], f)
			}
		}
		return ids[k]
	}
	titles := map[string]string{}
	for _, bb := range v.Projects[i].Boards {
		titles[bb.ID] = bb.Title
	}
	pair := map[[2]string]int{} // verbs between the same two concepts are gathered on one arrow
	proofs, tips := map[[2]string]Proof{}, map[[2]string]string{}
	for _, l := range links {
		k := [2]string{node(l.From, l.Boards), node(l.To, l.Boards)}
		if p, ok := proofs[k]; !ok || l.best().state() > p.state() {
			proofs[k] = l.best()
		}
		tips[k] += l.String() + "\n"
		for _, p := range l.Proofs {
			tips[k] += "   " + titles[p.Board] + ": " + p.String() + "\n"
		}
		if e, ok := pair[k]; ok {
			in.Edges[e].Label += ", " + l.Verb
			continue
		}
		pair[k] = len(in.Edges)
		in.Edges = append(in.Edges, diagramEdge{From: k[0], To: k[1], Label: l.Verb})
	}
	concepts := map[string]Proof{}
	for k, id := range ids { // a concept on several boards is filled, one on a single board is light
		n := slices.IndexFunc(in.Nodes, func(n diagramNode) bool { return n.ID == id })
		in.Nodes[n].Color = "gray"
		if len(boards[k]) > 1 {
			in.Nodes[n].Color = "purple"
		}
		name := strings.ReplaceAll(in.Nodes[n].Label, "\n", " ")
		concepts[id] = b.nodeProof(name, boards[k], links, names)
		tip := name
		if o := names.others(name); len(o) > 0 {
			tip += tr("\n   other name: ") + strings.Join(o, ", ")
		}
		for _, f := range boards[k] {
			tip += "\n   " + titles[f]
		}
		tips[[2]string{id}] = tip
	}
	ops, _, _, err := buildDiagram(in, nil)
	if err != nil {
		return nil, err
	}
	els := make([]Element, 0, len(ops))
	for i, op := range ops {
		if e, ok := op["element"].(Element); ok {
			e["seed"] = float64(100 + i) // the same drawing every time
			p, k := concepts[str(e, "id")], [2]string{str(e, "id")}
			if str(e, "type") == "arrow" { // solid: drawn or confirmed by the user, dashed: Claude's reading
				k = [2]string{str(e, "from"), str(e, "to")}
				p = proofs[k]
				e["strokeStyle"], e["stroke"] = "dashed", "#868e96"
				if p.state() != linkGuess {
					e["strokeStyle"], e["strokeWidth"] = "solid", 3.0
					e["stroke"] = map[int]string{linkDrawn: "#1971c2", linkConfirmed: "#2f9e44"}[p.state()]
				}
			}
			if p.Board != "" {
				e["proof"] = Proof{Board: p.Board, Elements: p.Elements}
			}
			e["tip"] = strings.TrimSpace(tips[k])
			els = append(els, e)
		}
	}
	routeArrows(els)
	return els, nil
}

func wrapWords(s string, n int) string {
	var lines []string
	for _, w := range strings.Fields(s) {
		if k := len(lines) - 1; k >= 0 && len([]rune(lines[k]))+1+len([]rune(w)) <= n {
			lines[k] += " " + w
		} else {
			lines = append(lines, w)
		}
	}
	return strings.Join(lines, "\n")
}
