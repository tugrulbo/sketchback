package main

// Skills: the "how to do it" memory of the brain. When the user's reactions (signals.go) show the same tendency on two different boards
// Claude writes a draft (write_skill) and the user approves it on the Review card; an unapproved skill does not work. In the digest Claude
// sees only name and time, it opens the steps when the work fits (get_skill). A skill is only text, it does not run code.
// No score is stored: it is worked out from the reactions that came later on the board where the skill was opened, and corrects itself with Ctrl+Z.

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	maxSkills      = 20 // approved; each is one line in every digest of the brain
	maxSkillDrafts = 3  // so that the card does not fill up
	maxSkillSteps  = 6
	maxSkillUses   = 30
	skillCredit    = 24 * time.Hour // reactions within this time after a skill was opened count for it
	signalsNeeded  = 3              // fewest correcting reactions before Claude is told "a skill can be written"
	shownSignals   = 80
)

type skillBody struct {
	Name     string   `json:"name"`
	When     string   `json:"when"`
	Steps    []string `json:"steps"`
	Boards   []string `json:"boards,omitempty"`   // boards the evidence came from
	Evidence []string `json:"evidence,omitempty"` // the reactions themselves: the record is full at 500, the evidence should stay
}

type skillUse struct {
	Board string    `json:"board"`
	Time  time.Time `json:"time"`
}

type Skill struct {
	ID string `json:"id"`
	skillBody
	Project   string     `json:"project,omitempty"` // holds in this project only; empty: in all of them
	Home      string     `json:"home"`              // project whose card shows it
	Created   time.Time  `json:"created"`
	Confirmed *time.Time `json:"confirmed,omitempty"`
	Draft     *skillBody `json:"draft,omitempty"` // new version of an approved skill, waiting
	Uses      []skillUse `json:"uses,omitempty"`
}

type SkillView struct {
	Skill
	Good int  `json:"good"` // suggestions accepted on the board where it was opened
	Bad  int  `json:"bad"`  // thrown away, corrected, deleted
	Weak bool `json:"weak,omitempty"`
}

type writeSkillIn struct {
	ID       string   `json:"id,omitempty" jsonschema:"id of the existing skill if you are rewriting it; the old version holds until the new one is approved"`
	Name     string   `json:"name" jsonschema:"short name (e.g. correcting flow charts)"`
	When     string   `json:"when" jsonschema:"when to use it, one short sentence; whether it fits the work is decided by this"`
	Steps    []string `json:"steps" jsonschema:"how to do it: at most 6 short steps that can be followed"`
	Evidence []string `json:"evidence" jsonschema:"ids of the reactions it rests on (get_signals); from at least two different boards"`
	Project  string   `json:"project,omitempty" jsonschema:"project id if it holds in one project only"`
}

type getSkillIn struct {
	Skill string `json:"skill" jsonschema:"id of the skill"`
	Board string `json:"board" jsonschema:"the board you are working on; whether the skill helps is measured by the reactions there"`
}

type noneIn struct{}

// ---------- text the user sees ----------

const (
	skillWhen    = "When: " // shown in the user's language
	skillWhenOld = "Ne zaman:"
)

func (s skillBody) String() string {
	out := s.Name + "\n" + tr(skillWhen) + s.When
	for i, step := range s.Steps {
		out += fmt.Sprintf("\n%d. %s", i+1, step)
	}
	return out
}

var stepNumber = regexp.MustCompile(`^(\d+[.)]|[-•])\s*`)

// parseSkill reads the text the user corrected on the card.
func parseSkill(text string) (s skillBody, err error) {
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		when, isWhen := strings.CutPrefix(line, strings.TrimSpace(skillWhen))
		if !isWhen {
			when, isWhen = strings.CutPrefix(line, skillWhenOld)
		}
		switch {
		case line == "":
		case s.Name == "":
			s.Name = line
		case isWhen && s.When == "":
			s.When = strings.TrimSpace(when)
		default:
			s.Steps = append(s.Steps, strings.TrimSpace(stepNumber.ReplaceAllString(line, "")))
		}
	}
	return s, s.check()
}

func (s *skillBody) check() error {
	s.Name, s.When = strings.TrimSpace(s.Name), strings.TrimSpace(s.When)
	s.Steps = cleanList(s.Steps)
	size := func(t string) int { return len([]rune(t)) }
	switch {
	case s.Name == "" || s.When == "" || len(s.Steps) == 0:
		return errors.New(tr("a skill needs a name, a \"When:\" line and at least one step"))
	case size(s.Name) > 60 || size(s.When) > 200:
		return errors.New(tr("the name of a skill can have at most 60 characters, its time at most 200"))
	case len(s.Steps) > maxSkillSteps || slices.ContainsFunc(s.Steps, func(t string) bool { return size(t) > 240 }):
		return fmt.Errorf(tr("a skill has at most %d short steps (at most 240 characters each)"), maxSkillSteps)
	case strings.Contains(s.Name+s.When+strings.Join(s.Steps, ""), "\n"):
		return errors.New(tr("every field of a skill must be a single line"))
	}
	return nil
}

// ---------- writing, approving, using ----------

func (b *Brain) skillLocked(id string) *Skill {
	for _, s := range b.data.Skills {
		if s.ID == id {
			return s
		}
	}
	return nil
}

// WriteSkill puts the draft before the user. A skill without evidence or resting on one board is not taken.
func (b *Brain) WriteSkill(in writeSkillIn) (string, error) {
	body := skillBody{Name: in.Name, When: in.When, Steps: in.Steps}
	if err := body.check(); err != nil {
		return "", err
	}
	if in.Project != "" {
		if _, err := b.boardsOf(in.Project); err != nil {
			return "", err
		}
	}
	home := in.Project
	list := b.store.signals.newest()
	for _, id := range cleanList(in.Evidence) {
		i := slices.IndexFunc(list, func(x signal) bool { return x.ID == id })
		if i < 0 {
			return "", fmt.Errorf("evidence: there is no reaction with the id %q; use the ids from get_signals", id)
		}
		body.Evidence = append(body.Evidence, list[i].text())
		if bd := list[i].Board; bd != "" && !slices.Contains(body.Boards, bd) {
			body.Boards = append(body.Boards, bd)
		}
		if home == "" {
			home = list[i].Project
		}
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if in.ID != "" {
		s := b.skillLocked(in.ID)
		switch {
		case s == nil:
			return "", fmt.Errorf("there is no skill with the id %q", in.ID)
		case len(body.Evidence) == 0:
			return "", errors.New("evidence: give at least one reaction that shows why it changed")
		case s.Confirmed == nil:
			body.Boards = cleanList(append(body.Boards, s.Boards...))
			body.Evidence = cleanList(append(body.Evidence, s.Evidence...))
			s.skillBody = body
		default:
			s.Draft = &body
		}
		b.changedLocked()
		return s.ID, nil
	}
	if len(body.Boards) < 2 {
		return "", errors.New("evidence: needs reactions from at least two different boards; something that happened once is not a skill")
	}
	drafts, known := 0, 0
	for _, s := range b.data.Skills {
		if foldText(s.Name) == foldText(body.Name) {
			return "", fmt.Errorf("there is a skill with this name: %s; give id to change it", s.ID)
		}
		if s.Confirmed == nil {
			drafts++
		} else {
			known++
		}
	}
	switch {
	case slices.ContainsFunc(b.data.SkillsDismissed, func(t string) bool { return foldText(t) == foldText(body.Name) }):
		return "", fmt.Errorf("the user did not want the skill %q", body.Name)
	case drafts >= maxSkillDrafts:
		return "", fmt.Errorf("%d drafts are waiting for the user's approval; let them look at those first", drafts)
	case known >= maxSkills:
		return "", fmt.Errorf("there are %d skills: instead of a new one give an id and merge", known)
	}
	s := &Skill{ID: "skill-" + newID()[:6], skillBody: body, Project: in.Project, Home: home, Created: time.Now()}
	b.data.Skills = append(b.data.Skills, s)
	b.changedLocked()
	return s.ID, nil
}

// AnswerSkill is the user's word: accept (with text: in its corrected form) or dismiss. If a new version is waiting the word is about that.
func (b *Brain) AnswerSkill(id, action, text string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.skillLocked(id)
	if s == nil {
		return errors.New(tr("this skill is gone"))
	}
	switch action {
	case "accept":
		body := s.skillBody
		if s.Draft != nil {
			body = *s.Draft
		}
		if strings.TrimSpace(text) != "" {
			fixed, err := parseSkill(text)
			if err != nil {
				return err
			}
			body.Name, body.When, body.Steps = fixed.Name, fixed.When, fixed.Steps
		}
		now := time.Now()
		s.skillBody, s.Confirmed, s.Draft, s.Uses = body, &now, nil, nil // the new version starts with a score of zero
	case "dismiss", "delete": // delete removes all of it, with a waiting new version
		if s.Draft != nil && action == "dismiss" {
			s.Draft = nil
			break
		}
		b.data.Skills = slices.DeleteFunc(slices.Clone(b.data.Skills), func(x *Skill) bool { return x == s })
		b.data.SkillsDismissed = cleanList(append(slices.Clone(b.data.SkillsDismissed), s.Name))
	default:
		return fmt.Errorf("action cannot be %q: accept, dismiss or delete", action)
	}
	b.changedLocked()
	return nil
}

// UseSkill are the steps of the skill; the board it was opened on is recorded for the score.
func (b *Brain) UseSkill(id, board string) (string, error) {
	if _, err := b.store.Get(board); err != nil {
		return "", err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.skillLocked(id)
	if s == nil {
		return "", fmt.Errorf("there is no skill with the id %q", id)
	}
	if s.Confirmed == nil {
		return "", errors.New("the user has not approved this skill yet; do not use it")
	}
	if !slices.ContainsFunc(s.Uses, func(u skillUse) bool { return u.Board == board && time.Since(u.Time) < skillCredit }) {
		uses := append(slices.Clone(s.Uses), skillUse{board, time.Now()})
		s.Uses = uses[max(0, len(uses)-maxSkillUses):]
		b.changedLocked()
	}
	return s.skillBody.String(), nil
}

// skillViews are all skills with their scores. Call it holding b.mu.
func (b *Brain) skillViews() []SkillView {
	if len(b.data.Skills) == 0 {
		return nil
	}
	list := b.store.signals.newest()
	out := make([]SkillView, len(b.data.Skills))
	for i, s := range b.data.Skills {
		v := SkillView{Skill: *s}
		for _, x := range list {
			if !slices.ContainsFunc(s.Uses, func(u skillUse) bool {
				return u.Board == x.Board && x.Time.After(u.Time) && x.Time.Sub(u.Time) < skillCredit
			}) {
				continue
			}
			switch x.Kind {
			case "accept":
				v.Good += len(x.Items) + x.More
			case "reject", "edit", "remove":
				v.Bad += len(x.Items) + x.More
			}
		}
		v.Weak = v.Bad >= 3 && v.Bad > v.Good
		out[i] = v
	}
	return out
}

// cardFacts: the approval card uses the same lines as project facts: skills are mixed in there.
func cardFacts(v BrainView) {
	for i := range v.Projects {
		p := &v.Projects[i]
		for _, s := range v.Skills {
			if s.Home != p.ID {
				continue
			}
			f := Fact{ID: s.ID, Skill: true, Confirmed: s.Confirmed, Text: tr("Skill: ") + s.Name + ". " + s.When}
			if body := s.Draft; body != nil || s.Confirmed == nil {
				if body == nil {
					body = &s.skillBody
				}
				f.Confirmed, f.Text, f.Boards = nil, body.String(), body.Boards
			}
			p.Facts = append(p.Facts, f)
		}
	}
}

// ---------- text for Claude ----------

// corrective: a reaction showing that Claude should have done something differently.
func corrective(x signal) bool {
	return x.Board != "" && slices.Contains([]string{"reject", "edit", "remove", "reply"}, x.Kind)
}

// skillsReady: has a new correction come in and are the reactions spread over more than one board? Whether they repeat is for Claude to decide.
func (b *Brain) skillsReady() (n, boards int, ready bool) {
	b.mu.Lock()
	learned := b.data.Learned
	b.mu.Unlock()
	from, fresh := map[string]bool{}, false
	for _, x := range b.store.signals.newest() {
		if corrective(x) {
			n++
			from[x.Board] = true
			fresh = fresh || learned == nil || x.Time.After(*learned)
		}
	}
	return n, len(from), fresh && n >= signalsNeeded && len(from) > 1
}

func skillLines(skills []SkillView, project, q string) string {
	var sb strings.Builder
	for _, s := range skills {
		if s.Confirmed == nil || q != "" && !matches(q, append([]string{s.Name, s.When}, s.Steps...)...) ||
			q == "" && project != "" && s.Project != "" && s.Project != project {
			continue
		}
		fmt.Fprintf(&sb, "- [%s] %s: %s\n", s.ID, s.Name, s.When)
	}
	if sb.Len() == 0 {
		return ""
	}
	return "\nSKILLS (approved by the user; before you draw or answer open the one that fits with get_skill and follow it):\n" + sb.String()
}

var reactionNames = map[string]string{
	"accept": "accepted", "reject": "threw away", "edit": "corrected Claude's drawing", "remove": "deleted from Claude's drawing",
	"confirm": "confirmed the map", "reply": "wrote on the map card", "plan_ok": "approved the plan", "plan_fix": "corrected the plan", "plan_pick": "picked one of the design options",
	"fact_accept": "confirmed the fact", "fact_fix": "corrected the fact", "fact_dismiss": "did not want the fact",
}

// text is the reaction in one line.
func (x signal) text() string {
	const shown = 6
	var parts []string
	for i, it := range x.Items {
		if i == shown {
			break
		}
		s := it.What
		if it.Op != "" {
			s = map[string]string{"put": "new ", "update": "change of ", "remove": "deletion of "}[it.Op] + s
		}
		if it.Yours {
			s += " (drawn by the user)"
		}
		keys := make([]string, 0, len(it.To))
		for k := range it.To {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			s += fmt.Sprintf(" %s: %s→%s", k, shorten(string(jsonBytes(it.From[k])), 60), shorten(string(jsonBytes(it.To[k])), 60))
		}
		parts = append(parts, s)
	}
	if more := len(x.Items) + x.More - shown; more > 0 {
		parts = append(parts, fmt.Sprintf("and %d more elements", more))
	}
	if x.Before+x.After != "" {
		parts = append(parts, strings.Trim(x.Before+" → "+x.After, " →"))
	}
	where := x.Board
	if where == "" {
		where = x.Project
	}
	return fmt.Sprintf("%s · %s: %s", where, reactionNames[x.Kind], strings.Join(parts, "; "))
}

// SignalText tells Claude the reactions and the state of the skills; everything up to here counts as read.
func (b *Brain) SignalText() string {
	list := b.store.signals.newest()
	if len(list) == 0 {
		return "no reactions yet: do not write a skill"
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	var sb strings.Builder
	sb.WriteString("REACTIONS (newest first; * new since you last looked):\n")
	for i, x := range list {
		if i == shownSignals {
			fmt.Fprintf(&sb, "(%d older reactions)\n", len(list)-i)
			break
		}
		mark := " "
		if b.data.Learned == nil || x.Time.After(*b.data.Learned) {
			mark = "*"
		}
		fmt.Fprintf(&sb, "%s [%s] %s · %s\n", mark, x.ID, x.Time.Format("2006-01-02"), x.text())
	}
	if skills := b.skillViews(); len(skills) > 0 {
		sb.WriteString("\nexisting skills:\n")
		for _, s := range skills {
			state := fmt.Sprintf("opened on %d boards, afterwards %d accepted, %d rejected/corrected", len(s.Uses), s.Good, s.Bad)
			switch {
			case s.Confirmed == nil:
				state = "waiting for the user's approval"
			case s.Draft != nil:
				state += "; a new version is waiting for approval"
			case s.Weak:
				state += "; DOES NOT HELP: find out why from the reactions, rewrite it with its id"
			}
			fmt.Fprintf(&sb, "- [%s] %s (%s)\n", s.ID, strings.ReplaceAll(s.skillBody.String(), "\n", " | "), state)
		}
	}
	if len(b.data.SkillsDismissed) > 0 {
		sb.WriteString("\nskills the user did not want (do not propose them again): " + strings.Join(b.data.SkillsDismissed, " · ") + "\n")
	}
	sb.WriteString(`
If the same tendency repeats on at least two different boards write a draft skill with write_skill: turn what the user wants or does not want
into steps to follow next time. Write the behaviour, not the content (not "do not add a stock box" but "do not add boxes to the user's flow,
leave a note if something is missing"). A one-time correction, a box moved back or a guess is not a skill; if nothing repeats write nothing.
`)
	now := time.Now()
	b.data.Learned = &now
	b.changedLocked()
	return sb.String()
}

// reviewBundle is the context sent with a Review request: the brain and the reactions, if any (no extra get_brain / get_signals turn).
func (b *Brain) reviewBundle(project string) string {
	out := b.Brief(briefIn{Project: project, Budget: reviewBudget})
	if len(b.store.signals.newest()) > 0 {
		out += "\n" + b.SignalText()
	}
	return out
}
