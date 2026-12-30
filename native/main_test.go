package main

import (
	"image"
	"math"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
)

// The wheel pans, Ctrl + wheel zooms around the pointer, the hand and the space key move the board, Ctrl + 0 is 100 %, Shift + 1 fits.
func TestMouseAndKeys(t *testing.T) {
	w := window(t, box("a", 0, 0, 4952, 952))
	near := func(what string, want view) {
		t.Helper()
		w.frame()
		if v := w.u.view; math.Abs(v.x-want.x) > 0.01 || math.Abs(v.y-want.y) > 0.01 || math.Abs(v.z-want.z) > 0.0001 {
			t.Errorf("%s: %+v, want %+v", what, v, want)
		}
	}
	at := f32.Pt(700, 400)
	w.u.view = view{300, 50, 1}
	w.frame()
	w.router.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: at, Scroll: f32.Pt(0, 120)})
	near("wheel", view{300, -70, 1})
	w.router.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: at, Scroll: f32.Pt(0, -120), Modifiers: key.ModCtrl})
	k := math.Exp(0.18)
	near("ctrl + wheel", view{700 - 400*k, 400 - 470*k, k})
	w.u.view = view{300, 50, 1}
	w.key("H", 0)
	w.drag(400, 400, 430, 380, 0)
	near("hand", view{330, 30, 1})
	w.key("V", 0)
	w.router.Queue(key.Event{Name: key.NameSpace, State: key.Press})
	w.frame()
	w.drag(400, 400, 370, 420, 0)
	w.router.Queue(key.Event{Name: key.NameSpace, State: key.Release})
	near("space", view{300, 50, 1})
	if len(w.u.doc.undo) > 0 {
		t.Error("moving the view moved the box")
	}
	w.u.view.z = 2
	w.key("0", key.ModCtrl)
	if w.u.view.z != 1 {
		t.Errorf("Ctrl + 0: zoom %v", w.u.view.z)
	}
	w.key("1", key.ModShift)
	z := (1700.0 - 260) / 5000
	near("Shift + 1", view{260 + 24*z, 450 + float64(w.u.ceiling())/2 - 476*z, z})
}

// Every tile on screen becomes ready, and a zoom replaces them with sharp ones after a short rest.
func TestTilesFollowTheView(t *testing.T) {
	woken := make(chan struct{}, 8)
	ts := newTiles(func() { woken <- struct{}{} })
	s := &scene{clean: true, items: []item{{prims: []prim{{kind: 'F', ops: []rop{move(0, 0), line(500, 0), line(500, 500)}, c: hex("#ff0000")}}, x1: 500, y1: 500}}}
	now := time.Now()
	settled := func(v view) *layer {
		t.Helper()
		for range 50 {
			ts.layout(layout.Context{Ops: new(op.Ops), Now: now, Constraints: layout.Exact(image.Pt(600, 600))}, s, v, 1)
			ts.mu.Lock()
			l, done := ts.cur, ts.old == nil
			for _, x := range l.tiles {
				done = done && x.ready
			}
			ts.mu.Unlock()
			if done {
				return l
			}
			select {
			case <-woken:
			case <-time.After(time.Second):
				t.Fatal("tiles never became ready")
			}
		}
		t.Fatal("tiles keep changing")
		return nil
	}
	l := settled(view{0, 0, 1})
	if l.size != 240 || len(l.tiles) != 9 || l.tiles[image.Pt(0, 0)].empty || !l.tiles[image.Pt(0, 0)].ready {
		t.Errorf("first layer: size %d, %d tiles", l.size, len(l.tiles))
	}
	if l := settled(view{0, 0, 1.1}); l.z != 1 {
		t.Errorf("while zooming the ready tiles must be stretched, not drawn again (layer at %v)", l.z)
	}
	now = now.Add(settle)
	if l := settled(view{0, 0, 1.1}); l.z != 1.1 {
		t.Errorf("after the zoom the board must be sharp: layer at %v", l.z)
	}
	// an edit draws only what it touches, and the picture is ready in the same frame
	l = settled(view{0, 0, 1.1})
	for i := range 2 {
		moved := &scene{clean: true, items: []item{{prims: s.items[0].prims, x: float64(10 * i), x0: float64(10 * i), x1: 500 + float64(10*i), y1: 500}, {id: "new", prims: s.items[0].prims, x: 1000, x0: 1000, x1: 1100, y1: 10}}}
		s = moved
		again := settled(view{0, 0, 1.1})
		if again != l {
			t.Fatal("an edit started a new layer")
		}
	}
	for at, x := range l.tiles {
		if x.stale {
			t.Errorf("tile %v is old", at)
		}
	}
}
