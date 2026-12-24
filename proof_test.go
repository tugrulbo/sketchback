package main

import (
	"strings"
	"testing"
)

// links builds link input from lines "a → b → c".
func links(lines ...string) []linkIn {
	out := make([]linkIn, len(lines))
	for i, s := range lines {
		p := strings.Split(s, " → ")
		out[i] = linkIn{From: p[0], Verb: p[1], To: p[2]}
	}
	return out
}

func putAll(t *testing.T, s *Store, board string, els ...Element) {
	t.Helper()
	for _, e := range els {
		if _, _, err := s.Apply(board, []Op{{"op": "put", "element": e}}, "c", ""); err != nil {
			t.Fatal(err)
		}
	}
}

func drawnPair(author string) []Element {
	box := func(id, label string, x float64) Element {
		return Element{"id": id, "type": "rect", "x": x, "y": 300.0, "w": 140.0, "h": 60.0, "label": label, "author": author}
	}
	return []Element{box("s", "Stok", 0), box("r", "Raf", 400),
		{"id": "sr", "type": "arrow", "x": 140.0, "y": 330.0, "points": []any{[]any{0.0, 0.0}, []any{260.0, 0.0}}, "from": "s", "to": "r", "author": author}}
}

func projectLink(t *testing.T, b *Brain, s string) BoardLink {
	t.Helper()
	for _, l := range b.View().Projects[0].Links {
		if foldText(l.String()) == foldText(s) {
			return l
		}
	}
	t.Fatalf("no link %q in %+v", s, b.View().Projects[0].Links)
	return BoardLink{}
}

func TestLinkProof(t *testing.T) {
	store, brain := newTestBrain(t)
	mine, claudes := drawnBoard(t, store, "benim"), drawnBoard(t, store, "claude'un")
	putAll(t, store, mine, drawnPair("user")...)
	putAll(t, store, claudes, drawnPair("claude")...)

	// the arrow becomes the proof by itself; if the user drew it it is not a guess
	mustMap(t, brain, mapBoardIn{Board: claudes, Links: links("stok → durur → raf")})
	if p := projectLink(t, brain, "stok → durur → raf").best(); p.state() != linkGuess || strings.Join(p.Elements, ",") != "s,sr,r" {
		t.Fatalf("claude's arrow is a guess with proof: %+v", p)
	}
	mustMap(t, brain, mapBoardIn{Board: mine, Links: links("stok → durur → raf", "raf → taşır → kutu")})
	l := projectLink(t, brain, "stok → durur → raf")
	if len(l.Proofs) != 2 || l.best().Board != mine || l.best().state() != linkDrawn || l.mark() != " ✎" {
		t.Fatalf("the user's drawing is the best proof: %+v", l)
	}
	if p := projectLink(t, brain, "raf → taşır → kutu").best(); p.state() != linkGuess || len(p.Elements) != 0 || p.Lost {
		t.Fatalf("an undrawn link has no proof: %+v", p)
	}

	// if Claude joined two shapes of the user the relation is still Claude's guess
	putAll(t, store, mine, Element{"id": "sr", "type": "arrow", "x": 140.0, "y": 330.0, "points": []any{[]any{0.0, 0.0}, []any{260.0, 0.0}}, "from": "s", "to": "r", "author": "claude"})
	if p := projectLink(t, brain, "stok → durur → raf").best(); p.state() != linkGuess {
		t.Fatalf("claude's arrow between the user's shapes: %+v", p)
	}

	mustMap(t, brain, mapBoardIn{Board: mine})
	// the confirmation stays on the link; a link that comes later is unconfirmed, adding proof does not break a confirmation
	if err := confirmCurrent(brain, mine); err != nil {
		t.Fatal(err)
	}
	ev := links("raf → taşır → kutu")
	ev[0].Elements = []string{"r", "yok-boyle-bir-oge"}
	if m := mustMap(t, brain, mapBoardIn{Board: mine, Links: ev}); !m.Confirmed || len(m.Links) != 2 || len(m.Links[1].Elements) != 1 || m.Links[1].Confirmed == nil {
		t.Fatalf("better proof keeps the confirmation: %+v", m)
	}
	if m := mustMap(t, brain, mapBoardIn{Board: mine, Links: links("kutu → sığar → raf")}); m.Confirmed {
		t.Fatal("a new link must be confirmed again")
	}
	c := brain.Context("demo", "")
	for _, want := range []string{"durur → raf ✓", "taşır → kutu ✓", "kutu → sığar → raf\n"} {
		if !strings.Contains(strings.ToLower(c), want) {
			t.Fatalf("%q missing:\n%s", want, c)
		}
	}

	// when the drawing is deleted the proof is lost but the information and the confirmation stay
	if _, _, err := store.Apply(mine, []Op{{"op": "remove", "ids": []any{"s", "sr", "r"}}}, "c", ""); err != nil {
		t.Fatal(err)
	}
	l = projectLink(t, brain, "raf → taşır → kutu")
	if p := l.best(); !p.Lost || p.state() != linkConfirmed || !strings.Contains(p.String(), "deleted") {
		t.Fatalf("lost proof: %+v", p)
	}
	// a link Claude wrote together with the sign it saw in the map can be removed too
	if m := mustMap(t, brain, mapBoardIn{Board: mine, Remove: []string{"raf → taşır → kutu ✓"}}); len(m.Links) != 2 {
		t.Fatalf("remove with mark: %+v", m.Links)
	}
}

func TestSameConcept(t *testing.T) {
	store, brain := newTestBrain(t)
	one, two := drawnBoard(t, store, "bir"), drawnBoard(t, store, "iki")
	mustMap(t, brain, mapBoardIn{Board: one, Concepts: []string{"Skadis"}, Links: links("Skadis → asılır → duvar", "ayak → tutar → Skadis")})
	mustMap(t, brain, mapBoardIn{Board: two, Links: links("ayak → tutar → Skadis pano", "Skadis → benzer → Skadis pano")})
	if n := len(brain.View().Projects[0].Links); n != 4 {
		t.Fatalf("before: %d", n)
	}
	m := mustMap(t, brain, mapBoardIn{Board: two, Same: []Alias{{Name: "Skadis pano", Also: "Skadis"}}})
	v := brain.View()
	if len(m.Same) != 1 || len(v.Projects[0].Links) != 2 || len(projectLink(t, brain, "ayak → tutar → Skadis pano").Proofs) != 2 {
		t.Fatalf("merged: %+v", v.Projects[0].Links)
	}
	for _, c := range v.Concepts {
		if foldText(c.Name) == "skadis" {
			t.Fatal("the other name must not stay a concept")
		}
	}
	if len(brain.data.Boards[one].Links) != 2 || brain.data.Boards[one].Links[0].From != "Skadis" {
		t.Fatal("stored maps keep their own wording")
	}
	for _, bad := range [][]Alias{{{"Skadis", "Skadis pano"}}, {{"duvar", "skadis"}}, {{"a", "A"}}, {{"a", ""}}} {
		if _, err := mapCurrent(t, brain, mapBoardIn{Board: one, Same: bad}); err == nil {
			t.Fatalf("must be rejected: %+v", bad)
		}
	}
	if c := brain.Context("demo", "Skadis"); !strings.Contains(c, "Skadis pano → asılır → duvar") || !strings.Contains(c, "same thing: Skadis = Skadis pano") {
		t.Fatalf("search by the other name:\n%s", c)
	}

	// suggestion: links come for the other name too, what is drawn already is not suggested
	now := drawnBoard(t, store, "üç")
	putAll(t, store, now, Element{"id": "x", "type": "rect", "x": 0.0, "y": 0.0, "w": 100.0, "h": 50.0, "label": "skadis"})
	if got, err := brain.Suggest(now, "x"); err != nil || len(got) != 2 {
		t.Fatalf("%v %+v", err, got)
	}

	els, err := brain.Knowledge("demo")
	if err != nil {
		t.Fatal(err)
	}
	tips := ""
	for _, e := range els {
		tips += str(e, "tip") + "\n"
	}
	if !strings.Contains(tips, "other name: Skadis") || strings.Count(tips, "ayak → tutar → Skadis pano") != 1 {
		t.Fatalf("tips:\n%s", tips)
	}

	if m := mustMap(t, brain, mapBoardIn{Board: two, Remove: []string{"Skadis = Skadis pano"}}); len(m.Same) != 0 || len(brain.View().Projects[0].Links) != 4 {
		t.Fatalf("undo: %+v", m.Same)
	}
}

func TestKnowledgeShowsProof(t *testing.T) {
	store, brain := newTestBrain(t)
	id := drawnBoard(t, store, "bir")
	putAll(t, store, id, drawnPair("user")...)
	mustMap(t, brain, mapBoardIn{Board: id, Links: links("stok → durur → raf", "raf → taşır → kutu")})
	look := func() map[string]Element {
		els, err := brain.Knowledge("demo")
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]Element{}
		for _, e := range els {
			out[strings.ReplaceAll(str(e, "label"), "\n", " ")] = e
		}
		return out
	}
	els := look()
	if str(els["durur"], "strokeStyle") != "solid" || str(els["taşır"], "strokeStyle") != "dashed" {
		t.Fatalf("drawn is solid, a guess dashed: %v / %v", els["durur"], els["taşır"])
	}
	if p := els["stok"]["proof"].(Proof); p.Board != id || len(p.Elements) != 1 || p.Elements[0] != "s" {
		t.Fatalf("a concept leads to its shape: %+v", p)
	}
	if err := confirmCurrent(brain, id); err != nil {
		t.Fatal(err)
	}
	if e := look()["taşır"]; str(e, "strokeStyle") != "solid" || !strings.Contains(str(e, "tip"), "you confirmed") {
		t.Fatalf("confirmed: %v", e)
	}
}
