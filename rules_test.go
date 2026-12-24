package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRules(t *testing.T) {
	_, brain := newTestBrain(t)
	rules := brain.Rules()
	if len(rules) != len(starterRules) || rules[0].Confirmed != nil {
		t.Fatalf("starting proposals must come unapproved: %+v", rules)
	}
	if text := brain.Brief(briefIn{}); strings.Contains(text, "RULES (") || !strings.Contains(text, "4 of your proposed rules") {
		t.Fatal(text)
	}

	// proposal: the same, an empty, a long one and a wrong kind are refused
	if _, err := brain.ProposeRule(proposeRuleIn{Kind: "work", Text: "draw first, then write."}); err == nil {
		t.Fatal("a waiting proposal must not be repeated")
	}
	for _, in := range []proposeRuleIn{
		{Kind: "work", Text: " "},
		{Kind: "work", Text: strings.Repeat("a", maxRuleText+1)},
		{Kind: "other", Text: "x"},
		{Kind: "mark", Text: "x", Mark: &RuleMark{Color: "pembe", Meaning: "y"}},
		{Kind: "mark", Text: "x", Mark: &RuleMark{Color: "mavi", Symbol: "?", Meaning: "y"}},
	} {
		if _, err := brain.ProposeRule(in); err == nil {
			t.Fatalf("should have been refused: %+v", in)
		}
	}
	out, err := brain.ProposeRule(proposeRuleIn{Kind: "mark", Text: "? yazarsan soru", Mark: &RuleMark{Symbol: "?", Meaning: "soru"}, Why: "bundan sonra ? koyduğum yer soru"})
	if err != nil || !strings.Contains(out, "once the user approves") {
		t.Fatal(out, err)
	}
	if _, err := brain.ProposeRule(proposeRuleIn{Kind: "work", Text: "altıncı"}); err == nil {
		t.Fatal("no new proposal while 5 are waiting")
	}

	// the user decides
	id := func(text string) string {
		for _, r := range brain.Rules() {
			if r.Text == text {
				return r.ID
			}
		}
		t.Fatalf("no %q", text)
		return ""
	}
	if err := brain.AnswerRule(id("Draw first, then write"), "accept", &Rule{Text: "Önce çiz, sonra kısa yaz"}); err != nil {
		t.Fatal(err)
	}
	if err := brain.AnswerRule(id("What I draw in red should go"), "accept", nil); err != nil {
		t.Fatal(err)
	}
	if err := brain.AnswerRule(id("What I mark with ★ is important"), "accept", nil); err != nil {
		t.Fatal(err)
	}
	if err := brain.AnswerRule(id("For small things do not ask, just do it"), "dismiss", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := brain.ProposeRule(proposeRuleIn{Kind: "work", Text: "For small things do not ask, just do it"}); err == nil {
		t.Fatal("an unwanted rule must not be proposed again")
	}
	mine, err := brain.AddRule(Rule{Kind: "work", Text: "Türkçe yaz"})
	if err != nil || mine.Confirmed == nil || mine.By != "user" {
		t.Fatal(mine, err)
	}
	text := brain.Brief(briefIn{})
	for _, want := range []string{"RULES (", "- Önce çiz, sonra kısa yaz", "- Türkçe yaz", "- What I draw in red should go", "1 of your proposed rules"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in the digest:\n%s", want, text)
		}
	}
	if strings.Contains(text, "For small things") {
		t.Error("an unwanted rule is in the digest")
	}

	// marks: the user's red, a ★ standing alone points at the nearest box, Claude's red does not count
	els := []Element{
		{"id": "box", "type": "rect", "x": 0.0, "y": 0.0, "w": 100.0, "h": 60.0},
		{"id": "star", "type": "text", "x": 110.0, "y": 10.0, "text": "★"},
		{"id": "nope", "type": "pen", "x": 300.0, "y": 0.0, "stroke": "#c92a2a"},
		{"id": "label", "type": "rect", "x": 0.0, "y": 300.0, "w": 100.0, "h": 60.0, "label": "★ ödeme"},
		{"id": "mine", "type": "rect", "x": 500.0, "y": 0.0, "w": 10.0, "h": 10.0, "stroke": "#e03131", "author": "claude"},
		{"id": "blue", "type": "rect", "x": 600.0, "y": 0.0, "w": 10.0, "h": 10.0, "stroke": "#1971c2"},
	}
	var sb strings.Builder
	markLines(&sb, brain.Rules(), els)
	got := sb.String()
	for _, want := range []string{"★ = important: star→box, label", "red = should go: nope\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q:\n%s", want, got)
		}
	}

	// a deleted rule goes away
	if err := brain.AnswerRule(id("Türkçe yaz"), "delete", nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(brain.Brief(briefIn{}), "Türkçe yaz") {
		t.Fatal("a deleted rule is in the digest")
	}
}

func TestColorName(t *testing.T) {
	for hex, want := range map[string]string{
		"#e03131": "red", "#c92a2a": "red", "#ff0000": "red", "#f00": "red", "#e8590c": "orange", "#f08c00": "orange",
		"#fab005": "yellow", "#2f9e44": "green", "#1971c2": "blue", "#9c36b5": "purple", "#e64980": "purple",
		"#1e1e1e": "", "#868e96": "", "#ffffff": "", "transparent": "", "": "",
	} {
		if got := colorName(hex); got != want {
			t.Errorf("%s: %q, want %q", hex, got, want)
		}
	}
}

func TestRuleHints(t *testing.T) {
	got := ruleHints([]string{"Bundan sonra hep önce çiz", "bu kutu stok", "Bir daha kırmızı kullanma", "ASLA silme", "her zaman mm"})
	if len(got) != 4 || got[1] != "Bir daha kırmızı kullanma" {
		t.Fatalf("%q", got)
	}
	var sb strings.Builder
	ruleHintLine(&sb, []Rule{{Why: "Bundan sonra hep önce çiz"}}, got)
	if strings.Contains(sb.String(), "önce çiz") || !strings.Contains(sb.String(), "POSSIBLE RULE") {
		t.Fatal(sb.String())
	}
}

func TestMappingRuleRequiresApproval(t *testing.T) {
	store, brain := newTestBrain(t)
	board := drawnBoard(t, store, "Stok")
	mustMap(t, brain, mapBoardIn{Board: board})
	const reply = "Bundan sonra her haritada önce belirsiz yerleri göster."
	const ruleText = "Önce belirsiz yerleri göster."
	if err := brain.AddReplies(board, []Reply{{Answer: reply}}); err != nil {
		t.Fatal(err)
	}

	ctx := withViewer(context.Background(), "chat:"+board)
	bundle := mapBundle(ctx, store, store.hub, brain, board)
	if !strings.Contains(bundle.Text, "POSSIBLE RULE: “"+reply+"”") {
		t.Fatal(bundle.Text)
	}
	_, ruleStep, found := strings.Cut(mapRequest(board), "\n3. ")
	proposal, note, notesOnly := strings.Cut(ruleStep, "remember")
	if !found || !notesOnly || !strings.Contains(proposal, "send it to the Rules card for approval with propose_rule") ||
		!strings.Contains(proposal, "kind: work") || !strings.Contains(proposal, "kind: mark") ||
		!strings.HasPrefix(note, " is only for information about the user.") {
		t.Fatalf("rule directions of Map: %s", ruleStep)
	}

	tools := boardTools(store, store.hub, brain)
	for _, tool := range tools {
		if tool.Name != "propose_rule" {
			continue
		}
		in := proposeRuleIn{Kind: "work", Text: ruleText, Why: reply, Board: board}
		if _, err := tool.Run(ctx, jsonBytes(in)); err != nil {
			t.Fatal(err)
		}
		break
	}
	var ruleID string
	for _, rule := range brain.Rules() {
		if rule.Text == ruleText && rule.Why == reply && rule.Board == board && rule.Confirmed == nil {
			ruleID = rule.ID
			break
		}
	}
	if ruleID == "" || strings.Contains(ruleLines(brain.Rules()), ruleText) || len(brain.View().Notes) != 0 {
		t.Fatal("what Map proposed must show only as a rule waiting for approval")
	}

	api := &API{store: store, brain: brain}
	request := httptest.NewRequest(http.MethodPost, "/api/rules/"+ruleID, strings.NewReader(`{"action":"accept"}`))
	request.SetPathValue("id", ruleID)
	response := httptest.NewRecorder()
	api.answerRule(response, request)
	if response.Code != http.StatusNoContent || !strings.Contains(ruleLines(brain.Rules()), ruleText) {
		t.Fatalf("the approved rule must hold: %d %s", response.Code, response.Body)
	}
}
