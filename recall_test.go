package main

import (
	"strings"
	"testing"
	"time"
)

func TestRecallSpacing(t *testing.T) {
	now := time.Date(2026, 12, 16, 23, 30, 0, 0, time.Local)
	r := Recall{Due: recallDue(now, 0)}
	if d := r.Due; d.Day() != 17 || d.Hour() != 4 {
		t.Fatalf("tomorrow means the next morning: %v", d)
	}
	answer := func(result string, at time.Time) {
		t.Helper()
		if err := r.answered(result, at); err != nil {
			t.Fatal(err)
		}
	}
	due := r.Due
	answer("remembered", now) // trying early does not widen the interval
	if r.Step != 0 || !r.Due.Equal(due) {
		t.Fatalf("early practice: %+v", r)
	}
	for _, days := range []int{3, 7, 21, 60, 150, 150} {
		at := r.Due.Add(time.Hour)
		answer("remembered", at)
		if want := at.AddDate(0, 0, days); r.Due.YearDay() != want.YearDay() {
			t.Fatalf("want +%d days from %v, got %v", days, at, r.Due)
		}
	}
	answer("forgot", r.Due)
	if r.Step != 0 || r.Lapses != 1 {
		t.Fatalf("forgetting starts over: %+v", r)
	}
	if r.answered("maybe", now) == nil {
		t.Fatal("unknown result must be rejected")
	}
}

func TestRecallFollowsTheMap(t *testing.T) {
	store, brain := newTestBrain(t)
	id := drawnBoard(t, store, "stok")
	q := recallIn{Question: "Satış neden hızlı?", Answer: "Müşteri bekliyor", About: "Satış hızlı", Elements: []string{"a", "yok"}}
	if _, err := mapCurrent(t, brain, mapBoardIn{Board: id, Summary: "x", Recall: []recallIn{q}}); err == nil {
		t.Fatal("about must be a current decision")
	}
	base := []string{"Satış hızlı", "Kasa tek ekran"}
	m := mustMap(t, brain, mapBoardIn{Board: id, Decisions: base, Recall: []recallIn{q, {Question: "Kasa neden tek?", Answer: "Yer yok"}}})
	if len(m.Recall) != 2 || len(m.Recall[0].Elements) != 1 {
		t.Fatalf("recall: %+v", m.Recall)
	}
	first := m.Recall[0].ID
	if err := brain.AnswerRecall(id, first, "forgot"); err != nil {
		t.Fatal(err)
	}
	if err := brain.AnswerRecall(id, m.Recall[1].ID, "off"); err != nil {
		t.Fatal(err)
	}
	if brain.AnswerRecall(id, "nope", "forgot") == nil {
		t.Fatal("unknown question must be rejected")
	}
	if c := brain.Context("demo", ""); !strings.Contains(c, "could not recall") {
		t.Fatalf("Claude must know what was forgotten:\n%s", c)
	}
	if m = mustMap(t, brain, mapBoardIn{Board: id, Decisions: base}); len(m.Recall) != 2 {
		t.Fatalf("no list keeps the questions: %+v", m.Recall)
	}
	q.Question = "satış neden  hızlı?"
	m = mustMap(t, brain, mapBoardIn{Board: id, Decisions: base, Recall: []recallIn{q}})
	if len(m.Recall) != 2 || m.Recall[0].ID != first || m.Recall[0].Lapses != 1 || !m.Recall[1].Off {
		t.Fatalf("schedule and muted questions must survive: %+v", m.Recall)
	}

	// when the decision changes its old question is dropped, the server sets up a new one for a week later
	other := drawnBoard(t, store, "kasa")
	m = mustMap(t, brain, mapBoardIn{Board: other, Changed: []changeIn{{Old: "Satış hızlı", New: "Satış onaylı", Why: "iade çok", Board: id}}})
	if len(m.Recall) != 1 || !m.Recall[0].Auto || m.Recall[0].Answer != "Satış onaylı — iade çok" || time.Until(m.Recall[0].Due) < 6*24*time.Hour {
		t.Fatalf("change question: %+v", m.Recall)
	}
	if old := brain.data.Boards[id].Recall; len(old) != 1 || old[0].ID == first {
		t.Fatalf("outdated question must go: %+v", old)
	}
	m = mustMap(t, brain, mapBoardIn{Board: other, Decisions: []string{"Satış onaylı"}, Recall: []recallIn{}})
	if len(m.Recall) != 1 {
		t.Fatalf("change question must survive remapping: %+v", m.Recall)
	}
}
