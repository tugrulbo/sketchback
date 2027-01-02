package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// approvals is a window with three maps that wait: two in the open project (b is open), one in the other.
func approvals(t *testing.T) *testWindow {
	w := brainWindow(t, box("a", 0, 300, 100, 50))
	board := func(id, title, mapped string, more ...any) obj {
		return obj{"id": id, "title": title, "count": 2, "approvable": true, "map": obj{"summary": title + " özeti", "mapped": mapped,
			"decisions": append([]any{title + " kararı"}, more...), "open": []any{title + " sorusu"},
			"links": []any{obj{"from": title, "verb": "besler", "to": "Satış"}}}}
	}
	boards := map[string]obj{
		"b": board("b", "Tahta", "2026-12-20T10:00:00+03:00"),
		"c": board("c", "Öteki", "2026-12-21T10:00:00.5+03:00"), // mapped last: comes first
		"d": board("d", "Depo", "2026-12-19T10:00:00+03:00"),
	}
	w.f.Lock()
	w.f.brain = obj{"tuning": obj{}, "badges": obj{"review": obj{"show": true, "count": 3}}, "rules": []any{}, "glossary": []any{},
		"projects": []any{obj{"id": "p", "title": "Proje", "boards": []any{boards["b"], boards["c"]}, "facts": []any{}},
			obj{"id": "p2", "title": "Diğer", "boards": []any{boards["d"]}, "facts": []any{}}}}
	for id, b := range boards {
		w.f.extra["POST /api/boards/"+id+"/map/confirm"] = func() (int, any) {
			b["approvable"], b["map"].(obj)["confirmed"] = false, true
			return 200, obj{"confirmed": "2027-01-02T09:00:00.1234567+03:00"}
		}
		w.f.extra["POST /api/boards/"+id+"/map/unconfirm"] = func() (int, any) {
			b["approvable"], b["map"].(obj)["confirmed"] = true, false
			return 204, nil
		}
	}
	w.f.Unlock()
	w.u.loadBrain()
	w.settle()
	w.push("side:review")
	return w
}

// at tells which map the card shows.
func (w *testWindow) approves(id string) {
	w.Helper()
	w.soon("the map of "+id, func() bool { return !w.u.cardBusy })
	w.settle()
	if !w.has("approve:yes:" + id) {
		w.Fatalf("the card does not show the map of %q", id)
	}
}

func TestApproveMapsOneByOne(t *testing.T) {
	w := approvals(t)
	w.approves("c")
	w.push("approve:yes:c")
	w.sent(`/api/boards/c/map/confirm {"mapped":"2026-12-21T10:00:00.5+03:00"}`)
	w.approves("b")
	w.push("approve:undo")
	w.sent(`/api/boards/c/map/unconfirm {"confirmed":"2027-01-02T09:00:00.1234567+03:00","mapped":"2026-12-21T10:00:00.5+03:00"}`)
	w.approves("c")
	if w.has("approve:undo") {
		t.Error("the same approval can be taken back twice")
	}
	w.push("approve:yes:c")
	w.approves("b")
	w.push("approve:yes:b")
	w.soon("the last map", func() bool { return !w.u.cardBusy && len(w.u.know.Projects[0].approvals()) == 0 })
	w.settle()
	if w.has("approve:yes:b") || !w.has("approve:undo") {
		t.Error("after the last map only taking back is left")
	}
	w.push("review:p2") // the other project
	w.approves("d")
}

func TestLaterPutsTheMapAtTheEnd(t *testing.T) {
	w := approvals(t)
	w.push("approve:later:c")
	w.approves("b")
	w.push("approve:later:b")
	if w.has("approve:yes:b") || w.has("approve:yes:c") {
		t.Fatal("a map put off is shown again at once")
	}
	w.push("approve:again")
	w.approves("c")
	w.push("approve:later:c")
	w.push("side:review") // closes the card
	w.push("side:review")
	w.approves("c")
	if strings.Contains(w.f.said(), "/map/") {
		t.Errorf("putting off is no answer: %s", w.f.said())
	}
}

func TestLookAtTheBoardOrCorrectIt(t *testing.T) {
	w := approvals(t)
	w.push("approve:look:c")
	w.u.round()
	w.soon("the board", func() bool { return w.u.doc.id == "c" })
	w.approves("c") // the row stays where it was
	w.push("approve:later:c")
	w.push("approve:fix:b")
	w.u.round()
	w.soon("the board", func() bool { return w.u.doc.id == "b" && w.u.mapOpen })
	w.settle()
	if w.u.card != "" || !w.has("map:close") {
		t.Error("Correct must lead to the map card of the board")
	}
	w.push("map:close")
	w.push("side:review")
	w.push("approve:later:c")
	w.push("approve:fix:b") // the board is open already
	if !w.u.mapOpen || w.u.card != "" {
		t.Error("Correct does nothing on the open board")
	}
}

// The map changed while the card was open, or the program is away: the card says so and nothing is taken as approved.
func TestApprovalRefused(t *testing.T) {
	w := approvals(t)
	w.f.Lock()
	ok := w.f.extra["POST /api/boards/c/map/confirm"]
	w.f.extra["POST /api/boards/c/map/confirm"] = func() (int, any) { return 503, obj{"error": "kapalı"} }
	w.f.Unlock()
	w.push("approve:yes:c")
	w.soon("the error", func() bool { return !w.u.cardBusy && w.u.cardError != "" })
	w.approves("c")
	if w.has("approve:undo") {
		t.Error("an approval that failed can be taken back")
	}
	w.f.Lock()
	w.f.extra["POST /api/boards/c/map/confirm"] = func() (int, any) {
		ok.(func() (int, any))() // the brain no longer offers this map
		return 409, obj{"error": "değişti"}
	}
	w.f.Unlock()
	w.push("approve:yes:c")
	w.soon("the next map", func() bool {
		return !w.u.cardBusy && w.u.cardError == "değişti" && len(w.u.know.Projects[0].approvals()) == 1
	})
	w.approves("b")
}

func TestDrawingTakesTheMapOutOfTheRow(t *testing.T) {
	w := approvals(t)
	w.push("approve:later:c")
	w.approves("b")
	w.u.mu.Lock()
	w.u.drew()
	w.u.mu.Unlock()
	w.settle()
	if w.has("approve:yes:b") {
		t.Error("a map older than the drawing can be approved")
	}
}

// After a long map the next one is shown from its beginning.
func TestNextMapStartsAtItsTop(t *testing.T) {
	w := approvals(t)
	w.f.Lock()
	for _, b := range w.f.brain.(obj)["projects"].([]any)[0].(obj)["boards"].([]any) {
		var many []any
		for i := range 40 {
			many = append(many, fmt.Sprint("karar ", i))
		}
		b.(obj)["map"].(obj)["decisions"] = many
	}
	w.f.Unlock()
	w.u.loadBrain()
	w.settle()
	l := w.u.listOf("card:review")
	l.Position.Offset = 1 << 20
	w.push("approve:yes:c")
	w.soon("the next map", func() bool { return !w.u.cardBusy && len(w.u.know.Projects[0].approvals()) == 1 })
	w.settle()
	if !w.has("approve:look:b") || l.Position.Offset > w.u.row.top {
		t.Errorf("the next map starts at %d, the card shows from %d", w.u.row.top, l.Position.Offset)
	}
}

// NATIVE_SHOTS=<folder> go test -run LookApproval; NATIVE_LANG=tr in Turkish
func TestLookApproval(t *testing.T) {
	dir := os.Getenv("NATIVE_SHOTS")
	if dir == "" {
		t.Skip("NATIVE_SHOTS is not set")
	}
	w := approvals(t)
	shoot := w.camera(dir)
	shoot("approval-first")
	w.push("approve:yes:c")
	w.approves("b")
	shoot("approval-next")
	w.push("approve:later:b")
	shoot("approval-later")
}
