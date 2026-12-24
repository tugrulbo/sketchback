package main

import (
	"strings"
	"testing"
	"time"
)

// agoDays makes a board look untouched for n days.
func agoDays(s *Store, b *Brain, id string, n int) {
	at := time.Now().AddDate(0, 0, -n)
	s.mu.Lock()
	s.boards[id].Updated = at
	s.mu.Unlock()
	if m := b.data.Boards[id]; m != nil {
		m.Mapped = at
	}
	delete(b.data.Seen, id)
}

func boardIn2(t *testing.T, b *Brain, id string) BrainBoard {
	t.Helper()
	for _, p := range b.View().Projects {
		for _, bb := range p.Boards {
			if bb.ID == id {
				return bb
			}
		}
	}
	t.Fatalf("no board %s", id)
	return BrainBoard{}
}

func TestRepeatedDecisionBecomesKnowledge(t *testing.T) {
	store, brain := newTestBrain(t)
	a, b := drawnBoard(t, store, "stok"), drawnBoard(t, store, "kasa")
	facts := func() []Fact { return brain.View().Projects[0].Facts }
	mustMap(t, brain, mapBoardIn{Board: a, Decisions: []string{"Veri yerelde kalır", "Stok anlık"}})
	if len(facts()) != 0 {
		t.Fatal("one board is not a repeat")
	}
	mustMap(t, brain, mapBoardIn{Board: b, Decisions: []string{"veri yerelde kalır."}})
	fs := facts()
	if len(fs) != 1 || fs[0].Confirmed != nil || len(fs[0].Boards) != 2 {
		t.Fatalf("repeat must be proposed, not decided: %+v", fs)
	}
	if c := brain.Context("demo", ""); strings.Contains(c, "PROJECT FACTS") || !strings.Contains(c, "proposed project facts") {
		t.Fatalf("a proposal must not read as knowledge:\n%s", c)
	}
	if err := brain.AnswerFact("demo", fs[0].ID, "accept", "Veri hep kullanıcının bilgisayarında kalır"); err != nil {
		t.Fatal(err)
	}
	c := brain.Context("demo", "")
	if !strings.Contains(c, "PROJECT FACTS") || strings.Count(strings.ToLower(c), "veri yerelde kalır") != 0 || !strings.Contains(c, "+1 decisions in the project facts") {
		t.Fatalf("knowledge must replace the repeats:\n%s", c)
	}
	// when the decision it rests on changes it is asked again
	mustMap(t, brain, mapBoardIn{Board: a, Decisions: []string{"Stok anlık"}, Changed: []changeIn{{Old: "Veri yerelde kalır", New: "Veri yedeklenir"}}})
	f := facts()[0]
	if f.Changed == nil || f.Changed.New != "Veri yedeklenir" || !strings.Contains(brain.Context("demo", ""), "CAREFUL") {
		t.Fatalf("changed decision must put the fact in doubt: %+v", f)
	}
	if err := brain.AnswerFact("demo", f.ID, "dismiss", ""); err != nil {
		t.Fatal(err)
	}
	mustMap(t, brain, mapBoardIn{Board: b, Decisions: []string{"veri yerelde kalır.", "Veri yedeklenir"}})
	for _, f := range facts() {
		if f.covers("veri yerelde kalır") {
			t.Fatalf("dismissed must stay dismissed: %+v", f)
		}
	}
}

func TestReviewProposals(t *testing.T) {
	store, brain := newTestBrain(t)
	a, b := drawnBoard(t, store, "stok"), drawnBoard(t, store, "kasa")
	mustMap(t, brain, mapBoardIn{Board: a, Decisions: []string{"Stok anlık"}})
	mustMap(t, brain, mapBoardIn{Board: b, Decisions: []string{"Kasa beklemez"}})
	if err := brain.RequestReview("demo"); err != nil {
		t.Fatal(err)
	}
	if _, err := brain.MapProject("demo", "dükkân", nil); err != nil || len(brain.RequestedReviews()) != 1 {
		t.Fatalf("a plain summary is not a review: %v", err)
	}
	for _, bad := range []factIn{{Text: "x", Boards: []string{a}}, {Text: "x", Boards: []string{a, "yok"}}, {Text: "x", Boards: []string{a, b}, Decisions: []string{"uydurma"}}} {
		if _, err := brain.MapProject("demo", "s", []factIn{bad}); err == nil {
			t.Fatalf("must be rejected: %+v", bad)
		}
	}
	good := factIn{Text: "Müşteri hiç beklemez", Boards: []string{a, b}, Decisions: []string{"stok anlık", "Kasa beklemez"}}
	if _, err := brain.MapProject("demo", "dükkân", []factIn{good}); err != nil {
		t.Fatal(err)
	}
	p := brain.View().Projects[0]
	if len(p.Facts) != 1 || p.Reviewing || p.Reviewed == nil {
		t.Fatalf("%+v", p)
	}
	if err := brain.AnswerFact("demo", p.Facts[0].ID, "accept", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := brain.MapProject("demo", "yeni özet", nil); err != nil || len(brain.View().Projects[0].Facts) != 1 {
		t.Fatal("rewriting the summary must keep the knowledge")
	}
	if skipped, err := brain.MapProject("demo", "s", []factIn{good}); err != nil || len(skipped) != 1 {
		t.Fatalf("known fact must be skipped: %v %v", skipped, err)
	}
	// the user picked the new side of a contradiction: the project fact changes directly
	mustMap(t, brain, mapBoardIn{Board: a, Decisions: []string{"Stok anlık"}, Changed: []changeIn{{Old: "müşteri hiç beklemez", New: "Müşteri en çok 1 dk bekler"}}})
	if f := brain.View().Projects[0].Facts[0]; f.Text != "Müşteri en çok 1 dk bekler" || f.Changed != nil {
		t.Fatalf("%+v", f)
	}
}

func TestFadeAndArchive(t *testing.T) {
	store, brain := newTestBrain(t)
	id := drawnBoard(t, store, "eski")
	mustMap(t, brain, mapBoardIn{Board: id, Summary: "eski iş", Concepts: []string{"depo"}, Decisions: []string{"Raf 40 cm"}})
	if b := boardIn2(t, brain, id); b.Faded || b.Archivable {
		t.Fatalf("fresh board: %+v", b)
	}
	agoDays(store, brain, id, 45)
	if b := boardIn2(t, brain, id); !b.Faded || b.Archivable || b.Idle != 45 {
		t.Fatalf("45 days: %+v", b)
	}
	if c := brain.Context("demo", ""); !strings.Contains(c, "faded") || !strings.Contains(c, "Raf 40 cm") || strings.Contains(c, "concepts: depo") {
		t.Fatalf("faded board keeps its decisions only:\n%s", c)
	}
	v, _ := store.Get(id)
	brain.Touch(v)
	if b := boardIn2(t, brain, id); b.Faded {
		t.Fatal("opening a board brings it back")
	}
	agoDays(store, brain, id, 100)
	if b := boardIn2(t, brain, id); !b.Archivable {
		t.Fatalf("100 days: %+v", b)
	}
	if err := brain.Archive(id, true); err != nil {
		t.Fatal(err)
	}
	c := brain.Context("demo", "")
	if b := boardIn2(t, brain, id); !b.Archived || b.Faded || b.Archivable {
		t.Fatalf("archived: %+v", b)
	}
	if strings.Contains(c, "eski iş") || !strings.Contains(c, "archived · decisions: Raf 40 cm") {
		t.Fatalf("archived board: decisions stay, details go:\n%s", c)
	}
	if c := brain.Context("", "depo"); !strings.Contains(c, "eski iş") || !strings.Contains(c, "archived") {
		t.Fatalf("search must reach the archive:\n%s", c)
	}
	brain.data.Archived[id] = time.Now().Add(-time.Minute)
	if _, _, err := store.Apply(id, []Op{{"op": "put", "element": Element{"id": "b", "type": "text", "x": 1.0, "y": 50.0, "text": "geri"}}}, "c", ""); err != nil {
		t.Fatal(err)
	}
	if boardIn2(t, brain, id).Archived {
		t.Fatal("drawing on it takes it out of the archive")
	}
}
