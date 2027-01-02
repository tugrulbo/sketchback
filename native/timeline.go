package main

// timeline.go: what happened to the board and the project, from now back: Claude's steps, the user's edits and wishes,
// commits. A moment shows the board as it was then, and what was written or answered.

import (
	"fmt"
	"image"
	"slices"
	"strconv"
	"time"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

type moment struct {
	Time   time.Time `json:"t"`
	Kind   string    `json:"kind"` // claude | read | ask | user | commit
	Title  string    `json:"title"`
	Detail string    `json:"detail"`
	File   string    `json:"file"`
	State  string    `json:"state"` // ok | fail | wait | run | denied
	Step   int       `json:"step"`
	Perm   string    `json:"perm"`
	Rev    string    `json:"rev"`
	IDs    []string  `json:"ids"`
	Helper string    `json:"helper"` // box of the part a helper did
	At     string    `json:"at"`
}

func (m *moment) key() string { return fmt.Sprint(m.Kind, m.At, m.Step, m.Rev) }

// timeRow is a moment, or the name of a day (moment -1), or now (-2).
type timeRow struct {
	moment int
	day    string
}

func dayName(t, now time.Time) string {
	t, now = t.Local(), now.Local()
	same := func(a, b time.Time) bool { return a.YearDay() == b.YearDay() && a.Year() == b.Year() }
	switch {
	case same(t, now):
		return tr("Today")
	case same(t, now.AddDate(0, 0, -1)):
		return tr("Yesterday")
	}
	return fmt.Sprint(t.Day(), " ", monthName(t.Month()))
}

func (u *ui) loadTime() {
	a := u.area
	if a == nil {
		return
	}
	var v struct{ Events []moment }
	u.fetch(a, "/timeline", &v, func(err error) {
		if err != nil {
			return // what is there stays
		}
		was := ""
		if a.picked >= 0 {
			was = a.events[a.picked].key()
		}
		a.events = v.Events
		if a.picked >= 0 {
			if a.picked = slices.IndexFunc(a.events, func(m moment) bool { return m.key() == was }); a.picked < 0 {
				a.past, a.pastAt = nil, ""
			}
		}
		u.listTime(a)
	})
}

// listTime picks the rows that are shown, newest first.
func (u *ui) listTime(a *workspace) {
	a.rows = append(a.rows[:0], timeRow{moment: -2})
	last := ""
	for i := len(a.events) - 1; i >= 0; i-- {
		m := &a.events[i]
		kind := m.Kind
		if kind == "ask" {
			kind = "user"
		}
		if a.part != "" && m.Helper != a.part || a.part == "" && u.look.hidden[kind] {
			continue
		}
		if d := dayName(m.Time, time.Now()); d != last {
			a.rows = append(a.rows, timeRow{-1, d})
			last = d
		}
		a.rows = append(a.rows, timeRow{moment: i})
	}
}

// pick goes to a moment.
func (u *ui) pick(i int) {
	a := u.area
	if i < 0 || i >= len(a.events) {
		return
	}
	u.endAction()
	u.finishTyping()
	a.picked, u.again = i, true
	m := &a.events[i]
	if k := slices.IndexFunc(a.rows, func(r timeRow) bool { return r.moment == i }); k >= 0 {
		p := &u.listOf("time:" + a.board).Position
		if k < p.First || k >= p.First+p.Count-1 {
			*p = layout.Position{First: max(0, k-3)}
		}
	}
	u.reveal(m.IDs)
	if !u.mapOn() {
		u.showPast(m)
	}
	switch {
	case m.Perm != "":
		u.openChat(true) // the card is there; the keys stay with the timeline
		u.focusChat = false
		u.chatList.Position.BeforeEnd = false
		return
	case m.Step > 0 && m.Kind != "ask":
		title := "⏱ " + clock(m.Time)
		if m.File != "" {
			title += " " + baseName(m.File)
		}
		u.loadTab(u.addTab(&tab{key: "s:" + strconv.Itoa(m.Step), title: title, kind: 's', step: m.Step}))
	case m.Rev != "":
		u.openDiff(m.Rev)
	}
	if c := a.code; u.mapOn() && m.File != "" && c.spots[m.File] != nil {
		c.choose(m.File)
	}
}

func (u *ui) unpick() {
	if a := u.area; a != nil {
		a.picked, a.past, a.pastAt = -1, nil, ""
		u.touch()
	}
}

// showPast fetches the board as it was at that moment.
func (u *ui) showPast(m *moment) {
	a, at, ids := u.area, m.At, m.IDs
	if at == "" || a.pastAt == at {
		return
	}
	a.pastAt = at
	root := u.doc.root
	go func() {
		var v struct {
			Elements []*element
			Exact    bool
		}
		if err := u.c.get(boardPath(a.board, "/at"+query("t", at)), &v); err != nil {
			u.mu.Lock()
			defer u.mu.Unlock()
			if a.pastAt == at {
				a.pastAt = ""
				u.say(tr("The earlier state of the board could not be read: ") + err.Error())
			}
			return
		}
		s := u.boardScene(&board{ID: a.board, Root: root, Rev: -2, Elements: v.Elements})
		u.mu.Lock()
		defer u.mu.Unlock()
		if a.pastAt != at {
			return
		}
		a.past, a.pastIDs, a.note = s, ids, tr("the board as it was then · read only")
		if !v.Exact {
			a.note = tr("the board as it was then (roughly: some later changes were not recorded) · read only")
		}
		u.refresh()
	}()
}

// pastMarks frames what changed at that moment.
func (u *ui) pastMarks(gtx layout.Context) {
	a := u.area
	for _, it := range a.past.items {
		if slices.Contains(a.pastIDs, it.id) {
			const slack = 24 - 4 // of itemOf
			u.dashedFrame(gtx, u.onScreen(rect4{it.x0 + slack, it.y0 + slack, it.x1 - slack, it.y1 - slack}), "#2f81f7")
		}
	}
}

// areaKey takes the keys that belong to the project area; true: the board must not get this one.
func (u *ui) areaKey(ev key.Event) bool {
	a := u.area
	switch ev.Name {
	case key.NameEscape:
		if u.mapOn() && a.code.back() {
			return true
		}
		if a.picked >= 0 {
			u.unpick()
			return true
		}
	case key.NameUpArrow, key.NameDownArrow: // up: newer
		if a.picked < 0 {
			break
		}
		k := slices.IndexFunc(a.rows, func(r timeRow) bool { return r.moment == a.picked })
		dir := 1
		if ev.Name == key.NameUpArrow {
			dir = -1
		}
		for k += dir; k >= 0 && k < len(a.rows); k += dir {
			if a.rows[k].moment >= 0 {
				u.pick(a.rows[k].moment)
				break
			}
		}
		return true
	case "0", "=", "+", "-":
		return !ev.Modifiers.Contain(key.ModShortcut) && u.boardHidden()
	case "1", "!":
		return !ev.Modifiers.Contain(key.ModShift) && u.boardHidden()
	}
	return u.boardHidden()
}

// ---------- the panel ----------

func (u *ui) timeline(gtx layout.Context) {
	a := u.area
	w, y := int(u.timeWidth()), u.ceiling()
	h := u.size.Y - y
	defer op.Offset(image.Pt(u.size.X-w, y)).Push(gtx.Ops).Pop()
	defer clip.Rect{Max: image.Pt(w, h)}.Push(gtx.Ops).Pop()
	paint.Fill(gtx.Ops, hex(softBack))
	event.Op(gtx.Ops, &u.tags[15])
	pointer.CursorDefault.Add(gtx.Ops)
	defer func() { bar(gtx, 0, 0, gtx.Dp(1), h, hex(workspaceBorder)) }()
	n := gtx.Dp(26)
	fold := func(x int, s, hint string) {
		at(gtx, x, gtx.Dp(6), func() {
			if u.symbol(gtx, "time:fold", s, hint, n) {
				u.toggleTimeline()
			}
		})
	}
	if u.timelineFolded() {
		fold((w-n)/2, "⇤", tr("Open the timeline"))
		return
	}
	if part := u.helperPart(a); part != a.part {
		a.part = part
		u.listTime(a)
	}
	title := tr("TIME")
	if a.part != "" {
		title = tr("TIME · selected part")
	}
	in := gtx
	in.Constraints = layout.Constraints{Max: image.Pt(w, n)}
	at(gtx, gtx.Dp(12), gtx.Dp(9), func() { u.label(in, title, 13, font.SemiBold, workspaceInk) })
	fold(w-n-gtx.Dp(6), "⇥", tr("Fold"))

	// which kinds
	x, top := gtx.Dp(12), gtx.Dp(34)
	for _, k := range []struct{ id, text, back, edge, ink string }{{"claude", "Claude", "#ddf4ff", "#54aeff", "#0969da"}, {"user", tr("You"), "#fff8c5", "#d4a72c", "#7d4e00"},
		{"commit", "Commit", "#eaeef2", paleInk, codeInk}, {"read", tr("Reading"), softBack, paleInk, greyInk}} {
		if u.look.hidden[k.id] {
			k.back, k.edge, k.ink = "#ffffff", softLine, paleInk
		}
		m := op.Record(gtx.Ops)
		d := u.label(in, k.text, 10.5, font.Normal, k.ink)
		body := m.Stop()
		size := image.Pt(d.Size.X+gtx.Dp(14), gtx.Dp(19))
		if x > gtx.Dp(12) && x+size.X+gtx.Dp(6) > w {
			x, top = gtx.Dp(12), top+gtx.Dp(23)
		}
		at(gtx, x, top, func() {
			hit, _ := u.button(gtx, "time:"+k.id, tr("Show / hide"), size, color0, color0, func(gtx layout.Context) layout.Dimensions {
				r := image.Rectangle{Max: size}
				fill(gtx, r, 9.5, hex(k.back))
				outlined(gtx, r, 9.5, 1, hex(k.edge))
				at(gtx, gtx.Dp(7), (size.Y-d.Size.Y)/2, func() { body.Add(gtx.Ops) })
				return layout.Dimensions{Size: size}
			})
			if hit {
				u.look.hidden[k.id] = !u.look.hidden[k.id]
				u.listTime(a)
				u.again = true
			}
		})
		x += size.X + gtx.Dp(4)
	}
	top += gtx.Dp(26)
	picked := -1
	at(gtx, gtx.Dp(2), top, func() {
		gtx := gtx
		gtx.Constraints = layout.Exact(image.Pt(w-gtx.Dp(2), h-top))
		defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
		u.listOf("time:"+a.board).Layout(gtx, len(a.rows), func(gtx layout.Context, i int) layout.Dimensions {
			r := a.rows[i]
			if r.moment == -1 {
				in := gtx
				in.Constraints.Min = image.Point{}
				at(gtx, gtx.Dp(12), gtx.Dp(6), func() { u.label(in, r.day, 10.5, font.SemiBold, paleInk) })
				return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, gtx.Dp(24))}
			}
			d, hit := u.momentRow(gtx, r.moment)
			if hit {
				picked = r.moment
			}
			return d
		})
	})
	if picked >= 0 && picked == a.picked {
		u.unpick()
	} else if picked >= 0 {
		u.pick(picked)
	}
}

func (u *ui) momentRow(gtx layout.Context, i int) (layout.Dimensions, bool) {
	a, w := u.area, gtx.Constraints.Max.X
	m := &moment{Kind: "now", Title: tr("now")}
	if i >= 0 {
		m = &a.events[i]
	}
	type note struct{ text, ink string }
	var notes []note
	if m.Detail != "" {
		ink := paleInk
		switch m.State {
		case "wait":
			ink = "#bc4c00"
		case "run":
			ink = "#0969da"
		}
		notes = append(notes, note{m.Detail, ink})
	}
	if n := len(m.IDs); n > 0 {
		notes = append(notes, note{fmt.Sprintf(tr("%d elements"), n), paleInk})
	}
	dot, ink := "#9a6700", codeInk
	switch m.Kind {
	case "claude":
		dot = "#0969da"
	case "read":
		dot, ink = "#afb8c1", greyInk
	case "ask":
		dot, ink = "#d4a72c", "#7d4e00"
	case "user":
		dot = "#d4a72c"
	case "commit":
		dot = greyInk
	case "now":
		dot, ink = "#3fb950", "#1a7f37"
	}
	switch m.State {
	case "ok":
		dot = "#1a7f37"
	case "fail":
		dot, ink = "#cf222e", "#cf222e"
	case "wait":
		dot, ink = "#bc4c00", "#bc4c00"
	case "run":
		dot = "#0969da"
	case "denied":
		dot, ink = paleInk, paleInk
	}
	size := image.Pt(w, gtx.Dp(unit.Dp(27+15*len(notes))))
	draw := func(gtx layout.Context) layout.Dimensions {
		left, middle := gtx.Dp(66), gtx.Dp(54)
		bar(gtx, middle, 0, middle+gtx.Dp(2), size.Y, hex(softLine))
		in := gtx
		in.Constraints = layout.Constraints{Max: image.Pt(w-left-gtx.Dp(8), size.Y)}
		if i >= 0 {
			at(gtx, gtx.Dp(10), gtx.Dp(7), func() { u.write(in, clock(m.Time), 10.5, codeFont, paleInk, 1) })
		}
		c, r := image.Pt(middle+gtx.Dp(1), gtx.Dp(13)), gtx.Dp(5)
		disc := func(r int, c0 string) {
			fill(gtx, image.Rectangle{Min: c.Sub(image.Pt(r, r)), Max: c.Add(image.Pt(r, r))}, unit.Dp(float64(r)/u.scale), hex(c0))
		}
		switch {
		case m.Kind == "now":
			disc(r+gtx.Dp(3), "#dafbe1")
		case m.State == "wait":
			disc(r+gtx.Dp(3), "#ffd8a8")
		default:
			disc(r+gtx.Dp(2), softBack)
		}
		if m.Kind == "commit" {
			bar(gtx, c.X-r, c.Y-r, c.X+r, c.Y+r, hex(dot))
		} else {
			disc(r, dot)
		}
		if m.State == "run" {
			disc(r-gtx.Dp(2), "#ffffff")
		}
		at(gtx, left, gtx.Dp(5), func() {
			d := u.label(in, m.Title, 12, font.Normal, ink)
			if m.State == "denied" {
				bar(gtx, 0, d.Size.Y/2, d.Size.X, d.Size.Y/2+1, hex(ink))
			}
		})
		for k, n := range notes {
			at(gtx, left, gtx.Dp(unit.Dp(22+15*k)), func() { u.label(in, n.text, 10.5, font.Normal, n.ink) })
		}
		return layout.Dimensions{Size: size}
	}
	if i < 0 {
		return draw(gtx), false
	}
	back := color0
	if i == a.picked {
		back = hex("#ddf4ff")
	}
	id := "moment:" + m.key()
	hit, d := u.button(gtx, id, m.Title, size, back, hex("#eaeef2"), func(gtx layout.Context) layout.Dimensions {
		if i == a.picked {
			bar(gtx, 0, 0, gtx.Dp(3), size.Y, hex("#2f81f7"))
		}
		return draw(gtx)
	})
	return d, hit
}

// banner tells which moment is shown, and leads back.
func (u *ui) banner(gtx layout.Context) {
	a := u.area
	if a.picked < 0 || a.picked >= len(a.events) {
		return
	}
	m := &a.events[a.picked]
	s := "⏱ " + dayName(m.Time, gtx.Now) + " " + clock(m.Time) + " · " + m.Title
	if u.pastOn() {
		s += " · " + a.note
	}
	r := u.island(gtx, &u.tags[19], func(s image.Point) image.Point {
		y := u.size.Y - gtx.Dp(20)
		if !u.toolsAt.Empty() {
			y = u.toolsAt.Min.Y - gtx.Dp(8)
			if !u.pencilAt.Empty() {
				y = u.pencilAt.Min.Y - gtx.Dp(8)
			}
		}
		return image.Pt(u.middle()-s.X/2, y-s.Y)
	}, func(gtx layout.Context) layout.Dimensions {
		room := max(gtx.Dp(180), u.size.X-int(u.side()+u.right())-gtx.Dp(40))
		h := gtx.Dp(28)
		m := op.Record(gtx.Ops)
		in := gtx
		in.Constraints = layout.Constraints{Max: image.Pt(room, h)}
		hit, button := u.pills(in, []pill{{id: "time:now", text: tr("Back to now"), hint: tr("Esc · ↑ newer, ↓ older"), back: hex("#0969da")}})
		body := m.Stop()
		in.Constraints.Max.X = max(0, room-button.Size.X-gtx.Dp(20))
		x := gtx.Dp(8)
		at(gtx, x, gtx.Dp(5), func() { x += u.label(in, s, 12.5, font.Normal, "#7d4e00").Size.X + gtx.Dp(10) })
		at(gtx, x, 0, func() { body.Add(gtx.Ops) })
		if hit == 0 {
			u.unpick()
		}
		return layout.Dimensions{Size: image.Pt(x+button.Size.X, h)}
	})
	outlined(gtx, r, 10, 1, hex("#d4a72c"))
}

func baseName(p string) string {
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] == '/' {
			return p[i+1:]
		}
	}
	return p
}
