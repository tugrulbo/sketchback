package main

// Placing Claude's notes so the board stays readable: a note about a part sits next to that part (first free
// spot right, below, left, above; never on top of something) and remembers it in "target", so the browser
// draws a thin leader line to it. A general note (no target, no position) goes to one column on the right of
// the board, under the other general notes.

const (
	noteGap     = 24  // space between a note and what it is about
	noteColumn  = 120 // general notes column: this far right of the drawing
	noteTries   = 12  // how far a candidate spot slides before giving up
	noteSlide   = 40  // step of each slide
	noteFallbkY = 0   // general notes start at the top of the drawing
)

// placeNote returns where a note with this text should go. els: the board (pencil included).
func placeNote(els []Element, target, text string) (x, y float64, err error) {
	w, h := noteSize(text)
	var boxes [][4]float64
	for _, e := range els {
		if t := str(e, "type"); t == "arrow" || t == "line" || str(e, "id") == target {
			continue
		}
		boxes = append(boxes, elemBounds(e))
	}
	free := func(x, y float64) bool {
		b := [4]float64{x - 8, y - 8, x + w + 8, y + h + 8}
		for _, o := range boxes {
			if b[0] < o[2] && b[2] > o[0] && b[1] < o[3] && b[3] > o[1] {
				return false
			}
		}
		return true
	}
	if target != "" {
		j := indexOf(els, target)
		if j < 0 {
			return 0, 0, errNoTarget(target)
		}
		t := elemBounds(els[j])
		// each side: a start point and the direction it slides in when taken
		sides := [][4]float64{
			{t[2] + noteGap, t[1], 0, 1},           // right, sliding down
			{t[0], t[3] + noteGap, 1, 0},           // below, sliding right
			{t[0] - noteGap - w, t[1], 0, 1},       // left, sliding down
			{t[0], t[1] - noteGap - h, 1, 0},       // above, sliding right
			{t[2] + noteGap, t[1], 1, 0},           // right, sliding further right
			{t[2] + noteGap, t[3] + noteGap, 1, 1}, // below right, diagonal
		}
		for i := 0; i < noteTries; i++ {
			for _, s := range sides {
				if px, py := s[0]+s[2]*float64(i)*noteSlide, s[1]+s[3]*float64(i)*noteSlide; free(px, py) {
					return px, py, nil
				}
			}
		}
		return t[2] + noteGap, t[1], nil // crowded everywhere: right of it, as before
	}
	if len(boxes) == 0 {
		return 0, 0, nil
	}
	all := boxes[0]
	for _, b := range boxes[1:] {
		all = [4]float64{min(all[0], b[0]), min(all[1], b[1]), max(all[2], b[2]), max(all[3], b[3])}
	}
	// the column starts right of everything except the general notes already in it
	col := all[2] + noteColumn
	for _, e := range els {
		if str(e, "type") == "comment" && str(e, "target") == "" && str(e, "author") == "claude" {
			if b := elemBounds(e); b[0] >= all[0] && b[0] < col {
				col = min(col, b[0])
			}
		}
	}
	for py := all[1] + noteFallbkY; py < all[1]+200*noteSlide; py += noteSlide / 2 {
		if free(col, py) {
			return col, py, nil
		}
	}
	return col, all[3] + noteGap, nil
}

// noteSize is the size the browser gives a comment with this text (geometry.go shapeOf).
func noteSize(text string) (float64, float64) {
	s, _ := shapeOf(Element{"type": "comment", "text": text})
	return s.w, s.h
}

type errNoTarget string

func (e errNoTarget) Error() string { return "\"" + string(e) + "\" is not the id of any element" }
