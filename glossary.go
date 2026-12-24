package main

// Glossary ("translator"): the user's own terms and what they mean for Claude ("time stamp" = the timeline on the right).
// Claude understands typos anyway; what gets lost are the user's own names for things. A term comes in two ways: the user writes it on the card
// (holds at once) or Claude proposes it with define_term (the user approves it on the Rules card). Approved terms stand in the GLOSSARY
// line of the digest of the brain; in the in-app chat a term in the message is found with code and added to [context] with its meaning.
// All of it is code, no tokens (only the short line in the digest).

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

const (
	maxTerms      = 60   // approved
	maxTermDrafts = 8    // waiting for approval
	maxTermText   = 40   // the term, in characters
	maxMeansText  = 140  // the meaning, in characters
	glossaryBrief = 1500 // longest GLOSSARY line in the digest
)

type Term struct {
	ID        string     `json:"id"`
	Term      string     `json:"term"`
	Means     string     `json:"means"`
	Forms     []string   `json:"forms,omitempty"` // other spellings of the same thing ("code field", "code area")
	Why       string     `json:"why,omitempty"`   // what the user said
	Board     string     `json:"board,omitempty"`
	By        string     `json:"by"` // user | claude
	Created   time.Time  `json:"created"`
	Confirmed *time.Time `json:"confirmed,omitempty"`
}

type defineTermIn struct {
	Term  string   `json:"term" jsonschema:"the term the user uses, as they write it (e.g. 'time stamp')"`
	Means string   `json:"means" jsonschema:"what the user means by it, short (at most 140 characters; e.g. 'the timeline at the far right of the project area')"`
	Forms []string `json:"forms,omitempty" jsonschema:"other spellings of the same thing (e.g. 'code field', 'code area')"`
	Why   string   `json:"why,omitempty" jsonschema:"the words with which the user said or corrected it, unchanged"`
	Board string   `json:"board,omitempty" jsonschema:"board on which it was said"`
}

func (t *Term) check() error {
	t.Term = strings.Join(strings.Fields(t.Term), " ")
	t.Means = strings.Join(strings.Fields(t.Means), " ")
	var forms []string
	for _, f := range t.Forms {
		f = strings.Join(strings.Fields(f), " ")
		if f != "" && runes(f) <= maxTermText && foldText(f) != foldText(t.Term) && !slices.ContainsFunc(forms, func(o string) bool { return foldText(o) == foldText(f) }) {
			forms = append(forms, f)
		}
	}
	t.Forms = forms[:min(len(forms), 5)]
	switch {
	case t.Term == "" || t.Means == "":
		return errors.New(tr("a term and its meaning are required"))
	case runes(t.Term) > maxTermText:
		return fmt.Errorf(tr("a term can have at most %d characters"), maxTermText)
	case runes(t.Means) > maxMeansText:
		return fmt.Errorf(tr("a meaning can have at most %d characters (%d): shorten it"), maxMeansText, runes(t.Means))
	case runes(foldText(t.Term)) < 3:
		return errors.New(tr("a term needs at least 3 letters"))
	}
	return nil
}

func (t *Term) names() []string { return append([]string{t.Term}, t.Forms...) }

func sameTerm(a, b *Term) bool {
	for _, x := range a.names() {
		for _, y := range b.names() {
			if foldText(x) == foldText(y) {
				return true
			}
		}
	}
	return false
}

// DefineTerm is Claude's proposal; it holds once the user approves it.
func (b *Brain) DefineTerm(in defineTermIn) (string, error) {
	t := &Term{Term: in.Term, Means: in.Means, Forms: in.Forms, Why: shorten(strings.TrimSpace(in.Why), 300), Board: in.Board, By: "claude"}
	if err := t.check(); err != nil {
		return "", err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if slices.ContainsFunc(b.data.GlossaryDismissed, func(s string) bool { return sameTerm(t, &Term{Term: s}) }) {
		return "", errors.New("the user did not want this term; do not propose it again")
	}
	drafts := 0
	for _, o := range b.data.Glossary {
		if sameTerm(t, o) {
			if o.Confirmed != nil {
				return "", fmt.Errorf("this term is in the glossary already: %s = %s", o.Term, o.Means)
			}
			return "", fmt.Errorf("this term is already waiting for approval: %s", o.Term)
		}
		if o.Confirmed == nil {
			drafts++
		}
	}
	if drafts >= maxTermDrafts {
		return "", fmt.Errorf("%d terms are waiting for approval: do not propose new ones until the user has decided", drafts)
	}
	t.ID, t.Created = "term-"+newID()[:6], time.Now()
	b.data.Glossary = append(b.data.Glossary, t)
	b.changedLocked()
	return fmt.Sprintf("term proposed (%s): %q = %s. It holds once the user approves it in the Glossary of the Rules card", t.ID, t.Term, t.Means), nil
}

// AddTerm is a term the user wrote: it holds at once.
func (b *Brain) AddTerm(t Term) (*Term, error) {
	t.By, t.Why, t.Board = "user", "", ""
	if err := t.check(); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if slices.ContainsFunc(b.data.Glossary, func(o *Term) bool { return o.Confirmed != nil && sameTerm(&t, o) }) {
		return nil, fmt.Errorf(tr("this term is in the glossary already: %s"), t.Term)
	}
	if b.activeTermsLocked() >= maxTerms {
		return nil, fmt.Errorf(tr("at most %d terms: delete one first"), maxTerms)
	}
	now := time.Now()
	t.ID, t.Created, t.Confirmed = "term-"+newID()[:6], now, &now
	b.data.Glossary = slices.DeleteFunc(b.data.Glossary, func(o *Term) bool { return o.Confirmed == nil && sameTerm(&t, o) })
	b.data.Glossary = append(b.data.Glossary, &t)
	b.changedLocked()
	return &t, nil
}

func (b *Brain) activeTermsLocked() int {
	n := 0
	for _, t := range b.data.Glossary {
		if t.Confirmed != nil {
			n++
		}
	}
	return n
}

// AnswerTerm is the decision on the card: accept (with its corrected meaning), edit, dismiss (proposal not wanted), delete.
func (b *Brain) AnswerTerm(id, action, means string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	i := slices.IndexFunc(b.data.Glossary, func(t *Term) bool { return t.ID == id })
	if i < 0 {
		return errors.New(tr("this term is gone"))
	}
	t := b.data.Glossary[i]
	switch action {
	case "accept", "edit":
		next := *t
		if strings.TrimSpace(means) != "" {
			next.Means = means
		}
		if err := next.check(); err != nil {
			return err
		}
		if action == "accept" {
			if t.Confirmed != nil {
				return errors.New(tr("the term is in the glossary already"))
			}
			if b.activeTermsLocked() >= maxTerms {
				return fmt.Errorf(tr("at most %d terms: delete one first"), maxTerms)
			}
			now := time.Now()
			next.Confirmed = &now
		}
		b.data.Glossary[i] = &next
	case "dismiss", "delete":
		b.data.Glossary = slices.Delete(b.data.Glossary, i, i+1)
		if !slices.ContainsFunc(b.data.GlossaryDismissed, func(s string) bool { return sameTerm(t, &Term{Term: s}) }) {
			b.data.GlossaryDismissed = append(b.data.GlossaryDismissed, t.Term)
		}
		b.data.GlossaryDismissed = b.data.GlossaryDismissed[max(0, len(b.data.GlossaryDismissed)-50):]
	default:
		return errors.New("action must be accept, edit, dismiss or delete")
	}
	b.changedLocked()
	return nil
}

func (b *Brain) Terms() []Term {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]Term, len(b.data.Glossary))
	for i, t := range b.data.Glossary {
		out[i] = *t
	}
	return out
}

func termLine(t Term) string {
	names := t.Term
	if len(t.Forms) > 0 {
		names += " (" + strings.Join(t.Forms, ", ") + ")"
	}
	return names + " = " + t.Means
}

// glossaryLines come after the rules in the digest of the brain: approved terms, limited in length (newest first).
func glossaryLines(terms []Term) string {
	var lines []string
	waiting, size, more := 0, 0, 0
	for i := len(terms) - 1; i >= 0; i-- {
		t := terms[i]
		if t.Confirmed == nil {
			waiting++
			continue
		}
		l := "- " + termLine(t)
		if size+len(l) > glossaryBrief {
			more++
			continue
		}
		size += len(l)
		lines = append(lines, l)
	}
	var sb strings.Builder
	if len(lines) > 0 {
		sb.WriteString("\nGLOSSARY (the user's own terms; read what they write and say with them):\n" + strings.Join(lines, "\n") + "\n")
		if more > 0 {
			fmt.Fprintf(&sb, "(+%d terms did not fit; in the in-app chat a term in the message comes in [context])\n", more)
		}
	}
	if waiting > 0 {
		fmt.Fprintf(&sb, "(%d of your proposed terms are waiting for approval; do not count them as valid, do not propose them again)\n", waiting)
	}
	return sb.String()
}

// termsIn are the approved terms in the message: matched from the start of a word ("time stamps" → "time stamp"; Turkish adds endings).
func termsIn(terms []Term, text string) []Term {
	msg := " " + strings.Map(func(r rune) rune {
		if strings.ContainsRune(".,;:!?()[]{}\"'“”‘’/", r) {
			return ' '
		}
		return r
	}, foldText(text)) + " "
	var out []Term
	for _, t := range terms {
		if t.Confirmed == nil {
			continue
		}
		for _, n := range t.names() {
			f := foldText(n)
			// if the last letter is a vowel it may drop or merge before a Turkish ending ("damgası" → "damgasını"): try the first n-1 letters too
			if strings.Contains(msg, " "+f) || runes(f) > 4 && strings.Contains(msg, " "+string([]rune(f)[:runes(f)-1])) {
				out = append(out, t)
				break
			}
		}
	}
	return out
}

// glossaryHits are the meanings of the terms in the message, for [context].
func glossaryHits(sb *strings.Builder, terms []Term, text string) {
	hits := termsIn(terms, text)
	if len(hits) == 0 {
		return
	}
	sb.WriteString("GLOSSARY (in this message; meanings the user approved):\n")
	for _, t := range hits[:min(len(hits), 12)] {
		sb.WriteString("- " + termLine(t) + "\n")
	}
}

// ---------- window ----------

func (a *API) addTerm(w http.ResponseWriter, r *http.Request) {
	var in Term
	if err := readJSON(r, 1<<14, &in); err != nil {
		writeErr(w, err)
		return
	}
	out, err := a.brain.AddTerm(in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, out)
}

func (a *API) answerTerm(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Action string `json:"action"`
		Means  string `json:"means"`
	}
	err := readJSON(r, 1<<14, &in)
	if err == nil {
		err = a.brain.AnswerTerm(r.PathValue("id"), in.Action, in.Means)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
