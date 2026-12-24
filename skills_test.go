package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// react is the user throwing away or accepting a suggestion of Claude on a board.
func react(s *Store, kind, board string, items int) string {
	x := signal{Kind: kind, Board: board, Project: "demo"}
	for i := range items {
		x.Items = append(x.Items, signalItem{ID: fmt.Sprintf("e%d", i), What: `rect "Stok"`, Op: "put"})
	}
	time.Sleep(20 * time.Millisecond) // the clock of Windows is coarse: the reaction must count as later than the one before
	s.signals.add(x)
	time.Sleep(20 * time.Millisecond)
	return s.signals.newest()[0].ID
}

func draft(evidence ...string) writeSkillIn {
	return writeSkillIn{Name: "Akışı düzeltme", When: "kullanıcının akışını düzeltirken", Steps: []string{"Yeni kutu ekleme.", "Eksikse not bırak."}, Evidence: evidence}
}

func TestSkillNeedsTwoBoards(t *testing.T) {
	store, brain := newTestBrain(t)
	one, two := drawnBoard(t, store, "bir"), drawnBoard(t, store, "iki")
	refused := func(in writeSkillIn, want string) {
		t.Helper()
		if _, err := brain.WriteSkill(in); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%v, want %q", err, want)
		}
	}
	a, b := react(store, "reject", one, 1), react(store, "reject", one, 1)
	refused(draft(), "at least two different boards")
	refused(draft(a, b), "at least two different boards")
	refused(draft(a, "made-up"), "made-up")
	if _, _, ready := brain.skillsReady(); ready {
		t.Fatal("one board is not enough")
	}
	c := react(store, "reject", two, 1)
	if n, boards, ready := brain.skillsReady(); n != 3 || boards != 2 || !ready {
		t.Fatal(n, boards, ready)
	}
	if !strings.Contains(brain.Context("", ""), "get_signals") {
		t.Fatal("brain should say that signals piled up")
	}
	if text := brain.SignalText(); !strings.Contains(text, "* ["+c+"]") || !strings.Contains(text, `new rect "Stok"`) {
		t.Fatal(text)
	}
	if _, _, ready := brain.skillsReady(); ready {
		t.Fatal("already read")
	}
	noSteps := draft(a, c)
	noSteps.Steps = nil
	refused(noSteps, "at least one step")
	if _, err := brain.WriteSkill(draft(a, c)); err != nil {
		t.Fatal(err)
	}
	refused(draft(a, c), "there is a skill with this name")
}

func TestSkillLife(t *testing.T) {
	store, brain := newTestBrain(t)
	one, two := drawnBoard(t, store, "bir"), drawnBoard(t, store, "iki")
	a, b := react(store, "reject", one, 2), react(store, "edit", two, 1)
	id, err := brain.WriteSkill(draft(a, b))
	if err != nil {
		t.Fatal(err)
	}
	card := func() (f Fact) {
		v := brain.View()
		cardFacts(v)
		for _, p := range v.Projects {
			for _, x := range p.Facts {
				if x.ID == id {
					f = x
				}
			}
		}
		return f
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	// an unapproved skill does not show and does not open
	if f := card(); !f.Skill || f.Confirmed != nil || len(f.Boards) != 2 {
		t.Fatalf("%+v", f)
	}
	if strings.Contains(brain.Context("", ""), "Akışı düzeltme") {
		t.Fatal("draft must not reach Claude as a skill")
	}
	if _, err := brain.UseSkill(id, one); err == nil {
		t.Fatal("draft must not be usable")
	}

	// the user corrects it on the card and approves
	must(brain.AnswerSkill(id, "accept", strings.Replace(card().Text, "2. Eksikse", "- Bir şey eksikse", 1)))
	if text := brain.Context("", ""); !strings.Contains(text, "["+id+"] Akışı düzeltme: kullanıcının akışını") || strings.Contains(text, "Yeni kutu ekleme") {
		t.Fatal("only name and time belong in the summary:", text)
	}
	text, err := brain.UseSkill(id, one)
	must(err)
	if !strings.HasSuffix(text, "1. Yeni kutu ekleme.\n2. Bir şey eksikse not bırak.") {
		t.Fatal(text)
	}

	// score: reactions that come later on the board where it was opened
	score := func(want string) {
		t.Helper()
		brain.mu.Lock()
		v := brain.skillViews()[0]
		brain.mu.Unlock()
		if got := fmt.Sprintf("%d/%d %v %d", v.Good, v.Bad, v.Weak, len(v.Uses)); got != want {
			t.Fatalf("%s, want %s", got, want)
		}
	}
	score("0/0 false 1")
	react(store, "accept", one, 2)
	react(store, "reject", two, 5)
	score("2/0 false 1")
	react(store, "reject", one, 3)
	score("2/3 true 1")
	if !strings.Contains(brain.SignalText(), "DOES NOT HELP") {
		t.Fatal("weak skill should be shown")
	}
	_, err = brain.UseSkill(id, one)
	must(err)
	score("2/3 true 1")

	// until the rewritten skill is approved the old one holds
	again := draft(b)
	again.ID, again.Steps = id, []string{"Önce sor."}
	_, err = brain.WriteSkill(again)
	must(err)
	if f := card(); f.Confirmed != nil || !strings.Contains(f.Text, "Önce sor") {
		t.Fatalf("%+v", f)
	}
	if text, _ := brain.UseSkill(id, one); strings.Contains(text, "Önce sor") {
		t.Fatal("old version stays until approved")
	}
	must(brain.AnswerSkill(id, "dismiss", ""))
	if f := card(); f.Confirmed == nil {
		t.Fatal("refusing the rewrite keeps the skill")
	}
	_, err = brain.WriteSkill(again)
	must(err)
	must(brain.AnswerSkill(id, "accept", ""))
	score("0/0 false 0")

	// a deleted skill is not proposed again
	must(brain.AnswerSkill(id, "delete", ""))
	if f := card(); f.ID != "" {
		t.Fatal("still there")
	}
	if _, err := brain.WriteSkill(draft(a, b)); err == nil || !strings.Contains(err.Error(), "did not want") {
		t.Fatal(err)
	}
}

func TestSkillCreditEnds(t *testing.T) {
	store, brain := newTestBrain(t)
	board := drawnBoard(t, store, "bir")
	now := time.Now()
	brain.data.Skills = []*Skill{{ID: "skill-x", Confirmed: &now, Uses: []skillUse{{board, now.Add(-skillCredit - time.Hour)}}}}
	react(store, "reject", board, 4)
	if v := brain.View().Skills[0]; v.Bad != 0 {
		t.Fatal("late reactions do not count", v.Bad)
	}
}
