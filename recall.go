package main

// "Try to remember first": the map keeps Claude in command of the project, these questions are for the user. While mapping Claude writes
// the reasons of decisions as questions; for a changed decision the server makes the question itself. The questions come days
// later; the interval of a remembered one grows, a forgotten one starts again. The user can switch off a question.

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

type Recall struct {
	ID       string    `json:"id"`
	Question string    `json:"question"`
	Answer   string    `json:"answer"`
	About    string    `json:"about,omitempty"`    // the decision it rests on; if the decision changes the question is dropped
	Elements []string  `json:"elements,omitempty"` // elements that show the answer on the board
	Step     int       `json:"step"`               // index in Tuning.RecallDays
	Due      time.Time `json:"due"`
	Lapses   int       `json:"lapses,omitempty"` // how often it was forgotten
	Auto     bool      `json:"auto,omitempty"`   // a question the server made from a changed decision
	Off      bool      `json:"off,omitempty"`    // the user said "do not ask this"
}

type recallIn struct {
	Question string   `json:"question" jsonschema:"short question in the user's language; about a reason or a consequence, not by rote (e.g. 'Why did the sales screen have to be fast?'). It must not give the answer away"`
	Answer   string   `json:"answer" jsonschema:"short answer; only what the user said or drew, not your guess"`
	About    string   `json:"about,omitempty" jsonschema:"if the question rests on a decision, that decision as written in decisions"`
	Elements []string `json:"elements,omitempty" jsonschema:"ids of the elements that show the answer on the board"`
}

const (
	maxRecall      = 3 // questions Claude can write per board
	changeAskAfter = 2 // a changed decision is first asked at the 3rd interval (7 days): a corrected mistake comes back around then
)

// recallDue is the morning n days later: "tomorrow" means the next day, not 24 hours later.
func recallDue(now time.Time, step int) time.Time {
	days := tuning().RecallDays
	y, m, d := now.Date()
	return time.Date(y, m, d+days[min(step, len(days)-1)], 4, 0, 0, 0, now.Location())
}

// answered works the user's result into the question. Remembering before it is due does not widen the interval: it was not tested yet.
func (r *Recall) answered(result string, now time.Time) error {
	switch result {
	case "remembered":
		if !now.Before(r.Due) {
			r.Step = min(r.Step+1, len(tuning().RecallDays)-1)
			r.Due = recallDue(now, r.Step)
		}
	case "forgot":
		r.Step, r.Lapses = 0, r.Lapses+1
		r.Due = recallDue(now, 0)
	case "later":
		if !now.Before(r.Due) {
			r.Due = recallDue(now, 0)
		}
	case "off":
		r.Off = true
	default:
		return fmt.Errorf("the result cannot be %q: remembered, forgot, later or off", result)
	}
	return nil
}

func (b *Brain) AnswerRecall(board, id, result string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	m := b.data.Boards[board]
	if m == nil {
		return errors.New(tr("this board has no map yet"))
	}
	i := slices.IndexFunc(m.Recall, func(r Recall) bool { return r.ID == id })
	if i < 0 && result == "later" {
		return nil // the decision was updated on the card and the question dropped with it
	}
	if i < 0 {
		return errors.New(tr("this question is gone: the map was renewed"))
	}
	list := slices.Clone(m.Recall) // do not spoil the copies View gave out
	if err := list[i].answered(result, time.Now()); err != nil {
		return err
	}
	m.Recall = list
	b.changedLocked()
	return nil
}

func changeRecall(c Change) (Recall, bool) {
	r := Recall{ID: "recall-" + newID()[:6], About: c.New, Step: changeAskAfter, Due: recallDue(c.Time, changeAskAfter), Auto: true}
	switch {
	case c.New == "" && c.Why == "":
		return r, false
	case c.New == "":
		r.Question, r.Answer = fmt.Sprintf(tr("Why did we drop the decision “%s”?"), c.Old), c.Why
	case c.Why == "":
		r.Question, r.Answer = fmt.Sprintf(tr("We changed the decision “%s”. What replaced it?"), c.Old), c.New
	default:
		r.Question, r.Answer = fmt.Sprintf(tr("We changed the decision “%s”. What replaced it, and why?"), c.Old), c.New+" — "+c.Why
	}
	return r, true
}

// nextRecall sets up the questions of the new map. Without a list the old ones stay; with one the new list counts, but the
// schedule of an identical question is kept. A question whose decision no longer holds is dropped.
func nextRecall(old []Recall, in []recallIn, decisions []string, changes []Change, now time.Time) ([]Recall, error) {
	if len(in) > maxRecall {
		return nil, fmt.Errorf("recall: at most %d questions (pick the most important)", maxRecall)
	}
	var out []Recall
	add := func(r Recall) {
		same := slices.ContainsFunc(out, func(o Recall) bool { return foldText(o.Question) == foldText(r.Question) })
		if !same && (r.About == "" || findDecision(decisions, r.About) >= 0) {
			out = append(out, r)
		}
	}
	for _, q := range in {
		r := Recall{ID: "recall-" + newID()[:6], Question: strings.TrimSpace(q.Question), Answer: strings.TrimSpace(q.Answer),
			About: strings.TrimSpace(q.About), Elements: cleanList(q.Elements), Due: recallDue(now, 0)}
		if r.Question == "" || r.Answer == "" {
			return nil, errors.New("recall: question and answer are required")
		}
		if r.About != "" && findDecision(decisions, r.About) < 0 {
			return nil, fmt.Errorf("recall: about %q is not among the valid decisions", r.About)
		}
		if i := slices.IndexFunc(old, func(o Recall) bool { return foldText(o.Question) == foldText(r.Question) }); i >= 0 {
			o := old[i]
			r.ID, r.Step, r.Due, r.Lapses, r.Off, r.Auto = o.ID, o.Step, o.Due, o.Lapses, o.Off, o.Auto
		}
		add(r)
	}
	for _, c := range changes {
		if r, ok := changeRecall(c); ok {
			add(r)
		}
	}
	for _, o := range old {
		if in == nil || o.Auto || o.Off {
			add(o)
		}
	}
	return out, nil
}

// forgotten are questions the user could not recall when last asked: Claude reminds them of these while working.
func (m *BoardMap) forgotten() []string {
	var out []string
	for _, r := range m.Recall {
		if r.Lapses > 0 && r.Step == 0 && !r.Off {
			out = append(out, fmt.Sprintf("%s (%s)", r.Question, r.Answer))
		}
	}
	return out
}
