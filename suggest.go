package main

// Suggestions while drawing: when the user names a shape, concepts linked with it in the past are suggested as a faint drawing.
// Claude is not called: the sources are the links in the brain (concept → verb → concept) and labelled arrows drawn on other boards.

import (
	"net/http"
	"slices"
	"strings"
)

const maxGhosts = 3

type suggestion struct {
	Text     string    `json:"text"`
	Verb     string    `json:"verb"`
	Out      bool      `json:"out"`      // does the arrow go to the new concept
	Boards   []string  `json:"boards"`   // where it is known from
	Elements []Element `json:"elements"` // ready elements in their places: shape + arrow
}

func labelOf(e Element) string {
	s := str(e, "label")
	if str(e, "type") == "text" {
		s = str(e, "text")
	} else if isTable(e) || isChart(e) { // not the columns or numbers: the name of the table, the title of the chart
		s, _, _ = strings.Cut(s, "\n")
	}
	return strings.Join(strings.Fields(s), " ")
}

// drawnLinks are arrows on the board that join two named shapes.
func drawnLinks(els []Element) []Link {
	names := map[string]string{}
	for _, e := range els {
		if s := labelOf(e); s != "" && len([]rune(s)) <= 40 {
			names[str(e, "id")] = s
		}
	}
	var out []Link
	for _, e := range els {
		a, b := names[str(e, "from")], names[str(e, "to")]
		if str(e, "type") == "arrow" && e["above"] != true && a != "" && b != "" && foldText(a) != foldText(b) {
			out = append(out, Link{From: a, Verb: strings.Join(strings.Fields(str(e, "label")), " "), To: b, Elements: []string{str(e, "from"), str(e, "id"), str(e, "to")}})
		}
	}
	return out
}

// speaksOf: is the text this concept (2), or does it appear as a word in a short text (1)?
func speaksOf(text, concept string) int {
	t, c := strings.Trim(foldText(text), " .,!?★:"), foldText(concept)
	switch {
	case t == c:
		return 2
	case len([]rune(c)) >= 3 && len(strings.Fields(t)) <= 4 && strings.Contains(" "+t+" ", " "+c+" "):
		return 1
	}
	return 0
}

func (b *Brain) Suggest(board, element string) ([]suggestion, error) {
	v, err := b.store.Get(board)
	if err != nil {
		return nil, err
	}
	out := []suggestion{}
	i := indexOf(v.Elements, element)
	if tuning().NoSuggest || i < 0 || labelOf(v.Elements[i]) == "" || str(v.Elements[i], "type") == "arrow" || isLifeline(v.Elements[i]) || isChart(v.Elements[i]) || isFrame(v.Elements[i]) {
		return out, nil
	}
	source := v.Elements[i]
	text := labelOf(source)
	here := map[string]bool{}
	all := withPencil(v.Elements, v.Pencil)
	for _, e := range all {
		here[foldText(labelOf(e))] = true
	}
	scores := map[string]int{}
	add := func(l Link, from string, weight int, names nameBook) {
		l.From, l.To = names.of(l.From), names.of(l.To)
		for _, side := range []suggestion{{Text: l.To, Verb: l.Verb, Out: true}, {Text: l.From, Verb: l.Verb}} {
			known := l.From
			if !side.Out {
				known = l.To
			}
			fit := max(speaksOf(text, known), speaksOf(names.of(text), known))
			if fit == 0 || here[foldText(side.Text)] || slices.ContainsFunc(names.others(side.Text), func(s string) bool { return here[foldText(s)] }) {
				continue
			}
			key := foldText(side.Text) // a concept is suggested once, with its strongest link
			at := slices.IndexFunc(out, func(s suggestion) bool { return foldText(s.Text) == key })
			if at < 0 {
				out, at = append(out, side), len(out)
			}
			if s := &out[at]; !slices.Contains(s.Boards, from) {
				s.Boards = append(s.Boards, from)
				scores[key] += weight + fit*2
			}
		}
	}
	for _, p := range b.View().Projects {
		weight := 1
		if p.ID == v.Project {
			weight = 3
		}
		for _, bb := range p.Boards {
			if bb.ID == board {
				continue // do not suggest again what was deleted on this board
			}
			if bb.Map != nil {
				for _, l := range bb.Map.Links {
					add(l, bb.ID, weight, p.names)
				}
			}
			if bv, err := b.store.Get(bb.ID); err == nil {
				for _, l := range drawnLinks(bv.Elements) {
					add(l, bb.ID, weight, p.names)
				}
			}
		}
	}
	slices.SortStableFunc(out, func(x, y suggestion) int { return scores[foldText(y.Text)] - scores[foldText(x.Text)] })
	out = out[:min(len(out), maxGhosts)]
	placeGhosts(source, all, out)
	return out, nil
}

// placeGhosts puts the suggestions next to the source (outgoing right, incoming left) and moves them below occupied places.
func placeGhosts(source Element, els []Element, list []suggestion) {
	s, _ := shapeOf(source)
	var busy [][4]float64
	for _, e := range els {
		if b := elemBounds(e); !(b[0] <= s.x && b[1] <= s.y && b[2] >= s.x+s.w && b[3] >= s.y+s.h) { // a frame around it is not in the way
			busy = append(busy, b)
		}
	}
	kind := str(source, "type")
	size := num(source, "fontSize", 20)
	for i := range list {
		g := &list[i]
		box := Element{"id": newID(), "type": kind, "author": "user"}
		for _, k := range []string{"stroke", "fill", "fillStyle", "strokeWidth", "strokeStyle", "roughness", "round", "fontSize", "labelColor"} {
			if x, ok := source[k]; ok {
				box[k] = x
			}
		}
		w, h := textSize(g.Text, size)
		if kind == "text" {
			box["text"] = g.Text
		} else {
			box["label"], box["fontSize"] = g.Text, size
			room := 1.25
			if kind != "rect" {
				room = 1.7
			}
			w, h = max(s.w, w*room+20), max(s.h, h*room)
		}
		vw, _ := textSize(g.Verb, 16)
		gap := max(110, vw+50)
		x := s.x + s.w + gap
		if !g.Out {
			x = s.x - gap - w
		}
		y := s.cy() - h/2
		for range 30 {
			hit := slices.IndexFunc(busy, func(b [4]float64) bool { return intersects(b, []float64{x - 10, y - 10, x + w + 10, y + h + 10}) })
			if hit < 0 {
				break
			}
			y = busy[hit][3] + 24
		}
		box["x"], box["y"], box["w"], box["h"] = round1(x), round1(y), round1(w), round1(h)
		busy = append(busy, [4]float64{x, y, x + w, y + h})
		from, to := str(source, "id"), str(box, "id")
		if !g.Out {
			from, to = to, from
		}
		arrow := Element{"id": newID(), "type": "arrow", "x": s.cx(), "y": s.cy(), "points": []any{[]any{0.0, 0.0}, []any{1.0, 1.0}}, "from": from, "to": to, "author": "user"}
		if g.Verb != "" {
			arrow["label"], arrow["fontSize"] = g.Verb, 16.0
		}
		g.Elements = []Element{box, arrow}
		routed := append([]Element{source}, g.Elements...)
		routeArrows(routed)
		copy(g.Elements, routed[1:])
	}
}

func (a *API) suggest(w http.ResponseWriter, r *http.Request) {
	list, err := a.brain.Suggest(r.PathValue("id"), r.URL.Query().Get("element"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, list)
}
