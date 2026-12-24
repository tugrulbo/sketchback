package main

// sheet.go: code on the screen: only the rows in sight are drawn, every letter has its cell. The same sheet is read,
// selected and copied from, and edited; differences and outputs are sheets too.

import (
	"image"
	"image/color"
	"io"
	"math"
	"strconv"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/transfer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

type sheet struct {
	script
	numbers bool // with line numbers and the change marks of a file
	edit    bool
	hash    bool         // # starts a comment
	kinds   []byte       // differences: + - @ h for each line
	added   map[int]bool // lines that git does not have yet, from 1
	gone    map[int]*goneLines
	blame   []blameRange
	owner   []int // which blame a line has, -1: none
	link    [2]int
	cut     bool

	rows    []row
	first   []int // the first row of each line
	widest  int   // cells
	rowsOf  rowsKey
	tints   map[string][]tint
	x, y    float64 // scrolled by, in pixels
	rowHigh int
	show    int     // bring this line into sight, from 1
	ceiling int     // bring exactly this line to the top, from 1
	follow  bool    // bring the caret into sight
	goal    float64 // the cell that moving up and down keeps
	pressed bool
	clicks  int
	pressAt time.Duration
	lastAt  place
	thumb   bool // tag of the scroll bar
	held    float64
	sentAt  place
	sentVer int
}

type rowsKey struct{ version, wide int }

type goneLines struct {
	Before int      `json:"before"`
	Lines  []string `json:"lines"`
	More   int      `json:"more"`
}

type blameRange struct {
	From int       `json:"from"`
	To   int       `json:"to"`
	Rev  string    `json:"rev"`
	Who  string    `json:"who"`
	Time time.Time `json:"time"`
	Text string    `json:"text"`
	Step int       `json:"step"`
}

var inks = map[byte]string{'k': "#cf222e", 's': "#0a3069", 'c': "#6e7781", 'n': "#0550ae", 'f': "#8250df"}

const (
	codeInk   = "#24292f"
	goneInk   = "#82071e"
	softLine  = "#d0d7de"
	softBack  = "#f6f8fa"
	greyInk   = "#57606a"
	paleInk   = "#8c959f"
	addedBack = "#e6ffec"
	goneBack  = "#ffebe9"
)

func newSheet(lines []string) *sheet {
	return &sheet{script: newScript(lines), tints: map[string][]tint{}, rowsOf: rowsKey{version: -1}}
}

func (s *sheet) cells(l string, u *ui) []int { return cells(l, u.p.text.mono) }

// layoutRows breaks the text for a width in cells; 0: lines are not broken.
func (s *sheet) layoutRows(u *ui, wide int) {
	k := rowsKey{s.version, wide}
	if s.rowsOf == k {
		return
	}
	s.rowsOf, s.rows, s.first, s.widest = k, s.rows[:0], s.first[:0], 0
	add := func(line int, l, extra string) {
		cs := s.cells(l, u)
		n := len([]rune(l))
		s.widest = max(s.widest, cellOf(cs, n))
		at := 0
		if wide > 0 && cellOf(cs, n) > wide {
			for _, c := range broken(l, cs, wide) {
				s.rows = append(s.rows, row{line, at, c, extra, at > 0})
				at = c
			}
		}
		s.rows = append(s.rows, row{line, at, n, extra, at > 0})
	}
	gone := func(before int) {
		g := s.gone[before]
		if g == nil || s.edit {
			return
		}
		for _, l := range g.Lines {
			add(-1, l, l)
		}
		if g.More > 0 {
			t := "… " + strconv.Itoa(g.More) + tr(" more lines deleted")
			add(-1, t, t)
		}
	}
	for i, l := range s.lines {
		gone(i + 1)
		s.first = append(s.first, len(s.rows))
		add(i, l, "")
	}
	if !s.cut {
		gone(len(s.lines) + 1)
	}
}

func (s *sheet) rowOf(p place) int {
	i := s.first[p.line]
	for i+1 < len(s.rows) && s.rows[i+1].line == p.line && p.col >= s.rows[i+1].from {
		i++
	}
	return i
}

// topLine is the line at the top, from 1.
func (s *sheet) topLine() int {
	if len(s.rows) == 0 || s.rowHigh == 0 {
		return 0
	}
	i := max(0, min(int(s.y/float64(s.rowHigh)), len(s.rows)-1))
	for i+1 < len(s.rows) && s.rows[i].line < 0 {
		i++
	}
	return max(0, s.rows[i].line) + 1
}

// above is how many rows are left in sight above a line that is shown.
const above = 3

func (r *row) indent() float64 {
	if r.more {
		return hang
	}
	return 0
}

// spot is the place nearest to a cell of a row.
func (s *sheet) spot(u *ui, i int, cell float64) place {
	i = max(0, min(i, len(s.rows)-1))
	for i+1 < len(s.rows) && s.rows[i].line < 0 { // deleted lines are not part of the text
		i, cell = i+1, 0
	}
	r := &s.rows[i]
	if r.line < 0 {
		return place{len(s.lines) - 1, s.size(len(s.lines) - 1)}
	}
	cs := s.cells(s.lines[r.line], u)
	col := colAt(cs, s.size(r.line), cell-r.indent()+float64(cellOf(cs, r.from)))
	last := r.to
	if i+1 < len(s.rows) && s.rows[i+1].line == r.line {
		last-- // the place after it belongs to the next row
	}
	return place{r.line, max(r.from, min(col, last))}
}

func (s *sheet) cellAt(u *ui, p place) (int, float64) {
	i := s.rowOf(p)
	cs := s.cells(s.lines[p.line], u)
	return i, float64(cellOf(cs, p.col)-cellOf(cs, s.rows[i].from)) + s.rows[i].indent()
}

type cellSize struct {
	w      float64
	h, asc int // height of a row, and where letters stand in it
}

// cellSize measures the fixed width font once per size.
func (u *ui) cellSize(gtx layout.Context, size unit.Sp) cellSize {
	px := gtx.Sp(size)
	c, ok := u.cellSizes[px]
	if !ok {
		const n = 200
		free := gtx
		free.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
		m := op.Record(gtx.Ops)
		d := u.write(free, strings.Repeat("0", n), size, codeFont, codeInk, 1)
		m.Stop()
		c.w, c.h = float64(d.Size.X)/n, int(math.Round(float64(px)*1.6))
		c.asc = (c.h-d.Size.Y)/2 + d.Size.Y - d.Baseline
		if u.cellSizes == nil {
			u.cellSizes = map[int]cellSize{}
		}
		u.cellSizes[px] = c
	}
	return c
}

var codeFont = font.Font{Typeface: "Consolas"}

// letters draws a part of a line; every run of one colour starts in its own cell.
func (u *ui) letters(gtx layout.Context, s *sheet, l string, from, to int, x float64, y int, size unit.Sp, c cellSize, ink string, plain bool) {
	rs, cs := []rune(l), s.cells(l, u)
	base := cellOf(cs, from)
	var tints []tint
	if !plain {
		var ok bool
		if tints, ok = s.tints[l]; !ok {
			if len(s.tints) > 3000 {
				clear(s.tints)
			}
			tints = colours(l, s.hash)
			s.tints[l] = tints
		}
	}
	wide := gtx.Constraints.Max.X
	free := gtx
	free.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
	k := 0
	for i := from; i < to; {
		for k < len(tints) && tints[k].to <= i {
			k++
		}
		end, colour := to, ink
		if k < len(tints) {
			if tints[k].from <= i {
				end, colour = min(to, tints[k].to), inks[tints[k].class]
			} else {
				end = min(to, tints[k].from)
			}
		}
		if rs[i] == ' ' || rs[i] == '\t' {
			i++
			continue
		}
		j := i + 1
		if odd := rs[i] >= 128 && !u.p.text.mono(rs[i]); !odd {
			for j < end && j < i+400 && rs[j] != '\t' && (rs[j] < 128 || u.p.text.mono(rs[j])) {
				j++
			}
		}
		left := x + float64(cellOf(cs, i)-base)*c.w
		if left > float64(wide) {
			return
		}
		if left+float64(cellOf(cs, j)-cellOf(cs, i))*c.w > 0 {
			m := op.Record(gtx.Ops)
			d := u.write(free, strings.TrimRight(string(rs[i:j]), " "), size, codeFont, colour, 1)
			body := m.Stop()
			at(gtx, int(math.Round(left)), y+c.asc-(d.Size.Y-d.Baseline), func() { body.Add(gtx.Ops) })
		}
		i = j
	}
}

func bar(gtx layout.Context, x0, y0, x1, y1 int, c color.NRGBA) {
	paint.FillShape(gtx.Ops, c, clip.Rect(image.Rect(x0, y0, x1, y1)).Op())
}

type sheetEvent struct {
	save  bool
	blame *blameRange // clicked
}

// layoutSheet draws the sheet into the given size and takes its mouse and keys.
func (u *ui) layoutSheet(gtx layout.Context, s *sheet, size image.Point) (out sheetEvent) {
	look := &u.look
	c := u.cellSize(gtx, unit.Sp(look.Font))
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, s)
	scroller := gtx.Dp(10)

	blameWide, gutter := 0, gtx.Dp(12)
	if s.numbers {
		gutter = int(math.Ceil(float64(max(3, len(strconv.Itoa(len(s.lines)))))*c.w)) + gtx.Dp(20)
		if look.Blame && !s.edit {
			blameWide = gtx.Dp(128)
			gutter += blameWide
		}
	}
	cols := 0
	if look.Wrap {
		cols = max(8, int(float64(size.X-gutter-scroller)/c.w))
	}
	s.layoutRows(u, cols)
	high := float64(c.h)
	s.rowHigh = c.h
	most := func() float64 {
		return math.Max(0, float64(len(s.rows))*high+math.Min(high*3, float64(size.Y)/2)-float64(size.Y))
	}
	clampScroll := func() {
		s.y = math.Max(0, math.Min(s.y, most()))
		s.x = math.Max(0, math.Min(s.x, float64(s.widest+2)*c.w-float64(size.X-gutter-scroller)))
		if look.Wrap {
			s.x = 0
		}
	}

	// events
	pointed := func(p image.Point) place {
		return s.spot(u, int(math.Floor((float64(p.Y)+s.y)/high)), (float64(p.X-gutter)+s.x)/c.w)
	}
	all := pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: s, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel | pointer.Scroll, ScrollX: all, ScrollY: all})
		if !ok {
			break
		}
		e, yes := ev.(pointer.Event)
		if !yes {
			continue
		}
		p := e.Position.Round()
		switch e.Kind {
		case pointer.Scroll:
			s.x, s.y = s.x+float64(e.Scroll.X), s.y+float64(e.Scroll.Y)
			if e.Modifiers.Contain(key.ModShift) && e.Scroll.X == 0 && !look.Wrap {
				s.x, s.y = s.x+float64(e.Scroll.Y), s.y-float64(e.Scroll.Y)
			}
			clampScroll()
		case pointer.Press:
			if !e.Buttons.Contain(pointer.ButtonPrimary) {
				continue
			}
			gtx.Execute(key.FocusCmd{Tag: s})
			if p.X < blameWide {
				if i := int((float64(p.Y) + s.y) / high); i < len(s.rows) && s.rows[i].line >= 0 {
					if b := s.owner[s.rows[i].line]; b >= 0 {
						out.blame = &s.blame[b]
					}
				}
				continue
			}
			at := pointed(p)
			if e.Time-s.pressAt < doubleTap && at.line == s.lastAt.line && s.clicks < 3 {
				s.clicks++
			} else {
				s.clicks = 1
			}
			s.pressAt, s.lastAt, s.pressed = e.Time, at, s.clicks == 1
			switch s.clicks {
			case 1:
				s.goTo(at, e.Modifiers.Contain(key.ModShift))
			case 2:
				a, b := s.wordAt(at)
				s.goTo(a, false)
				s.goTo(b, true)
			case 3:
				s.goTo(place{at.line, 0}, false)
				s.goTo(place{at.line, s.size(at.line)}, true)
			}
			s.goal = -1
		case pointer.Drag:
			if s.pressed {
				s.goTo(pointed(p), true)
				s.follow, s.goal = p.Y < 0 || p.Y > size.Y, -1
			}
		default:
			s.pressed = false
		}
	}
	page := max(1, size.Y/c.h-2)
	if u.sheetKeys(gtx, s, page) {
		out.save = true
	}
	s.layoutRows(u, cols)
	if s.ceiling > 0 {
		s.y, s.ceiling = float64(s.first[min(s.ceiling, len(s.first))-1])*high, 0
	}
	if s.show > 0 {
		i := s.first[max(0, min(s.show, len(s.first))-1)]
		s.y, s.show = float64(i-above)*high, 0
	}
	if s.follow {
		s.follow = false
		i, cell := s.cellAt(u, s.caret)
		top, x := float64(i)*high, cell*c.w
		s.y = math.Max(top+2*high-float64(size.Y), math.Min(s.y, top-high))
		if room := float64(size.X-gutter-scroller) - 4*c.w; !look.Wrap {
			s.x = math.Max(x-room, math.Min(s.x, x-4*c.w))
		}
	}
	clampScroll()

	// rows
	from := int(s.y / high)
	to := min(len(s.rows), int((s.y+float64(size.Y))/high)+1)
	rowY := func(i int) int { return int(math.Round(float64(i)*high - s.y)) }
	body := clip.Rect{Min: image.Pt(gutter-gtx.Dp(4), 0), Max: size}.Push(gtx.Ops)
	pointer.CursorText.Add(gtx.Ops)
	body.Pop()
	backOf := func(r *row) (string, string) {
		switch {
		case r.line < 0:
			return goneBack, goneInk
		case s.kinds != nil && r.line < len(s.kinds):
			switch s.kinds[r.line] {
			case '+':
				return addedBack, "#1a7f37"
			case '-':
				return goneBack, "#cf222e"
			case '@':
				return "#fbefff", "#8250df"
			case 'h':
				return softBack, greyInk
			}
		case s.added[r.line+1] && !s.edit:
			return addedBack, codeInk
		}
		return "", codeInk
	}
	a, b := s.span()
	picked := hex("#b6d7ff")
	for i := from; i < to; i++ {
		r, y := &s.rows[i], rowY(i)
		back, ink := backOf(r)
		if back != "" {
			bar(gtx, 0, y, size.X, y+c.h, hex(back))
		}
		l := r.extra
		if r.line >= 0 {
			l = s.lines[r.line]
		}
		left := float64(gutter) - s.x + r.indent()*c.w
		in := clip.Rect{Min: image.Pt(gutter-1, 0), Max: size}.Push(gtx.Ops)
		if r.line >= 0 && a != b && !b.before(place{r.line, r.from}) && !(place{r.line, r.to}).before(a) {
			cs := s.cells(l, u)
			x0, x1 := cellOf(cs, r.from), cellOf(cs, r.to)
			base := x0
			if a.line == r.line {
				x0 = max(x0, cellOf(cs, a.col))
			}
			if b.line == r.line {
				x1 = min(x1, cellOf(cs, b.col))
			} else if i+1 < len(s.rows) && s.rows[i+1].line != r.line {
				x1++ // the end of the line is selected too
			}
			if x1 > x0 {
				bar(gtx, int(left+float64(x0-base)*c.w), y, int(math.Ceil(left+float64(x1-base)*c.w)), y+c.h, picked)
			}
		}
		text := gtx
		text.Constraints.Max.X = size.X
		u.letters(text, s, l, r.from, r.to, left, y, unit.Sp(look.Font), c, ink, s.kinds != nil)
		in.Pop()
		if s.numbers {
			u.gutter(gtx, s, i, i == from, y, blameWide, gutter, c)
		}
	}
	if s.numbers && !s.edit {
		bar(gtx, gutter-gtx.Dp(7), 0, gutter-gtx.Dp(7)+1, size.Y, hex("#eaeef2"))
	}
	if s.edit && gtx.Focused(s) {
		i, cell := s.cellAt(u, s.caret)
		x, y := int(math.Round(float64(gutter)-s.x+cell*c.w)), rowY(i)
		if x >= gutter-1 {
			bar(gtx, x, y, x+max(1, gtx.Dp(1.5)), y+c.h, hex("#0969da"))
		}
		if s.sentVer != s.version+1 || s.sentAt != s.caret { // where letters go, for Windows
			s.sentVer, s.sentAt = s.version+1, s.caret
			n, m := s.offset(s.caret), s.offset(s.other)
			start := n - s.caret.col
			line := s.lines[s.caret.line]
			gtx.Execute(key.SnippetCmd{Tag: s, Snippet: key.Snippet{Range: key.Range{Start: start, End: start + s.size(s.caret.line)}, Text: line}})
			at := key.Caret{Pos: layout.FPt(image.Pt(x, y+c.asc)), Ascent: float32(c.asc), Descent: float32(c.h - c.asc)}
			gtx.Execute(key.SelectionCmd{Tag: s, Range: key.Range{Start: n, End: m}, Caret: at})
		}
	}
	u.scrollbar(gtx, s, size, scroller, most(), high)
	return out
}

// gutter draws who wrote a line, its number and its change mark.
func (u *ui) gutter(gtx layout.Context, s *sheet, i int, first bool, y, blameWide, wide int, c cellSize) {
	r := &s.rows[i]
	edge := wide - gtx.Dp(7)
	small := unit.Sp(math.Max(9, u.look.Font-1.5))
	word := func(x, w int, t, ink string, right bool) {
		in := gtx
		in.Constraints = layout.Constraints{Max: image.Pt(w, c.h)}
		m := op.Record(gtx.Ops)
		d := u.write(in, t, small, codeFont, ink, 1)
		body := m.Stop()
		if right {
			x += w - d.Size.X
		}
		at(gtx, x, y+c.asc-(d.Size.Y-d.Baseline), func() { body.Add(gtx.Ops) })
	}
	var by *blameRange
	if r.line >= 0 && r.line < len(s.owner) && s.owner[r.line] >= 0 {
		by = &s.blame[s.owner[r.line]]
	}
	if blameWide > 0 {
		back, ink := hex(softBack), paleInk
		if by != nil && by.Step > 0 {
			back, ink = hex("#fff8c5"), "#7d4e00"
		} else if by != nil && by.Rev == "" {
			ink = "#bf8700"
		}
		bar(gtx, 0, y, blameWide, y+c.h, back)
		if by != nil && (first || by.From == r.line+1 && !r.more) {
			t := by.Who
			if by.Rev != "" {
				t = by.Rev + " " + by.Who + " · " + ago(by.Time, gtx.Now)
			} else if by.Step > 0 {
				t = clock(by.Time) + " Claude"
			}
			word(gtx.Dp(8), blameWide-gtx.Dp(12), t, ink, false)
		}
		bar(gtx, blameWide-1, y, blameWide, y+c.h, hex("#eaeef2"))
	}
	mark := ""
	switch {
	case r.line < 0:
		mark = "#cf222e"
	case s.added[r.line+1] && !s.edit:
		mark = "#2da44e"
	case by != nil && by.Step > 0 && blameWide == 0 && !s.edit:
		mark = "#d4a72c"
	}
	if mark != "" {
		bar(gtx, blameWide, y, blameWide+gtx.Dp(3), y+c.h, hex(mark))
	}
	if r.more {
		return
	}
	t, ink := "−", "#cf222e"
	if r.line >= 0 {
		t, ink = strconv.Itoa(r.line+1), paleInk
		if n := r.line + 1; s.link[0] > 0 && n >= s.link[0] && n <= s.link[1] {
			ink = "#0969da"
			bar(gtx, blameWide+gtx.Dp(3), y, edge, y+c.h, hex("#ddf4ff"))
		}
	}
	word(blameWide+gtx.Dp(4), edge-blameWide-gtx.Dp(8), t, ink, true)
}

// scrollbar also shows where the changes are.
func (u *ui) scrollbar(gtx layout.Context, s *sheet, size image.Point, wide int, most, high float64) {
	if most <= 0 {
		return
	}
	h := float64(size.Y)
	grip := math.Max(float64(gtx.Dp(28)), h*h/(h+most))
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &s.thumb, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel})
		if !ok {
			break
		}
		e, yes := ev.(pointer.Event)
		if !yes {
			continue
		}
		y := float64(e.Position.Y)
		top := s.y / most * (h - grip)
		if e.Kind == pointer.Press {
			if s.held = y - top; s.held < 0 || s.held > grip {
				s.held = grip / 2
			}
		}
		if e.Kind == pointer.Press || e.Kind == pointer.Drag {
			s.y = math.Max(0, math.Min(1, (y-s.held)/(h-grip))) * most
			u.again = true
		}
	}
	all := float64(len(s.rows))
	if s.numbers && !s.edit && len(s.added)+len(s.gone) > 0 {
		last := -10
		for i := range s.rows {
			c := ""
			if s.rows[i].line < 0 {
				c = "#ff8182"
			} else if s.added[s.rows[i].line+1] {
				c = "#4ac26b"
			}
			if y := int(float64(i) / all * h); c != "" && y > last+1 {
				bar(gtx, size.X-wide, y, size.X-wide/2, y+2, hex(c))
				last = y
			}
		}
	}
	top := int(s.y / most * (h - grip))
	fill(gtx, image.Rect(size.X-wide+gtx.Dp(2), top+gtx.Dp(2), size.X-gtx.Dp(2), top+int(grip)-gtx.Dp(2)), 3, color.NRGBA{A: 60})
	defer clip.Rect(image.Rect(size.X-wide, 0, size.X, size.Y)).Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &s.thumb)
	pointer.CursorDefault.Add(gtx.Ops)
}

// sheetKeys takes the keys while the sheet has them; true: Ctrl + S.
func (u *ui) sheetKeys(gtx layout.Context, s *sheet, page int) (save bool) {
	move := key.ModShift | key.ModCtrl
	fs := []event.Filter{key.FocusFilter{Target: s}, transfer.TargetFilter{Target: s, Type: "application/text"},
		key.Filter{Focus: s, Name: key.NameEscape}, key.Filter{Focus: s, Name: "C", Required: key.ModShortcut}, key.Filter{Focus: s, Name: "A", Required: key.ModShortcut}}
	for _, n := range []key.Name{key.NameLeftArrow, key.NameRightArrow, key.NameUpArrow, key.NameDownArrow, key.NameHome, key.NameEnd, key.NamePageUp, key.NamePageDown} {
		fs = append(fs, key.Filter{Focus: s, Name: n, Optional: move})
	}
	if s.edit {
		for _, n := range []key.Name{"X", "V", "Y", "S", "Z"} {
			fs = append(fs, key.Filter{Focus: s, Name: n, Required: key.ModShortcut, Optional: key.ModShift})
		}
		for _, n := range []key.Name{key.NameReturn, key.NameEnter, key.NameTab} {
			fs = append(fs, key.Filter{Focus: s, Name: n, Optional: key.ModShift})
		}
		for _, n := range []key.Name{key.NameDeleteBackward, key.NameDeleteForward} {
			fs = append(fs, key.Filter{Focus: s, Name: n, Optional: move})
		}
	}
	for {
		ev, ok := gtx.Event(fs...)
		if !ok {
			return
		}
		switch ev := ev.(type) {
		case key.FocusEvent:
			s.sentVer = 0
		case key.EditEvent:
			if s.edit {
				a, b := s.placeAt(ev.Range.Start), s.placeAt(ev.Range.End)
				if n, m := s.span(); a != n && a != m || b != n && b != m { // an input method corrects what it wrote
					s.other, s.caret = a, b
				}
				s.replace(ev.Text, true)
				s.follow, s.goal = true, -1
			}
		case key.SelectionEvent:
			s.other, s.caret = s.placeAt(ev.End), s.placeAt(ev.Start)
		case transfer.DataEvent:
			r := ev.Open()
			b, err := io.ReadAll(r)
			r.Close()
			if err == nil && s.edit {
				s.replace(string(b), false)
				s.follow, s.goal = true, -1
			}
		case key.Event:
			if ev.State == key.Press && u.sheetKey(gtx, s, ev, page) {
				save = true
			}
		}
	}
}

func (u *ui) sheetKey(gtx layout.Context, s *sheet, ev key.Event, page int) (save bool) {
	shift, ctrl := ev.Modifiers.Contain(key.ModShift), ev.Modifiers.Contain(key.ModCtrl)
	vertical := func(rows int) {
		s.layoutRows(u, s.rowsOf.wide)
		i, cell := s.cellAt(u, s.caret)
		if s.goal < 0 {
			s.goal = cell
		}
		if rows < 0 && i+rows < 0 {
			s.goTo(place{}, shift)
			return
		}
		to := max(0, min(i+rows, len(s.rows)-1))
		for rows < 0 && to > 0 && s.rows[to].line < 0 { // over deleted lines
			to--
		}
		s.goTo(s.spot(u, to, s.goal), shift)
	}
	flat := func(p place) {
		s.goTo(p, shift)
		s.goal = -1
	}
	a, b := s.span()
	s.follow = true
	switch ev.Name {
	case key.NameEscape:
		s.follow = false
		gtx.Execute(key.FocusCmd{})
	case key.NameLeftArrow:
		if a != b && !shift && !ctrl {
			flat(a)
		} else {
			flat(s.step(s.caret, -1, ctrl))
		}
	case key.NameRightArrow:
		if a != b && !shift && !ctrl {
			flat(b)
		} else {
			flat(s.step(s.caret, 1, ctrl))
		}
	case key.NameUpArrow:
		vertical(-1)
	case key.NameDownArrow:
		vertical(1)
	case key.NamePageUp:
		vertical(-page)
	case key.NamePageDown:
		vertical(page)
	case key.NameHome:
		if ctrl {
			flat(place{})
		} else {
			flat(s.home())
		}
	case key.NameEnd:
		if ctrl {
			flat(place{len(s.lines), 1 << 30})
		} else {
			flat(place{s.caret.line, s.size(s.caret.line)})
		}
	case key.NameReturn, key.NameEnter:
		s.breakLine()
		s.goal = -1
	case key.NameTab:
		s.indent(shift)
		s.goal = -1
	case key.NameDeleteBackward, key.NameDeleteForward:
		dir := 1
		if ev.Name == key.NameDeleteBackward {
			dir = -1
		}
		s.erase(dir, ctrl)
		s.goal = -1
	case "A":
		s.other, s.caret = place{}, s.clamp(place{len(s.lines), 1 << 30})
		s.follow = false
	case "C", "X":
		if s.follow = false; a == b {
			return
		}
		gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(s.selected()))})
		if ev.Name == "X" {
			s.replace("", false)
			s.follow = true
		}
	case "V":
		gtx.Execute(clipboard.ReadCmd{Tag: s})
	case "Z":
		s.travel(!shift)
	case "Y":
		s.travel(false)
	case "S":
		return true
	}
	return
}
