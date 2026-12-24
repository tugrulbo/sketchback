package main

import (
	"fmt"
	"math"
	"slices"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
)

// bench pans and zooms over the board, or drags its largest shape, for a number of frames and prints how long they took.
type bench struct {
	left, n       int
	build, submit []time.Duration
	gaps          []time.Duration
	last          time.Time
	mode          string   // pan | zoom | both | drag
	held          *element // drag: the shape that is moved
}

func (b *bench) step(u *ui, gtx layout.Context) {
	if u.doc == nil {
		return
	}
	t := float64(b.n) / 60
	cx, cy := (float64(u.size.X)+u.side())/2, float64(u.size.Y)/2
	if b.mode == "drag" { // nothing is saved: an action is going on until the window closes
		if b.held == nil {
			for _, e := range u.doc.els {
				if e.Type == "rect" && !e.phase() && (b.held == nil || e.W*e.H > b.held.W*b.held.H) {
					b.held = e
				}
			}
			u.act = &action{kind: "move"}
		}
		if b.held != nil {
			u.doc.els = routeArrows(replaced(u.doc.els, b.held.at(b.held.X+150*math.Sin(t*2), b.held.Y+90*math.Cos(t*3))))
			u.touch()
		}
		gtx.Execute(op.InvalidateCmd{})
		return
	}
	if b.mode != "pan" {
		u.zoomAt(cx, cy, 1+0.02*math.Sin(t*1.3))
	}
	if b.mode != "zoom" {
		u.view.x += 9 * math.Cos(t*2)
		u.view.y += 7 * math.Sin(t*1.7)
	}
	gtx.Execute(op.InvalidateCmd{})
}

// add records a frame; true when the bench is over.
func (b *bench) add(build, whole time.Duration) bool {
	if b.n++; b.n <= 20 { // the first frames load the board
		b.last = time.Now()
		return false
	}
	now := time.Now()
	b.build, b.submit, b.gaps = append(b.build, build), append(b.submit, whole-build), append(b.gaps, now.Sub(b.last))
	b.last = now
	if b.left--; b.left > 0 {
		return false
	}
	report := func(name string, d []time.Duration) {
		slices.Sort(d)
		sum := time.Duration(0)
		for _, v := range d {
			sum += v
		}
		ms := func(v time.Duration) float64 { return float64(v.Microseconds()) / 1000 }
		fmt.Printf("%-8s mean %.2f ms · median %.2f · 95%% %.2f · longest %.2f\n", name, ms(sum)/float64(len(d)), ms(d[len(d)/2]), ms(d[len(d)*95/100]), ms(d[len(d)-1]))
	}
	report("prepare", b.build)
	report("draw", b.submit)
	report("frame", b.gaps)
	return true
}
