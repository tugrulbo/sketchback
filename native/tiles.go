package main

// tiles.go: the board as square pictures, drawn in the background. Panning moves them; while zooming the ready ones are
// stretched and sharp ones replace them a moment later. An edit draws only the squares it touches again; the window waits a
// moment for those, so that a dragged shape stays under the mouse. Only what is on screen is kept.

import (
	"image"
	"image/color"
	"math"
	"runtime"
	"sync"
	"time"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
)

const (
	settle  = 80 * time.Millisecond // after the last zoom step: draw sharp
	patient = 9 * time.Millisecond  // for squares that changed: about one frame
)

type tile struct {
	img   paint.ImageOp
	busy  bool // a worker has it
	ready bool // there is a picture, maybe an old one
	stale bool // an edit touched it
	empty bool
}

// layer is the board at one zoom.
type layer struct {
	s     *scene
	z     float64
	scale float64
	size  int // of a tile: twelve gaps between dots, so that every empty tile looks the same
	blank paint.ImageOp
	tiles map[image.Point]*tile
	watch []*tile // on screen, with a picture that is being replaced
}

type job struct {
	l  *layer
	at image.Point
	t  *tile
}

type tiles struct {
	mu       sync.Mutex
	wait     *sync.Cond
	done     *sync.Cond
	jobs     []job
	cur, old *layer
	wake     func()
	zoomed   time.Time
	lastZ    float64
}

func newTiles(wake func()) *tiles {
	t := &tiles{wake: wake}
	t.wait, t.done = sync.NewCond(&t.mu), sync.NewCond(&t.mu)
	for range max(1, min(4, runtime.NumCPU()/2)) {
		go t.work()
	}
	return t
}

func (t *tiles) work() {
	for {
		t.mu.Lock()
		for len(t.jobs) == 0 {
			t.wait.Wait()
		}
		j := t.jobs[0]
		t.jobs = t.jobs[1:]
		j.t.busy, j.t.stale = true, false
		s := j.l.s
		t.mu.Unlock()

		img := image.NewRGBA(image.Rect(0, 0, j.l.size, j.l.size))
		ox, oy := -float64(j.at.X*j.l.size), -float64(j.at.Y*j.l.size)
		s.background(img, j.l.scale, 0, 0)
		any := s.draw(img, j.l.z, ox, oy)

		t.mu.Lock()
		j.t.ready, j.t.busy, j.t.empty = true, false, !any
		if any {
			j.t.img = paint.NewImageOp(img)
		}
		last := len(t.jobs) == 0 || j.t.stale
		t.done.Broadcast()
		t.mu.Unlock()
		if last {
			t.wake()
		}
	}
}

// layout draws the board and asks for the tiles that are missing.
func (t *tiles) layout(gtx layout.Context, s *scene, v view, scale float64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if v.z != t.lastZ {
		t.lastZ, t.zoomed = v.z, gtx.Now
	}
	if c := t.cur; c != nil && c.scale == scale && c.s != s && c.s.board == s.board && c.s.clean == s.clean {
		c.edit(s)
	}
	if c := t.cur; c == nil || c.s != s || c.scale != scale {
		t.next(s, v.z, scale)
	} else if c.z != v.z {
		if k := v.z / c.z; k < 0.6 || k > 1.6 || gtx.Now.Sub(t.zoomed) >= settle {
			t.next(s, v.z, scale)
		} else {
			gtx.Execute(op.InvalidateCmd{At: t.zoomed.Add(settle)})
		}
	}
	size := gtx.Constraints.Max
	paint.Fill(gtx.Ops, color.NRGBA{255, 255, 255, 255})
	if t.old != nil {
		t.old.paint(gtx.Ops, v, size, false)
	}
	missing, done := t.cur.paint(new(op.Ops), v, size, true)
	if done {
		t.old = nil
	}
	t.jobs = append(t.jobs[:0:0], missing...)
	if len(missing) > 0 {
		t.wait.Broadcast()
	}
	if t.cur.changing() {
		late := false
		timer := time.AfterFunc(patient, func() {
			t.mu.Lock()
			late = true
			t.done.Broadcast()
			t.mu.Unlock()
		})
		for !late && t.cur.changing() {
			t.done.Wait()
		}
		timer.Stop()
	}
	t.cur.paint(gtx.Ops, v, size, false)
}

// changing: a picture on screen is older than the board.
func (l *layer) changing() bool {
	for _, t := range l.watch {
		if t.stale || t.busy {
			return true
		}
	}
	return false
}

// edit takes over the changed board and marks the squares that look different now.
func (l *layer) edit(s *scene) {
	areas := changedAreas(l.s, s)
	l.s = s
	n := float64(l.size)
	for at, t := range l.tiles {
		x0, y0 := float64(at.X)*n/l.z, float64(at.Y)*n/l.z
		x1, y1 := x0+n/l.z, y0+n/l.z
		for _, a := range areas {
			if a[0] < x1 && a[2] > x0 && a[1] < y1 && a[3] > y0 {
				t.stale = true
				break
			}
		}
	}
}

// changedAreas are the places of everything that is new, gone, different or at another depth.
func changedAreas(a, b *scene) (out []rect4) {
	same := func(x, y *item) bool {
		return x.id == y.id && x.x == y.x && x.y == y.y && len(x.prims) == len(y.prims) && (len(x.prims) == 0 || &x.prims[0] == &y.prims[0])
	}
	was, is := map[string]bool{}, map[string]bool{}
	for i := range a.items {
		was[a.items[i].id] = true
	}
	for i := range b.items {
		is[b.items[i].id] = true
	}
	mark := func(x *item) { out = append(out, rect4{x.x0, x.y0, x.x1, x.y1}) }
	i, k := 0, 0
	for i < len(a.items) || k < len(b.items) {
		switch {
		case i < len(a.items) && !is[a.items[i].id]:
			mark(&a.items[i])
			i++
		case k < len(b.items) && !was[b.items[k].id]:
			mark(&b.items[k])
			k++
		case i == len(a.items): // only if an id is there twice
			mark(&b.items[k])
			k++
		case k == len(b.items):
			mark(&a.items[i])
			i++
		default: // both lists hold the same ids from here on, maybe in another order
			if x, y := &a.items[i], &b.items[k]; !same(x, y) {
				mark(x)
				mark(y)
			}
			i++
			k++
		}
	}
	return out
}

func (t *tiles) next(s *scene, z, scale float64) {
	if t.cur != nil && (t.old == nil || t.cur.shown()) {
		t.old = t.cur
	}
	gap, _ := s.dots()
	n := 12 * int(math.Round(gap*scale))
	l := &layer{s: s, z: z, scale: scale, size: n, tiles: map[image.Point]*tile{}}
	if t.old != nil && t.old.size == n && t.old.scale == scale {
		l.blank = t.old.blank
	} else {
		img := image.NewRGBA(image.Rect(0, 0, n, n))
		s.background(img, scale, 0, 0)
		l.blank = paint.NewImageOp(img)
	}
	t.cur = l
}

func (l *layer) shown() bool {
	for _, t := range l.tiles {
		if t.ready {
			return true
		}
	}
	return false
}

// paint draws the ready tiles on screen. With want it also returns the missing ones and forgets those far away.
func (l *layer) paint(o *op.Ops, v view, size image.Point, want bool) (missing []job, done bool) {
	var fresh []job
	if want {
		l.watch = l.watch[:0]
	}
	done = true
	step := float64(l.size) * v.z / l.z
	first := image.Pt(int(math.Floor(-v.x/step)), int(math.Floor(-v.y/step)))
	last := image.Pt(int(math.Floor((float64(size.X)-v.x)/step)), int(math.Floor((float64(size.Y)-v.y)/step)))
	edge := func(off float64, i int) int { return int(math.Round(math.Round(off) + float64(i)*step)) }
	for y := first.Y; y <= last.Y; y++ {
		for x := first.X; x <= last.X; x++ {
			at := image.Pt(x, y)
			t := l.tiles[at]
			if t == nil && want {
				t = &tile{}
				l.tiles[at] = t
			}
			if t == nil {
				continue
			}
			if !t.ready {
				done = false
				if want && !t.busy {
					missing = append(missing, job{l, at, t})
				}
				continue
			}
			if want && (t.stale || t.busy) {
				l.watch = append(l.watch, t)
				if !t.busy {
					fresh = append(fresh, job{l, at, t})
				}
			}
			r := image.Rect(edge(v.x, x), edge(v.y, y), edge(v.x, x+1), edge(v.y, y+1))
			img := t.img
			if t.empty {
				img = l.blank
			}
			sx, sy := float32(r.Dx())/float32(l.size), float32(r.Dy())/float32(l.size)
			m := op.Affine(f32.AffineId().Scale(f32.Point{}, f32.Pt(sx, sy)).Offset(f32.Pt(float32(r.Min.X), float32(r.Min.Y)))).Push(o)
			c := clip.Rect(image.Rect(0, 0, l.size, l.size)).Push(o)
			img.Add(o)
			paint.PaintOp{}.Add(o)
			c.Pop()
			m.Pop()
		}
	}
	if want {
		for at := range l.tiles {
			if at.X < first.X-1 || at.Y < first.Y-1 || at.X > last.X+1 || at.Y > last.Y+1 {
				delete(l.tiles, at)
			}
		}
	}
	return append(fresh, missing...), done // what the user edits first
}
