package main

// The first start: somebody without a project finds a small example instead of an empty board: a hand-drawn order flow with a
// note, a suggestion of Claude in pencil and a walkthrough. Deciding on the suggestion needs no Claude. The window shows its
// "Start here" card on this board (native/start.go); "Open my own board" puts the example into the archive.
// Nothing is learned from it: reactions are not signals (signals.go) and its map leaves the brain with the archive (review.go).

import "log"

const exampleBoard = "sketchback-first-steps" // the same id in native/start.go

func startExample(store *Store) {
	if len(store.Projects()) > 0 {
		return
	}
	p, err := store.CreateProject("first-project", tr("First project"))
	if err == nil {
		_, err = store.Create(p.ID, exampleBoard, tr("First steps"))
	}
	if err == nil {
		_, _, err = store.Apply(exampleBoard, exampleDrawing(), "", "user")
	}
	if err == nil {
		_, err = store.Draw(exampleBoard, exampleSuggestion())
	}
	if err == nil {
		err = store.SetTour(exampleBoard, exampleTour())
	}
	if err != nil {
		log.Printf("the example board: %v", err)
	}
}

func exampleBox(id string, x, y float64, label, stroke, fill string) Element {
	return Element{"id": id, "type": "rect", "x": x, "y": y, "w": 170.0, "h": 80.0, "label": label, "stroke": stroke, "fill": fill, "fillStyle": "solid", "round": true}
}

func exampleArrow(id, from, to string, x, y, dx, dy float64, label string) Element {
	return Element{"id": id, "type": "arrow", "x": x, "y": y, "points": []any{[]any{0.0, 0.0}, []any{dx, dy}}, "from": from, "to": to, "label": label}
}

func putOps(els ...Element) (ops []Op) {
	for _, e := range els {
		ops = append(ops, Op{"op": "put", "element": e})
	}
	return ops
}

func exampleDrawing() []Op {
	return putOps(
		exampleBox("cart", 80, 240, tr("Cart"), "#1e1e1e", "transparent"),
		exampleBox("payment", 400, 240, tr("Payment"), "#1e1e1e", "transparent"),
		exampleBox("shipping", 720, 240, tr("Shipping"), "#1e1e1e", "transparent"),
		exampleArrow("checkout", "cart", "payment", 250, 280, 150, 0, tr("checkout")),
		exampleArrow("paid", "payment", "shipping", 570, 280, 150, 0, tr("paid")),
		Element{"id": "note", "type": "comment", "x": 400.0, "y": 90.0, "text": tr("Two people buy the last lamp.\nWho gets it?")})
}

func exampleSuggestion() []Op {
	stock := exampleBox("stock", 400, 440, tr("Stock"), "#2f9e44", "#b2f2bb")
	stock["shape"], stock["h"] = "cylinder", 100.0
	delete(stock, "round")
	return putOps(stock,
		exampleArrow("reserves", "payment", "stock", 485, 320, 0, 120, tr("reserves")),
		exampleBox("another", 720, 450, tr("Offer another\ncolour"), "#e8590c", "#ffd8a8"),
		exampleArrow("none-left", "stock", "another", 570, 490, 150, 0, tr("none left")))
}

func exampleTour() *Tour {
	return &Tour{Title: tr("First steps"), Steps: []TourStep{
		{Text: tr("This is an example. Somebody drew three boxes and left a note with a question. Try everything here, nothing can break.")},
		{Text: tr("Claude answers by drawing. Its suggestions are pale, in dashed purple frames: accept them or throw them away.")},
		{Elements: []string{"cart", "payment", "shipping"}, Text: tr("Press Map and Claude reads the board. It writes what it understood, and you correct it. That is how the brain grows.")},
		{Text: tr("Then open your own board and draw your idea. Rough lines are fine: hold the pen still at the end and the line becomes a shape.")}}}
}
