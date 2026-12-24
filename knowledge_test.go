package main

import (
	"strings"
	"testing"
)

func drawnBoard(t *testing.T, s *Store, title string) string {
	t.Helper()
	info, err := s.Create("demo", "", title)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Apply(info.ID, []Op{{"op": "put", "element": Element{"id": "a", "type": "text", "x": 1.0, "y": 1.0, "text": title}}}, "c", ""); err != nil {
		t.Fatal(err)
	}
	return info.ID
}

func mustMap(t *testing.T, b *Brain, in mapBoardIn) *BoardMap {
	t.Helper()
	if in.Summary == "" {
		in.Summary = "özet"
	}
	if _, err := mapCurrent(t, b, in); err != nil {
		t.Fatal(err)
	}
	return b.data.Boards[in.Board]
}

func TestDecisionsNeverVanish(t *testing.T) {
	store, brain := newTestBrain(t)
	id := drawnBoard(t, store, "stok")
	mustMap(t, brain, mapBoardIn{Board: id, Decisions: []string{"Satış hızlı olsun", "Kasa tek ekran"}})

	if _, err := mapCurrent(t, brain, mapBoardIn{Board: id, Decisions: []string{"kasa  tek ekran."}}); err != nil {
		t.Fatal(err)
	}
	if m := brain.data.Boards[id]; m.Summary != "özet" || len(m.Decisions) != 2 || m.Decisions[0] != "Satış hızlı olsun" {
		t.Fatalf("an unmentioned decision must stay: %+v", m)
	}
	if _, err := mapCurrent(t, brain, mapBoardIn{Board: id, Remove: []string{"Kasa tek ekran"}}); err == nil {
		t.Fatal("a decision can only be removed through changed")
	}
	if _, err := mapCurrent(t, brain, mapBoardIn{Board: id, Summary: "x", Changed: []changeIn{{Old: "hiç yok", New: "y"}}}); err == nil {
		t.Fatal("an unknown old decision must be rejected")
	}

	change := mapBoardIn{Board: id, Decisions: []string{"Kasa tek ekran", "satış hızlı olsun"},
		Changed: []changeIn{{Old: "satış hızlı olsun", New: "Satış güvenli olsun", Why: "iade çok"}}}
	for range 2 { // repeating the same call does not add to the history
		m := mustMap(t, brain, change)
		if len(m.Decisions) != 2 || findDecision(m.Decisions, "Satış güvenli olsun") < 0 || len(m.Changes) != 1 || m.Changes[0].Why != "iade çok" {
			t.Fatalf("change: %+v", m)
		}
	}
	if m := mustMap(t, brain, mapBoardIn{Board: id, Decisions: []string{"Kasa tek ekran", "Satış güvenli olsun"}}); len(m.Changes) != 1 {
		t.Fatalf("history must survive remapping: %+v", m.Changes)
	}
	if c := brain.Context("demo", "iade"); !strings.Contains(c, "Satış güvenli olsun") {
		t.Fatalf("history must be searchable:\n%s", c)
	}
}

func TestConflictAcrossBoards(t *testing.T) {
	store, brain := newTestBrain(t)
	first, second := drawnBoard(t, store, "ilk"), drawnBoard(t, store, "ikinci")
	mustMap(t, brain, mapBoardIn{Board: first, Decisions: []string{"A", "B"}})

	if _, err := mapCurrent(t, brain, mapBoardIn{Board: second, Summary: "x", Reading: []Reading{{Text: "C", Fit: "conflicts"}}}); err == nil {
		t.Fatal("a conflict needs the old decision")
	}
	if _, err := mapCurrent(t, brain, mapBoardIn{Board: second, Summary: "x", Reading: []Reading{{Text: "C", Fit: "maybe"}}}); err == nil {
		t.Fatal("unknown fit must be rejected")
	}
	mustMap(t, brain, mapBoardIn{Board: second, Reading: []Reading{{Text: "C", Fit: "conflicts", Against: "A", AgainstBoard: first}}})
	if confirmCurrent(brain, second) == nil {
		t.Fatal("an open conflict must block confirmation")
	}
	if c := brain.Context("demo", ""); !strings.Contains(c, "WAITING FOR A DECISION") {
		t.Fatalf("conflict missing:\n%s", c)
	}

	m := mustMap(t, brain, mapBoardIn{Board: second, Changed: []changeIn{{Old: "a", New: "C", Board: first}}})
	f := brain.data.Boards[first]
	if len(m.Decisions) != 1 || m.Decisions[0] != "C" || len(m.Changes) != 0 {
		t.Fatalf("second: %+v", m)
	}
	if len(f.Decisions) != 1 || f.Decisions[0] != "B" || len(f.Changes) != 1 || f.Changes[0].Board != second {
		t.Fatalf("first: %+v", f)
	}
	for _, bb := range brain.View().Projects[0].Boards {
		if want := map[string]int{first: 0, second: 1}[bb.ID]; len(bb.Changed) != want {
			t.Fatalf("%s changed elsewhere: %+v", bb.ID, bb.Changed)
		}
	}
	if err := confirmCurrent(brain, second); err != nil {
		t.Fatal(err)
	}
}

func TestKnowledgeMap(t *testing.T) {
	store, brain := newTestBrain(t)
	one, two := drawnBoard(t, store, "bir"), drawnBoard(t, store, "iki")
	if _, err := mapCurrent(t, brain, mapBoardIn{Board: one, Summary: "x", Links: links("stok →  → satış")}); err == nil {
		t.Fatal("a link needs a verb")
	}
	mustMap(t, brain, mapBoardIn{Board: one, Links: links("Stok → besler → İade", "Stok → sınırlar → İade", "kasa → yazar → fiş")})
	mustMap(t, brain, mapBoardIn{Board: two, Links: links("stok → Besler → iade", "iade → yorar → kasa")})

	p := brain.View().Projects[0]
	if len(p.Links) != 4 || len(p.Links[0].Boards)+len(p.Links[1].Boards)+len(p.Links[2].Boards)+len(p.Links[3].Boards) != 5 {
		t.Fatalf("links: %+v", p.Links)
	}
	els, err := brain.Knowledge("demo")
	if err != nil {
		t.Fatal(err)
	}
	kinds, labels := map[string]int{}, ""
	for _, e := range els {
		kinds[str(e, "type")]++
		labels += str(e, "label") + "|"
	}
	if kinds["ellipse"] != 4 || kinds["arrow"] != 3 || !strings.Contains(labels, "sınırlar") {
		t.Fatalf("map: %v %s", kinds, labels)
	}
	c := brain.Context("", "FİŞ") // association: fiş → kasa → iade comes, stok → iade two steps away does not
	if !strings.Contains(c, "kasa → yazar → fiş") || !strings.Contains(c, "iade → yorar → kasa") || strings.Contains(c, "besler") {
		t.Fatalf("one-step recall:\n%s", c)
	}
	if !strings.Contains(foldText(brain.Context("demo", "")), "stok → besler → iade") {
		t.Fatal("project context must list links")
	}
}
