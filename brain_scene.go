package main

// Drawing of the brain view: projects, board cards, concepts, notes and knowledge maps become one read-only scene.
// The window only shows it and handles clicks: bb:<board> opens the board of the card, bg:<project> goes to the knowledge map.

import (
	"fmt"
	"slices"
	"strings"
)

const (
	brainPurple = "#7255d9"
	brainGray   = "#737887"
	brainInk    = "#202333"
	brainTeal   = "#138c78"
)

type sceneBuilder struct {
	els []Element
	n   int
}

// add adds the element and returns the height it takes. The seed is fixed: the same drawing every time.
func (s *sceneBuilder) add(e Element) float64 {
	if _, ok := e["id"]; !ok {
		e["id"] = fmt.Sprintf("bz:%d", s.n)
	}
	s.n++
	e["seed"] = float64(1000 + s.n)
	s.els = append(s.els, e)
	b := elemBounds(e)
	return b[3] - b[1]
}

func (s *sceneBuilder) text(x, y, size float64, color, text string) float64 {
	return s.add(Element{"type": "text", "x": x, "y": y, "text": text, "fontSize": size, "stroke": color})
}

func (s *sceneBuilder) box(id, kind string, x, y, w, h, size float64, label, color, fill string) Element {
	e := Element{"type": kind, "x": x, "y": y, "w": w, "h": h, "label": label, "fontSize": size, "stroke": color, "labelColor": color, "fill": fill, "fillStyle": "solid", "roughness": 0.0, "strokeWidth": 1.5}
	if id != "" {
		e["id"] = id
	}
	if kind == "rect" {
		e["round"] = true
	}
	s.add(e)
	return e
}

func (b *Brain) Scene() []Element {
	const colW, gap, top = 300.0, 60.0, 120.0
	v, s := b.View(), &sceneBuilder{}
	total, mapped := 0, 0
	for _, p := range v.Projects {
		for _, bb := range p.Boards {
			total++
			if bb.Map != nil {
				mapped++
			}
		}
	}
	s.text(0, 0, 40, brainInk, tr("Brain"))
	s.text(0, 58, 16, brainGray, fmt.Sprintf(tr("%d projects · %d boards · %d mapped · %d notes  —  click a board to open it"), len(v.Projects), total, mapped, len(v.Notes)))

	graphs := map[string][]Element{}
	for _, p := range v.Projects {
		if len(p.Links) > 0 {
			if els, err := b.Knowledge(p.ID); err == nil {
				graphs[p.ID] = els
			}
		}
	}
	cards := map[string][2]float64{}
	x, maxY := 0.0, top
	for _, p := range v.Projects {
		y := top
		s.box("", "rect", x, y, colW, 56, 20, p.Title, brainPurple, "#eee9fc")
		y += 66
		if p.Summary != "" {
			y += s.text(x, y, 14, "#1971c2", wrapWords(p.Summary, 40)) + 14
		}
		for _, f := range p.Facts {
			if f.Confirmed != nil && f.Changed == nil {
				y += s.text(x, y, 14, "#2f9e44", wrapWords("✓ "+f.Text, 40)) + 6
			}
		}
		if len(p.Facts) > 0 {
			y += 8
		}
		if len(graphs[p.ID]) > 0 {
			s.box("bg:"+p.ID, "rect", x+16, y, colW-16, 36, 15, fmt.Sprintf(tr("knowledge map · %d links ↓"), len(p.Links)), brainPurple, "#f8f0fc")
			y += 50
		}
		archived := 0
		for _, bb := range p.Boards {
			if bb.Archived {
				archived++
				continue
			}
			first := len(s.els)
			color, fill, info, infoColor := brainPurple, "#f6f4ff", "", brainInk
			switch {
			case bb.Map == nil:
				color, fill, info, infoColor = brainGray, "#f1f3f5", tr("not mapped"), brainGray
			case bb.Stale:
				color, fill, info = "#b56a1a", "#fff4e6", tr("(old) ")+bb.Map.Summary
			case bb.Map.Confirmed:
				color, fill, info = brainTeal, "#e9f8f4", bb.Map.Summary
			default:
				info = bb.Map.Summary
			}
			card := s.box("bb:"+bb.ID, "rect", x+16, y, colW-16, 46, 17, bb.Title, color, fill)
			if bb.Map == nil {
				card["strokeStyle"] = "dashed"
			}
			cards[bb.ID] = [2]float64{x + 16, y + 23}
			y += 54
			y += s.text(x+20, y, 13, infoColor, wrapWords(info, 42)) + 4
			if bb.Map != nil && len(bb.Map.Concepts) > 0 {
				y += s.text(x+20, y, 12, brainPurple, wrapWords("#"+strings.Join(bb.Map.Concepts, "  #"), 44))
			}
			if bb.Faded { // not looked at for a long time
				for _, e := range s.els[first:] {
					e["opacity"] = 0.45
				}
			}
			y += 20
		}
		if archived > 0 {
			y += s.text(x+20, y, 13, brainGray, fmt.Sprintf(tr("%d boards archived"), archived)) + 10
		}
		maxY = max(maxY, y)
		x += colW + gap
	}
	skills := slices.DeleteFunc(slices.Clone(v.Skills), func(k SkillView) bool { return k.Confirmed == nil })
	if len(skills) > 0 {
		y := top
		s.text(x, y+10, 22, "#2f9e44", tr("My skills"))
		y += 56
		for _, k := range skills {
			y += s.text(x, y, 15, "#2f9e44", wrapWords(k.Name, 38)) + 4
			y += s.text(x, y, 13, "#495057", wrapWords(strings.Join(k.Steps, " · "), 42)) + 16
		}
		maxY = max(maxY, y)
		x += colW + gap
	}
	if len(v.Notes) > 0 {
		y := top
		s.text(x, y+10, 22, brainPurple, tr("What I learned"))
		y += 56
		for _, n := range v.Notes {
			y += s.add(Element{"type": "comment", "x": x, "y": y, "text": wrapWords(n.Text, 36), "fontSize": 14.0, "author": "claude"}) + 14
		}
		maxY = max(maxY, y)
	}

	// concepts on more than one board: links between projects
	shared := slices.DeleteFunc(v.Concepts, func(c BrainConcept) bool { return len(c.Boards) < 2 })
	if shared = shared[:min(len(shared), 14)]; len(shared) > 0 {
		y := maxY + 60
		maxY = y + 106
		s.text(0, y, 22, brainPurple, tr("Connected concepts"))
		var lines []Element
		for i, c := range shared {
			cx, cy := float64(i)*190, y+50
			s.box("", "ellipse", cx, cy, 170, 56, 15, c.Name, brainPurple, "#f8f0fc")
			for _, id := range c.Boards {
				if t, ok := cards[id]; ok {
					dx, dy := t[0]-cx-85, t[1]-cy
					lines = append(lines, Element{"id": fmt.Sprintf("bz:l%d", len(lines)), "type": "line", "x": cx + 85, "y": cy,
						"points": []any{[]any{0.0, 0.0}, []any{dx - 30, dy / 2}, []any{dx, dy}}, "stroke": brainPurple, "strokeWidth": 1.5,
						"strokeStyle": "dashed", "opacity": 0.55, "roughness": 0.5, "curve": true, "seed": 7.0})
				}
			}
		}
		s.els = append(lines, s.els...) // keep the lines of the links behind the cards
	}

	for _, p := range v.Projects {
		graph := graphs[p.ID]
		if len(graph) == 0 {
			continue
		}
		own, y := "bk:"+p.ID+":", maxY+80
		s.add(Element{"id": own + "title", "type": "text", "x": 0.0, "y": y, "text": tr("Knowledge map: ") + p.Title, "fontSize": 26.0, "stroke": brainPurple})
		s.add(Element{"id": own + "hint", "type": "text", "x": 0.0, "y": y + 40, "fontSize": 14.0, "stroke": brainGray,
			"text": tr("blue arrow: you drew it · green: you confirmed it · dashed: Claude's reading · purple: on several boards · click: where it was drawn")})
		box := elemBounds(graph[0])
		for _, e := range graph {
			b := elemBounds(e)
			box = [4]float64{min(box[0], b[0]), min(box[1], b[1]), max(box[2], b[2]), max(box[3], b[3])}
		}
		for _, e := range graph {
			e["id"], e["x"], e["y"] = own+str(e, "id"), num(e, "x", 0)-box[0], num(e, "y", 0)+y+80-box[1]
			delete(e, "from")
			delete(e, "to")
			s.els = append(s.els, e)
		}
		maxY = y + 80 + box[3] - box[1]
	}
	return s.els
}
