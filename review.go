package main

// Review: what repeats on several boards moves to the project facts, an unused board fades and is archived.
// Claude (or the server, when the same decision is on two boards) proposes, the user approves. Fading happens by itself;
// archiving and project facts only on the user's word. Decisions of an archived board still hold.

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	maxFacts = 5 // most proposals in one review
)

// Fact: something that holds on every board of the project. While Confirmed is empty it is only a proposal.
type Fact struct {
	ID        string     `json:"id"`
	Text      string     `json:"text"`
	Boards    []string   `json:"boards,omitempty"`    // boards it repeats on
	Decisions []string   `json:"decisions,omitempty"` // decisions it rests on, as in the maps
	Confirmed *time.Time `json:"confirmed,omitempty"`
	Changed   *Change    `json:"changed,omitempty"` // the decision it rests on changed; the user should look again
	Skill     bool       `json:"skill,omitempty"`   // on the card only: it is really a skill (cardFacts)
}

type factIn struct {
	Text      string   `json:"text" jsonschema:"something that holds in the whole project, one short sentence"`
	Boards    []string `json:"boards" jsonschema:"ids of the boards it is on, at least 2"`
	Decisions []string `json:"decisions,omitempty" jsonschema:"decisions it rests on, as written in the maps of those boards"`
}

// covers: is the decision already part of this fact?
func (f *Fact) covers(decision string) bool {
	return sameDecision(f.Text, decision) || findDecision(f.Decisions, decision) >= 0
}

func (f *Fact) valid() bool { return f.Confirmed != nil && f.Changed == nil }

func (pm *ProjectMap) known(text string) bool {
	return slices.ContainsFunc(pm.Facts, func(f Fact) bool { return f.covers(text) }) || findDecision(pm.Dismissed, text) >= 0
}

func (b *Brain) projectLocked(project string) *ProjectMap {
	pm := b.data.Projects[project]
	if pm == nil {
		pm = &ProjectMap{}
		b.data.Projects[project] = pm
	}
	return pm
}

func (b *Brain) boardsOf(project string) ([]string, error) {
	for _, p := range b.store.Projects() {
		if p.ID == project {
			ids := make([]string, len(p.Boards))
			for i, bi := range p.Boards {
				ids[i] = bi.ID
			}
			return ids, nil
		}
	}
	return nil, fmt.Errorf("%w: %q", ErrNoProject, project)
}

// proposeLocked writes Claude's proposals (in place of older ones still waiting); returns those not taken, with the reason.
func (b *Brain) proposeLocked(pm *ProjectMap, boards []string, in []factIn) (skipped []string, err error) {
	if len(in) > maxFacts {
		return nil, fmt.Errorf("at most %d facts: pick those that repeat most", maxFacts)
	}
	facts := slices.DeleteFunc(slices.Clone(pm.Facts), func(f Fact) bool { return f.Confirmed == nil })
	next := &ProjectMap{Facts: facts, Dismissed: pm.Dismissed}
	for _, f := range in {
		fact := Fact{ID: "fact-" + newID()[:6], Text: strings.TrimSpace(f.Text), Boards: cleanList(f.Boards), Decisions: cleanList(f.Decisions)}
		if fact.Text == "" {
			return nil, errors.New("facts: text cannot be empty")
		}
		for _, id := range fact.Boards {
			if !slices.Contains(boards, id) {
				return nil, fmt.Errorf("facts: %q is not a board of this project", id)
			}
		}
		if len(fact.Boards) < 2 {
			return nil, fmt.Errorf("facts: %q is on one board only; a project fact must repeat on at least 2 boards", fact.Text)
		}
		for _, d := range fact.Decisions {
			if !slices.ContainsFunc(fact.Boards, func(id string) bool {
				m := b.data.Boards[id]
				return m != nil && findDecision(m.Decisions, d) >= 0
			}) {
				return nil, fmt.Errorf("facts: the decision %q is not in the maps of these boards; write it unchanged or leave decisions empty", d)
			}
		}
		if next.known(fact.Text) {
			skipped = append(skipped, fact.Text)
			continue
		}
		next.Facts = append(next.Facts, fact)
	}
	pm.Facts = next.Facts
	return skipped, nil
}

// repeatLocked proposes a decision of the newly mapped board as a project fact if another board has it too.
func (b *Brain) repeatLocked(project, board string, boards []string) {
	m := b.data.Boards[board]
	for _, d := range m.Decisions {
		from := []string{board}
		for _, id := range boards {
			if o := b.data.Boards[id]; id != board && o != nil && findDecision(o.Decisions, d) >= 0 {
				from = append(from, id)
			}
		}
		if len(from) < 2 {
			continue
		}
		if pm := b.projectLocked(project); !pm.known(d) {
			pm.Facts = append(slices.Clone(pm.Facts), Fact{ID: "fact-" + newID()[:6], Text: d, Boards: from, Decisions: []string{d}})
		}
	}
}

// doubtLocked: when a decision changes the confirmed fact resting on it is marked and a waiting proposal is dropped.
func (b *Brain) doubtLocked(project string, changes []Change) {
	pm := b.data.Projects[project]
	if pm == nil || len(changes) == 0 {
		return
	}
	facts := []Fact{}
	for _, f := range pm.Facts {
		for _, c := range changes {
			if !f.covers(c.Old) {
				continue
			}
			f.Changed = &c
		}
		if f.Changed == nil || f.Confirmed != nil {
			facts = append(facts, f)
		}
	}
	pm.Facts = facts
}

// AnswerFact is the user's word: accept (with text: in its corrected form) or dismiss (never proposed again).
func (b *Brain) AnswerFact(project, id, action, text string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	pm := b.data.Projects[project]
	if pm == nil {
		return fmt.Errorf("%w: %q", ErrNoProject, project)
	}
	i := slices.IndexFunc(pm.Facts, func(f Fact) bool { return f.ID == id })
	if i < 0 {
		return errors.New(tr("this fact is gone"))
	}
	facts := slices.Clone(pm.Facts) // do not spoil the copies View gave out
	f := facts[i]
	seen := signal{Project: project, Kind: "fact_accept", Before: f.Text}
	switch action {
	case "accept":
		if text = strings.TrimSpace(text); text != "" {
			f.Text = text
		}
		if f.Text != seen.Before {
			seen.Kind, seen.After = "fact_fix", f.Text
		}
		if c := f.Changed; c != nil {
			f.Decisions = slices.DeleteFunc(slices.Clone(f.Decisions), func(d string) bool { return sameDecision(d, c.Old) })
			if c.New != "" {
				f.Decisions = append(f.Decisions, c.New)
			}
		}
		now := time.Now()
		f.Confirmed, f.Changed = &now, nil
		facts[i] = f
	case "dismiss":
		seen.Kind = "fact_dismiss"
		facts = slices.Delete(facts, i, i+1)
		pm.Dismissed = cleanList(append(slices.Clone(pm.Dismissed), append([]string{f.Text}, f.Decisions...)...))
	default:
		return fmt.Errorf("action cannot be %q: accept or dismiss", action)
	}
	pm.Facts = facts
	b.store.signals.add(seen)
	b.changedLocked()
	return nil
}

// ---------- fading and archive ----------

func (b *Brain) lastUsedLocked(bi BoardInfo) time.Time {
	t := bi.Updated
	if m := b.data.Boards[bi.ID]; m != nil && m.Mapped.After(t) {
		t = m.Mapped
	}
	if s := b.data.Seen[bi.ID]; s.After(t) {
		t = s
	}
	return t
}

// archivedLocked: drawing on an archived board takes it out of the archive by itself.
func (b *Brain) archivedLocked(bi BoardInfo) bool {
	at, ok := b.data.Archived[bi.ID]
	return ok && !bi.Updated.After(at.Add(2*time.Second))
}

// Touch: the board was opened or read; it stops being faded. Writes nothing for a board used recently.
func (b *Brain) Touch(v BoardView) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if time.Since(b.lastUsedLocked(BoardInfo{ID: v.ID, Updated: v.Updated})) < 24*time.Hour {
		return
	}
	b.seenLocked(v.ID)
	b.changedLocked()
}

func (b *Brain) seenLocked(board string) {
	if b.data.Seen == nil {
		b.data.Seen = map[string]time.Time{}
	}
	b.data.Seen[board] = time.Now()
}

// Archive puts the board into the archive or (on=false) takes it back / says "keep it": both reset the fading.
func (b *Brain) Archive(board string, on bool) error {
	if _, err := b.store.Get(board); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if on {
		if b.data.Archived == nil {
			b.data.Archived = map[string]time.Time{}
		}
		b.data.Archived[board] = time.Now()
		if board == exampleBoard {
			delete(b.data.Boards, board) // what Claude read from the example is not knowledge about the user
		}
	} else {
		delete(b.data.Archived, board)
		b.seenLocked(board)
	}
	b.changedLocked()
	return nil
}

// ageLocked writes how long the board has been forgotten.
func (b *Brain) ageLocked(bb *BrainBoard) {
	bb.Archived = b.archivedLocked(bb.BoardInfo)
	bb.Idle = int(time.Since(b.lastUsedLocked(bb.BoardInfo)).Hours() / 24)
	days := tuning()
	bb.Faded = !bb.Archived && bb.Idle >= days.FadeDays
	waiting := bb.Asked || bb.Map != nil && (len(bb.Map.Replies) > 0 || len(bb.Map.openConflicts()) > 0)
	bb.Archivable = !bb.Archived && bb.Idle >= days.ArchiveDays && !waiting
}

// ---------- request to Claude ----------

func reviewRequest(project string) string {
	return fmt.Sprintf(`Review: tidy up the brain of the project %[1]s.
1. The maps, decisions, links and notes are in this message; do not call get_brain again. Look at a board with get_board if needed.
2. Call map_project:
   - summary: purpose and present state of the project; no outdated sentence should stay.
   - facts: things that repeat on at least two boards and can now count for the whole project (the same decision, the same constraint, the
     same way of working; the words may differ). At most %[2]d, each one short sentence; with boards and the decisions it rests on.
     Only things the user decided or confirmed: not your own suggestion or guess. Do not propose what is
     a project fact already. If nothing repeats give facts: []; do not force it.
3. If the message has a REACTIONS part follow the rule there: write_skill if a behaviour repeats, else write nothing.
4. If valid decisions of two boards contradict each other do not correct them, tell the user in your message.
The user approves the proposals on the Review card; archiving boards is up to them too. Do not touch the drawings. One sentence is enough as a message.`,
		project, maxFacts)
}

func (b *Brain) RequestReview(project string) error {
	boards, err := b.boardsOf(project)
	if err != nil {
		return err
	}
	_, _, ready := b.skillsReady()
	b.mu.Lock()
	defer b.mu.Unlock()
	if pm := b.data.Projects[project]; !ready && pm != nil && pm.Reviewed != nil && !slices.ContainsFunc(boards, func(id string) bool {
		m := b.data.Boards[id]
		return m != nil && m.Mapped.After(*pm.Reviewed)
	}) {
		return errors.New(tr("the maps have not changed since the last review; nothing new would come out"))
	}
	if b.data.Reviews == nil {
		b.data.Reviews = map[string]time.Time{}
	}
	b.data.Reviews[project] = time.Now()
	b.changedLocked()
	return nil
}

func (b *Brain) CancelReview(project string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.data.Reviews, project)
	b.changedLocked()
}

// RequestedReviews are the projects waiting for a review.
func (b *Brain) RequestedReviews() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	ids := make([]string, 0, len(b.data.Reviews))
	for id := range b.data.Reviews {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// ownDecisions leaves out decisions already in the project facts; the digest should not say the same thing twice.
func (p BrainProject) ownDecisions(ds []string) (own []string, covered int) {
	for _, d := range ds {
		if slices.ContainsFunc(p.Facts, func(f Fact) bool { return f.valid() && f.covers(d) }) {
			covered++
		} else {
			own = append(own, d)
		}
	}
	return own, covered
}

// factNamed is the confirmed project fact with this text.
func (b *Brain) factNamed(project, text string) *Fact {
	if pm := b.data.Projects[project]; pm != nil {
		for i := range pm.Facts {
			if pm.Facts[i].Confirmed != nil && sameDecision(pm.Facts[i].Text, text) {
				return &pm.Facts[i]
			}
		}
	}
	return nil
}

// replaceFactsLocked: the user picked the new side of a contradiction, the project fact is updated directly.
func (b *Brain) replaceFactsLocked(project string, texts map[string]string) {
	if len(texts) == 0 {
		return
	}
	pm := b.projectLocked(project)
	facts := []Fact{}
	for _, f := range pm.Facts {
		if text, ok := texts[f.ID]; ok {
			if text == "" {
				continue
			}
			f.Text, f.Changed = text, nil
		}
		facts = append(facts, f)
	}
	pm.Facts = facts
}

// cardBadge is the button of a card in the side bar: whether it shows, and the number on its badge. Cards: native/sidecards.go.
type cardBadge struct {
	Show  bool `json:"show,omitempty"`
	Count int  `json:"count,omitempty"`
}

// approvable: "correct" is the only answer the map still needs. A map with a question is answered on its own board.
func approvable(bb BrainBoard) bool {
	m := bb.Map
	return m != nil && !m.Confirmed && !bb.Stale && !bb.Archived && !bb.Asked && bb.ID != exampleBoard &&
		len(m.Replies)+len(m.Unsure)+len(m.Order)+len(m.openConflicts()) == 0
}

// cardBadges Review: facts waiting for approval + facts to look at again + maps to approve + boards that could be archived;
// Recall: questions of boards not in the archive, counting those that are due.
func cardBadges(v BrainView, now time.Time) map[string]cardBadge {
	var review, recall cardBadge
	for _, p := range v.Projects {
		for _, f := range p.Facts {
			if f.Confirmed == nil || f.Changed != nil {
				review.Count++
			}
		}
		for _, b := range p.Boards {
			if b.Archivable {
				review.Count++
			}
			if b.Approvable {
				review.Count++
			}
			if b.Map == nil {
				continue
			}
			review.Show = true
			if b.Archived {
				continue
			}
			for _, r := range b.Map.Recall {
				if !r.Off {
					recall.Show = true
					if !r.Due.After(now) {
						recall.Count++
					}
				}
			}
		}
	}
	review.Show = review.Show || review.Count > 0
	return map[string]cardBadge{"review": review, "recall": recall}
}
