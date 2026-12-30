package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The panel shows what is used often; the rest is one press away.
func TestPanelIsShort(t *testing.T) {
	w := window(t, box("a", 300, 400, 100, 60))
	w.click(350, 430, 0)
	often := []string{"style:stroke:Line colour:#e03131", "style:fill:Fill:#a5d8ff", "style:fontSize:Text size:24", "act:ask", "act:duplicate", "act:delete"}
	rare := []string{"style:shape:Shape:cylinder", "style:shape:Screen and chart:phone", "style:strokeStyle:Line style:dashed", "style:round:Edges:true", "act:front", "act:back"}
	check := func(when string, open bool) {
		t.Helper()
		for _, id := range often {
			if !w.has(id) {
				t.Errorf("%s: no %q", when, id)
			}
		}
		for _, id := range rare {
			if w.has(id) != open {
				t.Errorf("%s: %q shown is %v", when, id, !open)
			}
		}
	}
	check("closed", false)
	w.push("style:more")
	check("open", true)
	w.push("style:shape:Shape:cylinder")
	if s := w.u.doc.find("a").Shape; s != "cylinder" {
		t.Errorf("shape %q", s)
	}
	w.push("style:more")
	check("closed again", false)
}

// Where nothing much is left out there is nothing to open.
func TestPanelOfPenAndText(t *testing.T) {
	w := window(t)
	w.key("P", 0)
	if !w.has("style:strokeWidth:Thickness:4") || w.has("style:more") {
		t.Error("the pen: its thickness belongs to the short panel, nothing else is left")
	}
	w.key("T", 0)
	if !w.has("style:fontSize:Text size:24") || w.has("style:more") {
		t.Error("the text has nothing more to show")
	}
	w.key("A", 0)
	if w.has("style:head:Head:arrow") || !w.has("style:more") {
		t.Error("the heads of an arrow are under More")
	}
}

func TestPanelStaysOpen(t *testing.T) {
	w := window(t, box("a", 300, 400, 100, 60))
	w.u.look.file = filepath.Join(t.TempDir(), "window.json")
	w.click(350, 430, 0)
	w.push("style:more")
	w.soon("the choice is kept", func() bool {
		var l look
		b, _ := os.ReadFile(w.u.look.file)
		return json.Unmarshal(b, &l) == nil && l.MoreStyle
	})
	time.Sleep(20 * time.Millisecond) // the file is closed before the folder goes
}
