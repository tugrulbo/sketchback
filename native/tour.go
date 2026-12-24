package main

// tour.go: "▶ Anlat": plays what Claude wrote about the board (tell) step by step. The view glides to the
// elements of the step, the others turn pale, the words stand in a card below; a voice of Windows can read them.

import (
	"fmt"
	"image"
	"math"
	"slices"
	"time"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
)

const glideTime = 650 * time.Millisecond

type tourStep struct {
	Elements []string `json:"elements"`
	Text     string   `json:"text"`
}

type tour struct {
	Title string     `json:"title"`
	Steps []tourStep `json:"steps"`
}

// playing is a tour that runs.
type playing struct {
	t      *tour
	board  string
	at     int
	auto   bool
	next   time.Time // when the next step comes; zero: when the voice is done, or never
	only   map[string]bool
	faint  map[*element]*element
	from   view // the middle of the view on the board, and its zoom
	to     view
	start  time.Time
	moving bool
	high   int // of the card
}

func (u *ui) playTour() {
	if u.doc == nil || u.doc.tour == nil || len(u.doc.tour.Steps) == 0 {
		return
	}
	u.endAction()
	u.finishTyping()
	u.closeCard()
	u.setTool("select")
	u.choose()
	u.tourNew, u.toast = false, ""
	u.play = &playing{t: u.doc.tour, board: u.doc.id, auto: true, faint: map[*element]*element{}, high: int(130 * u.scale)}
	u.stepTour(0)
}

func (u *ui) stopTour() {
	if u.play != nil {
		u.play = nil
		u.voice.stop()
		u.touch()
	}
}

func (u *ui) stepTour(i int) {
	p := u.play
	p.at = max(0, min(len(p.t.Steps)-1, i))
	s := p.t.Steps[p.at]
	p.only = nil
	var els []*element
	for _, e := range u.doc.els {
		if slices.Contains(s.Elements, e.ID) {
			if p.only == nil {
				p.only = map[string]bool{}
			}
			p.only[e.ID] = true
		}
	}
	for _, e := range u.doc.els {
		if p.only[e.From] && p.only[e.To] { // arrows between them
			p.only[e.ID] = true
		}
		if p.only == nil || p.only[e.ID] {
			els = append(els, e)
		}
	}
	if p.only == nil {
		els = append(els, u.pale()...) // the whole board: with what Claude suggests
	}
	u.glide(els)
	u.touch()
	u.waitStep()
}

// waitStep reads the words aloud, or gives them the time to be read.
func (u *ui) waitStep() {
	p := u.play
	p.next = time.Time{}
	u.voice.stop()
	text, last := p.t.Steps[p.at].Text, p.at == len(p.t.Steps)-1
	toRead := max(3500*time.Millisecond, 1500*time.Millisecond+time.Duration(len([]rune(text)))*60*time.Millisecond)
	if u.look.ReadAloud && u.voice.ready() {
		at := p.at
		u.voice.say(text, func(spoken bool) {
			u.mu.Lock()
			defer u.mu.Unlock()
			if u.play == p && p.at == at && p.auto && !last {
				pause := 700 * time.Millisecond
				if !spoken {
					pause = toRead
				}
				p.next = time.Now().Add(pause)
				u.refresh()
			}
		})
	} else if p.auto && !last {
		p.next = u.now.Add(toRead)
	}
}

// glide moves the view so that the elements fill the place above the card.
func (u *ui) glide(els []*element) {
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, e := range els {
		b := e.bounds(u.measure)
		x0, y0, x1, y1 = math.Min(x0, b[0]), math.Min(y0, b[1]), math.Max(x1, b[2]), math.Max(y1, b[3])
	}
	if x1 < x0 {
		return
	}
	p, c := u.play, u.tourMiddle()
	left, right, top, bottom := u.tourPlace()
	z := math.Min(1.25*u.scale, math.Min((right-left)/(x1-x0+120), (bottom-top)/(y1-y0+120)))
	p.to = view{(x0 + x1) / 2, (y0 + y1) / 2, math.Max(0.1*u.scale, z)}
	p.from = view{(c[0] - u.view.x) / u.view.z, (c[1] - u.view.y) / u.view.z, u.view.z}
	p.start, p.moving = u.now, true
}

func (u *ui) tourPlace() (left, right, top, bottom float64) {
	left, right = u.side()+40*u.scale, float64(u.size.X)-u.right()-40*u.scale
	top, bottom = float64(u.ceiling())+70*u.scale, float64(u.size.Y-u.play.high)-40*u.scale
	return left, math.Max(right, left+100), top, math.Max(bottom, top+100)
}

func (u *ui) tourMiddle() pt {
	left, right, top, bottom := u.tourPlace()
	return pt{(left + right) / 2, (top + bottom) / 2}
}

// tendTour moves the view and goes on to the next step when it is time.
func (u *ui) tendTour(gtx layout.Context) {
	p := u.play
	if p == nil {
		return
	}
	if u.doc == nil || u.doc.id != p.board || u.boardHidden() {
		u.stopTour()
		return
	}
	u.now = gtx.Now
	if p.auto && !p.next.IsZero() {
		if gtx.Now.Before(p.next) {
			gtx.Execute(op.InvalidateCmd{At: p.next})
		} else {
			u.stepTour(p.at + 1)
		}
	}
	if !p.moving {
		return
	}
	k := math.Min(1, float64(gtx.Now.Sub(p.start))/float64(glideTime))
	p.moving = k < 1
	if k < 0.5 {
		k = 4 * k * k * k
	} else {
		k = 1 - math.Pow(-2*k+2, 3)/2
	}
	c := u.tourMiddle()
	z := p.from.z * math.Pow(p.to.z/p.from.z, k)
	x, y := p.from.x+(p.to.x-p.from.x)*k, p.from.y+(p.to.y-p.from.y)*k
	u.view = view{c[0] - x*z, c[1] - y*z, z}
	u.again = u.again || p.moving
}

// spot is the element as the running tour shows it.
func (u *ui) spot(e *element) *element {
	p := u.play
	if p == nil || p.only == nil || p.only[e.ID] {
		return e
	}
	f := p.faint[e]
	if f == nil {
		f = e.faded(0.15)
		p.faint[e] = f
	}
	return f
}

func (u *ui) pauseTour() {
	p := u.play
	if p.auto = !p.auto; p.auto {
		u.waitStep()
	} else {
		p.next = time.Time{}
	}
	u.again = true
}

// tourKey takes the keys of a running tour.
func (u *ui) tourKey(ev key.Event) bool {
	if u.play == nil || ev.Modifiers != 0 {
		return false
	}
	if ev.State != key.Press {
		return ev.Name == key.NameSpace
	}
	switch ev.Name {
	case key.NameRightArrow, key.NamePageDown:
		u.stepTour(u.play.at + 1)
	case key.NameLeftArrow, key.NamePageUp:
		u.stepTour(u.play.at - 1)
	case key.NameSpace:
		u.pauseTour()
	case key.NameEscape:
		u.stopTour()
	default:
		return false
	}
	return true
}

func (u *ui) tourCard(gtx layout.Context) {
	p := u.play
	if p == nil {
		return
	}
	r := u.island(gtx, &u.tags[21], func(s image.Point) image.Point {
		return image.Pt(u.middle()-s.X/2, u.size.Y-s.Y-gtx.Dp(20))
	}, func(gtx layout.Context) layout.Dimensions {
		w := max(gtx.Dp(260), min(gtx.Dp(560), u.room()))
		pad := gtx.Dp(8)
		c := &column{u: u, gtx: gtx, w: w - 2*pad, y: gtx.Dp(2)}
		o := op.Offset(image.Pt(pad, 0)).Push(gtx.Ops)
		head := tr("Claude explains")
		if p.t.Title != "" {
			head += " · " + p.t.Title
		}
		c.text(head, 11.5, font.SemiBold, "#862e9c")
		c.text(p.t.Steps[p.at].Text, 15, font.Normal, "#1e1e1e")
		n := len(p.t.Steps)
		c.item(func(gtx layout.Context) layout.Dimensions { // one dot per step
			h, x := gtx.Dp(14), 0
			for i := range n {
				on, d := gtx.Dp(6), "#d0bfe0"
				if i == p.at {
					on, d = gtx.Dp(16), "#9c36b5"
				}
				size := image.Pt(on+gtx.Dp(6), h)
				at(gtx, x, 0, func() {
					hit, _ := u.button(gtx, fmt.Sprint("tour:", i), "", size, color0, color0, func(gtx layout.Context) layout.Dimensions {
						fill(gtx, image.Rect(gtx.Dp(3), h/2-gtx.Dp(3), gtx.Dp(3)+on, h/2+gtx.Dp(3)), 3, hex(d))
						return layout.Dimensions{Size: size}
					})
					if hit {
						u.stepTour(i)
					}
				})
				x += size.X
			}
			return layout.Dimensions{Size: image.Pt(x, h)}
		})
		c.gap(4)
		pause := pill{id: "tour:pause", text: tr("❚❚ Pause"), hint: tr("Space")}
		if !p.auto {
			pause.text = tr("▶ Go on")
		}
		sound := pill{id: "tour:voice", text: tr("Read aloud"), hint: tr("With the computer's own voice"), on: u.look.ReadAloud}
		if !u.voice.ready() {
			sound.on, sound.off, sound.hint = false, true, tr("There is no English voice on this computer: Windows Settings → Time & language → Speech → Add voices → English")
		}
		switch c.pills(pill{id: "tour:back", text: "◀", hint: tr("Back (←)"), off: p.at == 0}, pill{id: "tour:count", text: fmt.Sprintf("%d / %d", p.at+1, n), plain: true, off: true},
			pill{id: "tour:next", text: "▶", hint: tr("Next (→)"), off: p.at == n-1}, pause, sound, pill{id: "tour:close", text: tr("Close"), hint: "Esc", plain: true, ink: softInk}) {
		case 0:
			u.stepTour(p.at - 1)
		case 2:
			u.stepTour(p.at + 1)
		case 3:
			u.pauseTour()
		case 4:
			u.look.ReadAloud = !u.look.ReadAloud
			u.keepLook()
			u.waitStep()
		case 5:
			u.stopTour()
		}
		o.Pop()
		return layout.Dimensions{Size: image.Pt(w, c.y+gtx.Dp(2))}
	})
	p.high = r.Dy()
}
