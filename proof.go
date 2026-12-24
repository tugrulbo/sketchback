package main

// Proof: every link in the knowledge map carries where it came from. On which board and with which elements it is drawn; who put them there;
// did the user confirm it? What Claude read is a guess until the user confirms it or draws it.
// Two names of the same thing (Skadis = Skadis board) are gathered in one node; the spelling in the maps does not change, they are joined only when read.

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Proof is what a link rests on on one board.
type Proof struct {
	Board     string     `json:"board"`
	Elements  []string   `json:"elements,omitempty"`  // proof elements that are still on the board
	Drawn     bool       `json:"drawn,omitempty"`     // the user drew or wrote the relation
	Lost      bool       `json:"lost,omitempty"`      // it had a drawing, which was deleted
	Confirmed *time.Time `json:"confirmed,omitempty"` // the user saw this link and confirmed the map
}

const (
	linkGuess = iota
	linkDrawn
	linkConfirmed
)

func (p Proof) state() int {
	switch {
	case p.Confirmed != nil:
		return linkConfirmed
	case p.Drawn:
		return linkDrawn
	}
	return linkGuess
}

func (p Proof) String() string {
	s := tr("Claude's reading, you have not confirmed it yet")
	switch p.state() {
	case linkConfirmed:
		s = tr("you confirmed it (") + p.Confirmed.Format(dateForm("2 Jan 2006", "02.01.2006")) + ")"
	case linkDrawn:
		s = tr("your drawing, you have not confirmed it yet")
	}
	if p.Lost {
		s += tr("; its drawing was deleted")
	} else if len(p.Elements) == 0 {
		s += tr("; its place in the drawing is not known")
	}
	return s
}

// best is the strongest proof of a link: confirmed first, then drawn by hand; if equal the one whose drawing can be shown.
func (l BoardLink) best() Proof {
	return slices.MaxFunc(l.Proofs, func(a, b Proof) int {
		if d := a.state() - b.state(); d != 0 {
			return d
		}
		return min(len(a.Elements), 1) - min(len(b.Elements), 1)
	})
}

// mark is the sign in the text for Claude; linkMarks explains it.
func (l BoardLink) mark() string { return [...]string{"", " ✎", " ✓"}[l.best().state()] }

const linkMarks = "✓ confirmed by the user, ✎ drawn by the user, no sign: your reading, do not treat as certain"

// keepOn drops ids of elements that are not on the board.
func keepOn(els []Element, ids []string) []string {
	return slices.DeleteFunc(cleanList(ids), func(id string) bool { return indexOf(els, id) < 0 })
}

// drawnByUser: did the user tell the relation? If there is an arrow in the proof whoever put it there decides (Claude may have
// joined two shapes of the user), else all elements must be the user's.
func drawnByUser(els []Element, ids []string) bool {
	arrow, all := false, len(ids) > 0
	for _, id := range ids {
		e := els[indexOf(els, id)]
		mine := str(e, "author") == "user"
		if str(e, "type") == "arrow" {
			if mine {
				return true
			}
			arrow = true
		}
		all = all && mine
	}
	return all && !arrow
}

// findProofs: for links without a proof a labelled arrow joining the same two concepts on the board becomes the proof.
func findProofs(links []Link, els []Element, names nameBook) {
	drawn := drawnLinks(els)
	for i, l := range links {
		if len(keepOn(els, l.Elements)) > 0 {
			continue
		}
		at := slices.IndexFunc(drawn, func(d Link) bool {
			return speaksOf(names.of(d.From), names.of(l.From)) == 2 && speaksOf(names.of(d.To), names.of(l.To)) == 2
		})
		if at >= 0 {
			links[i].Elements = drawn[at].Elements
		}
	}
}

// ---------- names of the same thing ----------

type Alias struct {
	Name string `json:"name" jsonschema:"name to be used in the brain"`
	Also string `json:"also" jsonschema:"other name of the same thing"`
}

func (a Alias) String() string { return a.Also + " = " + a.Name }

// nameBook is other name → main name in the project.
type nameBook map[string]Alias

func bookOf(maps []*BoardMap) nameBook {
	n := nameBook{}
	for _, m := range maps {
		if m == nil {
			continue
		}
		for _, a := range m.Same {
			if _, ok := n[foldText(a.Also)]; !ok {
				n[foldText(a.Also)] = a
			}
		}
	}
	return n
}

func (n nameBook) of(name string) string {
	for range 5 { // joining projects may have made a loop
		next, ok := n[foldText(name)]
		if !ok {
			break
		}
		name = next.Name
	}
	return name
}

// others are the other names of a main name.
func (n nameBook) others(name string) []string {
	var out []string
	for also, a := range n {
		if foldText(n.of(also)) == foldText(name) && also != foldText(name) {
			out = append(out, a.Also)
		}
	}
	slices.Sort(out)
	return out
}

func (n nameBook) lines() []string {
	var out []string
	for _, a := range n {
		out = append(out, a.String())
	}
	slices.Sort(out)
	return out
}

// cleanSame checks new names; book are the names the project knows.
func cleanSame(in []Alias, book nameBook) ([]Alias, error) {
	var out []Alias
	for _, a := range in {
		a = Alias{strings.TrimSpace(a.Name), strings.TrimSpace(a.Also)}
		name, also := foldText(a.Name), foldText(a.Also)
		if name == "" || also == "" || name == also {
			return nil, fmt.Errorf("same: needs two different names: %q", a.String())
		}
		if known, ok := book[also]; ok {
			if foldText(known.Name) != name {
				return nil, fmt.Errorf("same: %q already means %q; if that is wrong first remove: %q", a.Also, known.Name, known.String())
			}
			continue
		}
		if foldText(book.of(a.Name)) == also {
			return nil, fmt.Errorf("same: the reverse is there already: %s = %s", a.Name, book.of(a.Name))
		}
		book[also] = a
		out = append(out, a)
	}
	return out, nil
}

// projectMapsLocked are the board maps of the project.
func (b *Brain) projectMapsLocked(boards []string) []*BoardMap {
	out := make([]*BoardMap, 0, len(boards))
	for _, id := range boards {
		out = append(out, b.data.Boards[id])
	}
	return out
}

// ---------- joining ----------

// mergeLinks joins the links on the boards of the project: the same link is one row, each board a proof.
func (b *Brain) mergeLinks(boards []BrainBoard, names nameBook) []BoardLink {
	var out []BoardLink
	at := map[string]int{}
	for _, bb := range boards {
		if bb.Map == nil || len(bb.Map.Links) == 0 {
			continue
		}
		v, _ := b.store.Get(bb.ID)
		for _, l := range bb.Map.Links {
			p := Proof{Board: bb.ID, Elements: keepOn(v.Elements, l.Elements), Confirmed: l.Confirmed}
			p.Lost = len(l.Elements) > 0 && len(p.Elements) == 0
			p.Drawn = drawnByUser(v.Elements, p.Elements)
			l = Link{From: names.of(l.From), Verb: l.Verb, To: names.of(l.To)}
			if foldText(l.From) == foldText(l.To) {
				continue // a link that points to itself once two names are joined
			}
			i, ok := at[l.key()]
			if !ok {
				i = len(out)
				at[l.key()] = i
				out = append(out, BoardLink{From: l.From, Verb: l.Verb, To: l.To})
			}
			if n := len(out[i].Boards); n == 0 || out[i].Boards[n-1] != bb.ID { // the same board may have written it with two names
				out[i].Boards = append(out[i].Boards, bb.ID)
			}
			out[i].Proofs = append(out[i].Proofs, p)
		}
	}
	return out
}

// nodeProof is where the concept is drawn: the shape with its name, else the proof of one of its links.
func (b *Brain) nodeProof(name string, boards []string, links []BoardLink, names nameBook) Proof {
	for _, id := range boards {
		v, _ := b.store.Get(id)
		for _, e := range v.Elements {
			if str(e, "type") != "arrow" && speaksOf(names.of(labelOf(e)), name) == 2 {
				return Proof{Board: id, Elements: []string{str(e, "id")}}
			}
		}
	}
	for _, l := range links {
		if p := l.best(); foldText(l.From) == foldText(name) || foldText(l.To) == foldText(name) {
			return p
		}
	}
	return Proof{}
}
