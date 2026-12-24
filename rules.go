package main

// Rules of behaviour: the contract the user set or approved and that holds for all work. Two kinds:
//   work  how Claude works ("draw first, then write"); at the very top of the digest of the brain, never cut.
//   mark  the meaning of a mark of the user ("what I draw in red should go", "★ important"); the server finds it on the board with code,
//         get_board writes the meaning next to the element under MARKS.
// A rule comes in two ways: the user writes it on the card (holds at once) or Claude proposes it with propose_rule (the user approves).
// Words and answers with "from now on / always / never …" are caught with code and shown to Claude as "possible rule". No tokens.
// A note (remember) is information about the user, a skill is a way of working learned from reactions; a rule is only the contract the user approved.

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	maxRules      = 12  // approved
	maxRuleDrafts = 5   // waiting for approval
	maxRuleText   = 120 // characters
)

type Rule struct {
	ID        string     `json:"id"`
	Kind      string     `json:"kind"` // work | mark
	Text      string     `json:"text"`
	Mark      *RuleMark  `json:"mark,omitempty"`
	Why       string     `json:"why,omitempty"` // what the user said, or where the rule comes from
	Board     string     `json:"board,omitempty"`
	By        string     `json:"by"` // user | claude
	Created   time.Time  `json:"created"`
	Confirmed *time.Time `json:"confirmed,omitempty"`
}

// RuleMark is what a mark rule looks at: a colour or a symbol (one is enough) and its meaning.
type RuleMark struct {
	Color   string `json:"color,omitempty"`  // red | orange | yellow | green | blue | purple
	Symbol  string `json:"symbol,omitempty"` // ★, ?, ! …
	Meaning string `json:"meaning"`
}

type proposeRuleIn struct {
	Text  string    `json:"text" jsonschema:"the rule, short and in the user's language (at most 120 characters; e.g. 'Draw first, then write')"`
	Kind  string    `json:"kind" jsonschema:"work: how you work · mark: the meaning of a mark in the user's drawing"`
	Mark  *RuleMark `json:"mark,omitempty" jsonschema:"for mark only: color (red|orange|yellow|green|blue|purple) or symbol (★, ? …) and meaning (e.g. should go)"`
	Why   string    `json:"why,omitempty" jsonschema:"the words with which the user asked for it, unchanged"`
	Board string    `json:"board,omitempty" jsonschema:"board on which it was said"`
}

var ruleColors = []string{"red", "orange", "yellow", "green", "blue", "purple"}

// oldRuleColors are the names of the same colours in rules written before the code was in English.
var oldRuleColors = map[string]string{"kırmızı": "red", "turuncu": "orange", "sarı": "yellow", "yeşil": "green", "mavi": "blue", "mor": "purple"}

// starterRules are the first rules on offer; proposals until the user approves them.
var starterRules = []Rule{
	{Kind: "mark", Text: "What I mark with ★ is important", Mark: &RuleMark{Symbol: "★", Meaning: "important"}},
	{Kind: "mark", Text: "What I draw in red should go", Mark: &RuleMark{Color: "red", Meaning: "should go"}},
	{Kind: "work", Text: "Draw first, then write"},
	{Kind: "work", Text: "For small things do not ask, just do it"},
}

// seedRulesLocked puts in the starting proposals at the first start (once; they do not come back if the user deletes them).
func (b *Brain) seedRulesLocked() {
	if b.data.RulesSeeded {
		return
	}
	b.data.RulesSeeded = true
	now := time.Now()
	for _, r := range starterRules {
		r.Text = tr(r.Text)
		r.ID, r.By, r.Created, r.Why = "rule-"+newID()[:6], "claude", now, tr("A starting suggestion of Sketchback")
		if r.Mark != nil {
			m := *r.Mark
			m.Meaning = tr(m.Meaning)
			r.Mark = &m
		}
		b.data.Rules = append(b.data.Rules, &r)
	}
}

func (r *Rule) check() error {
	r.Text = strings.Join(strings.Fields(r.Text), " ")
	switch {
	case r.Text == "":
		return errors.New(tr("the rule is empty"))
	case runes(r.Text) > maxRuleText:
		return fmt.Errorf(tr("a rule can have at most %d characters (%d): shorten it"), maxRuleText, runes(r.Text))
	}
	switch r.Kind {
	case "work":
		r.Mark = nil
	case "mark":
		m := r.Mark
		if m == nil {
			return errors.New(tr("a mark rule needs mark: {color or symbol, meaning}"))
		}
		m.Color = strings.ToLower(strings.TrimSpace(m.Color))
		m.Color = either(oldRuleColors[m.Color], m.Color)
		m.Symbol, m.Meaning = strings.TrimSpace(m.Symbol), strings.TrimSpace(m.Meaning)
		if m.Color != "" && !slices.Contains(ruleColors, m.Color) {
			return fmt.Errorf(tr("the colour must be one of: %s"), strings.Join(ruleColors, ", "))
		}
		if (m.Color == "") == (m.Symbol == "") {
			return errors.New(tr("a mark is either a colour or a symbol (one of them)"))
		}
		if runes(m.Symbol) > 3 || m.Meaning == "" || runes(m.Meaning) > 60 {
			return errors.New(tr("the symbol can have at most 3 characters, its meaning 1-60"))
		}
	default:
		return errors.New(tr("kind must be work or mark"))
	}
	return nil
}

func sameRule(a, b *Rule) bool {
	if a.Mark != nil && b.Mark != nil {
		return a.Mark.Color == b.Mark.Color && a.Mark.Symbol == b.Mark.Symbol
	}
	return strings.TrimRight(foldText(a.Text), ".!") == strings.TrimRight(foldText(b.Text), ".!")
}

// ProposeRule is Claude's proposal; it holds once the user approves it.
func (b *Brain) ProposeRule(in proposeRuleIn) (string, error) {
	r := &Rule{Kind: in.Kind, Text: in.Text, Mark: in.Mark, Why: shorten(strings.TrimSpace(in.Why), 300), Board: in.Board, By: "claude"}
	if err := r.check(); err != nil {
		return "", err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.seedRulesLocked()
	if slices.ContainsFunc(b.data.RulesDismissed, func(t string) bool { return sameRule(r, &Rule{Text: t}) }) {
		return "", errors.New("the user did not want this rule; do not propose it again")
	}
	drafts := 0
	for _, o := range b.data.Rules {
		if sameRule(r, o) {
			if o.Confirmed != nil {
				return "", fmt.Errorf("this rule holds already: %s", o.Text)
			}
			return "", fmt.Errorf("this rule is already waiting for approval: %s", o.Text)
		}
		if o.Confirmed == nil {
			drafts++
		}
	}
	if drafts >= maxRuleDrafts {
		return "", fmt.Errorf("%d rules are waiting for approval: do not propose new ones until the user has decided", drafts)
	}
	r.ID, r.Created = "rule-"+newID()[:6], time.Now()
	b.data.Rules = append(b.data.Rules, r)
	b.changedLocked()
	return fmt.Sprintf("rule proposed (%s): %q. It holds once the user approves it on the Rules card in the left menu; do not treat it as a rule before that", r.ID, r.Text), nil
}

// AddRule is a rule the user wrote: it holds at once.
func (b *Brain) AddRule(r Rule) (*Rule, error) {
	r.By, r.Why, r.Board = "user", "", ""
	if err := r.check(); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.seedRulesLocked()
	for _, o := range b.data.Rules {
		if sameRule(&r, o) && o.Confirmed != nil {
			return nil, fmt.Errorf(tr("this rule is there already: %s"), o.Text)
		}
	}
	if b.activeRulesLocked() >= maxRules {
		return nil, fmt.Errorf(tr("at most %d rules: delete one first or merge"), maxRules)
	}
	now := time.Now()
	r.ID, r.Created, r.Confirmed = "rule-"+newID()[:6], now, &now
	// if the same thing is waiting as a proposal it takes its place
	b.data.Rules = slices.DeleteFunc(b.data.Rules, func(o *Rule) bool { return o.Confirmed == nil && sameRule(&r, o) })
	b.data.Rules = append(b.data.Rules, &r)
	b.changedLocked()
	return &r, nil
}

func (b *Brain) activeRulesLocked() int {
	n := 0
	for _, r := range b.data.Rules {
		if r.Confirmed != nil {
			n++
		}
	}
	return n
}

// AnswerRule is the decision on the card: accept (in its corrected form), edit (correct an approved one), dismiss (proposal not wanted), delete (delete an approved one).
func (b *Brain) AnswerRule(id, action string, edit *Rule) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	i := slices.IndexFunc(b.data.Rules, func(r *Rule) bool { return r.ID == id })
	if i < 0 {
		return errors.New(tr("this rule is gone"))
	}
	r := b.data.Rules[i]
	switch action {
	case "accept", "edit":
		next := *r
		if edit != nil {
			next.Text = edit.Text
			if edit.Mark != nil && r.Mark != nil {
				m := *r.Mark
				m.Meaning = edit.Mark.Meaning
				next.Mark = &m
			}
		}
		if err := next.check(); err != nil {
			return err
		}
		if action == "accept" {
			if r.Confirmed != nil {
				return errors.New(tr("the rule holds already"))
			}
			if b.activeRulesLocked() >= maxRules {
				return fmt.Errorf(tr("at most %d rules: delete one first"), maxRules)
			}
			now := time.Now()
			next.Confirmed = &now
		}
		b.data.Rules[i] = &next
	case "dismiss", "delete":
		b.data.Rules = slices.Delete(b.data.Rules, i, i+1)
		if !slices.ContainsFunc(b.data.RulesDismissed, func(t string) bool { return sameRule(r, &Rule{Text: t}) }) {
			b.data.RulesDismissed = append(b.data.RulesDismissed, r.Text)
		}
		b.data.RulesDismissed = b.data.RulesDismissed[max(0, len(b.data.RulesDismissed)-50):]
	default:
		return errors.New("action must be accept, edit, dismiss or delete")
	}
	b.changedLocked()
	return nil
}

func (b *Brain) Rules() []Rule {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]Rule, len(b.data.Rules))
	for i, r := range b.data.Rules {
		out[i] = *r
	}
	return out
}

// ruleLines is the top of the digest of the brain: approved rules always, all of them (limited in number and length, outside the budget).
func ruleLines(rules []Rule) string {
	var work, marks []string
	waiting := 0
	for _, r := range rules {
		switch {
		case r.Confirmed == nil:
			waiting++
		case r.Kind == "mark":
			marks = append(marks, "- "+r.Text)
		default:
			work = append(work, "- "+r.Text)
		}
	}
	var sb strings.Builder
	if len(work)+len(marks) > 0 {
		sb.WriteString("\nRULES (set or approved by the user; they hold for all work and outrank your habits and the skills):\n")
		for _, l := range append(work, marks...) {
			sb.WriteString(l + "\n")
		}
		if len(marks) > 0 {
			sb.WriteString("(mark rules appear already applied to the elements under MARKS in get_board)\n")
		}
	}
	if waiting > 0 {
		fmt.Fprintf(&sb, "(%d of your proposed rules are waiting for approval; do not count them as valid, do not propose them again)\n", waiting)
	}
	return sb.String()
}

// ---------- marks ----------

// colorName turns a colour into its name (rule colours); empty for grey, black and white.
func colorName(hex string) string {
	hex = strings.TrimPrefix(strings.TrimSpace(hex), "#")
	if len(hex) == 3 {
		hex = string([]byte{hex[0], hex[0], hex[1], hex[1], hex[2], hex[2]})
	}
	n, err := strconv.ParseUint(hex, 16, 32)
	if len(hex) != 6 || err != nil {
		return ""
	}
	r, g, bl := float64(n>>16&255)/255, float64(n>>8&255)/255, float64(n&255)/255
	hi, lo := math.Max(r, math.Max(g, bl)), math.Min(r, math.Min(g, bl))
	l, d := (hi+lo)/2, hi-lo
	if d == 0 || l < 0.12 || l > 0.93 {
		return ""
	}
	if s := d / (1 - math.Abs(2*l-1)); s < 0.3 {
		return ""
	}
	var h float64
	switch hi {
	case r:
		h = math.Mod((g-bl)/d, 6)
	case g:
		h = (bl-r)/d + 2
	default:
		h = (r-g)/d + 4
	}
	h = math.Mod(h*60+360, 360)
	switch {
	case h < 14 || h >= 340:
		return "red"
	case h < 40:
		return "orange"
	case h < 66:
		return "yellow"
	case h < 170:
		return "green"
	case h < 255:
		return "blue"
	}
	return "purple"
}

// markLines reads the user's marks on the board by the approved rules. A symbol standing alone (the text ★) points at the nearest element.
func markLines(sb *strings.Builder, rules []Rule, els []Element) {
	var lines []string
	for _, r := range rules {
		if r.Confirmed == nil || r.Kind != "mark" || r.Mark == nil {
			continue
		}
		var hits []string
		for _, e := range els {
			if str(e, "author") == "claude" || str(e, "type") == "comment" {
				continue
			}
			id := str(e, "id")
			if c := r.Mark.Color; c != "" {
				if colorName(str(e, "stroke")) == c {
					hits = append(hits, id)
				}
				continue
			}
			text := strings.TrimSpace(str(e, "text") + str(e, "label"))
			if !strings.Contains(text, r.Mark.Symbol) {
				continue
			}
			if text == r.Mark.Symbol || runes(text) <= 3 && str(e, "type") == "text" {
				if near := markTarget(e, els); near != "" {
					hits = append(hits, id+"→"+near)
					continue
				}
			}
			hits = append(hits, id)
		}
		if len(hits) == 0 {
			continue
		}
		more := ""
		if len(hits) > 20 {
			hits, more = hits[:20], fmt.Sprintf(" and %d more elements", len(hits)-20)
		}
		sign := r.Mark.Symbol
		if sign == "" {
			sign = r.Mark.Color
		}
		lines = append(lines, fmt.Sprintf("- %s = %s: %s%s", sign, r.Mark.Meaning, strings.Join(hits, ", "), more))
	}
	if len(lines) > 0 {
		sb.WriteString("MARKS (by the rules the user approved; a→b: mark a points at b):\n" + strings.Join(lines, "\n") + "\n")
	}
}

// markTarget is the element the mark points at: the nearest shape / text with an edge within 120 px (not the mark itself, no arrows).
func markTarget(mark Element, els []Element) string {
	mx, my := center(mark)
	best, bestD := "", 120.0
	for _, e := range els {
		t := str(e, "type")
		if str(e, "id") == str(mark, "id") || t == "arrow" || t == "line" || t == "comment" || t == "dim" {
			continue
		}
		b := elemBounds(e)
		dx := math.Max(0, math.Max(b[0]-mx, mx-b[2]))
		dy := math.Max(0, math.Max(b[1]-my, my-b[3]))
		if d := math.Hypot(dx, dy); d < bestD {
			best, bestD = str(e, "id"), d
		}
	}
	return best
}

// ---------- possible rules ----------

var ruleWords = regexp.MustCompile(`\b(from now on|always|never( again)?|every time|whenever|do ?n.t ever|bundan (sonra|boyle)|her zaman|hicbir zaman|asla|bir daha|artik hep|daima|hep (boyle|soyle|once))\b`)

// ruleHints are the user's words and answers that look like a lasting wish.
func ruleHints(texts []string) []string {
	var out []string
	for _, t := range texts {
		if ruleWords.MatchString(foldText(t)) && !slices.Contains(out, t) {
			out = append(out, shorten(t, 200))
		}
	}
	return out
}

func ruleHintLine(sb *strings.Builder, rules []Rule, texts []string) {
	var fresh []string
	for _, t := range ruleHints(texts) {
		if !slices.ContainsFunc(rules, func(r Rule) bool { return r.Why != "" && strings.Contains(r.Why, t) }) {
			fresh = append(fresh, "“"+t+"”")
		}
	}
	if len(fresh) > 0 {
		fmt.Fprintf(sb, "POSSIBLE RULE: %s → may be a lasting wish; if so propose it with propose_rule (why: the words themselves), else move on\n", strings.Join(fresh, " · "))
	}
}

// userWords is what the user told Claude on this board: answers on the map card and words not in the map yet.
func userWords(m *BoardMap, v BoardView) []string {
	var out []string
	if m != nil {
		for _, r := range m.Replies {
			out = append(out, r.Answer)
		}
	}
	for _, s := range v.Speech {
		if !s.Mapped {
			out = append(out, s.Text)
		}
	}
	return out
}

// ---------- window ----------

func (a *API) addRule(w http.ResponseWriter, r *http.Request) {
	var in Rule
	if err := readJSON(r, 1<<14, &in); err != nil {
		writeErr(w, err)
		return
	}
	out, err := a.brain.AddRule(in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, out)
}

func (a *API) answerRule(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Action string `json:"action"`
		Rule   *Rule  `json:"rule"`
	}
	err := readJSON(r, 1<<14, &in)
	if err == nil {
		err = a.brain.AnswerRule(r.PathValue("id"), in.Action, in.Rule)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
