package main

// codeview.go: the code map: the files of the project in columns (browser, server, data, services) and what connects them.
// The server reads it from the code (codemap.go); two files can be asked for the way of the calls between them (trace.go).

import (
	"cmp"
	"fmt"
	"image"
	"math"
	"path"
	"slices"
	"strings"

	"gioui.org/f32"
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

type codeNode struct {
	ID      string   `json:"id"`
	Kind    string   `json:"kind"`
	Col     string   `json:"col"`
	Label   string   `json:"label"`
	Lines   int      `json:"lines"`
	Routes  []string `json:"routes"`
	Changed string   `json:"changed"`
	Note    string   `json:"note"`
}

type codeEdge struct {
	From  string   `json:"from"`
	To    string   `json:"to"`
	Kind  string   `json:"kind"`
	N     int      `json:"n"`
	Names []string `json:"names"`
}

type codeMap struct {
	Nodes []codeNode `json:"nodes"`
	Edges []codeEdge `json:"edges"`
	Ms    int        `json:"ms"`
}

type traceStep struct {
	File string `json:"file"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	From int    `json:"from"`
	To   int    `json:"to"`
}

type trace struct {
	from, to string
	waiting  bool
	text     string
	steps    []traceStep
}

// spot is where a file lies on the map, in dp.
type spot struct {
	x, y float64
	n    *codeNode
	text string
}

type codeView struct {
	on         bool
	data       *codeMap
	note       string // loading, or what went wrong
	spots      map[string]*spot
	order      []*spot
	heads      []codeHead
	w, h       float64
	x, y       float64 // scrolled by, in pixels
	sel, hover string
	trace      *trace
	at         f32.Point // where the mouse went down
	from       pt
	moved      bool

	drawn    string // what lines holds
	lineOps  op.Ops
	lineCall op.CallOp
}

type codeHead struct {
	x, w  float64
	title string
	n     int
}

const (
	nodeWide = 196
	nodeHigh = 26
	nodeGap  = 6
	colGap   = 120
	subGap   = 14
	mostRows = 22
	mapTop   = 60
	mapLeft  = 24
)

var (
	codeColumns = [][2]string{{"browser", "BROWSER"}, {"server", "SERVER"}, {"data", "DATA"}, {"external", "OUTSIDE SERVICES"}}
	kindRank    = map[string]int{"html": 0, "js": 1, "css": 2, "go": 0, "sql": 1, "table": 0, "data": 1, "ext": 0}
	edgeInk     = map[string]string{"route": "#1971c2", "import": "#1971c2", "asset": "#74c0fc", "uses": "#2f9e44", "sql": "#9c36b5", "ref": "#9c36b5", "data": "#9c36b5"}
)

func isFile(id string) bool {
	return !strings.HasPrefix(id, "table:") && !strings.HasPrefix(id, "data:") && !strings.HasPrefix(id, "ext:")
}

func shortID(id string) string {
	if isFile(id) {
		return id
	}
	_, s, _ := strings.Cut(id, ":")
	return s
}

func (u *ui) showCode(on bool) {
	a := u.area
	if a.code == nil {
		if !on {
			return
		}
		a.code = &codeView{}
	}
	if a.code.on == on {
		return
	}
	u.endAction()
	u.finishTyping()
	if a.code.on = on; on {
		u.loadCode()
	}
	u.touch()
}

func (u *ui) loadCode() {
	a, c := u.area, u.area.code
	if c.data == nil {
		c.note = tr("reading the code…")
	}
	m := new(codeMap)
	u.fetch(a, "/codemap", m, func(err error) {
		if c.note = ""; err != nil {
			c.note, c.data = err.Error(), nil
			return
		}
		c.place(m)
	})
}

// place sorts the files into columns.
func (c *codeView) place(m *codeMap) {
	c.data, c.spots, c.order, c.heads, c.drawn = m, map[string]*spot{}, nil, nil, ""
	names := map[string]int{}
	for _, n := range m.Nodes {
		names[n.Label]++
	}
	x, rows := float64(mapLeft), 0
	for _, col := range codeColumns {
		var ns []*codeNode
		for i := range m.Nodes {
			if m.Nodes[i].Col == col[0] {
				ns = append(ns, &m.Nodes[i])
			}
		}
		if len(ns) == 0 {
			continue
		}
		slices.SortStableFunc(ns, func(a, b *codeNode) int {
			return cmp.Or(cmp.Compare(kindRank[a.Kind], kindRank[b.Kind]), cmp.Compare(a.ID, b.ID))
		})
		w := float64((len(ns)+mostRows-1)/mostRows)*(nodeWide+subGap) - subGap
		c.heads = append(c.heads, codeHead{x, w, col[1], len(ns)})
		for i, n := range ns {
			text := n.Label
			if names[text] > 1 && strings.Contains(n.ID, "/") {
				text = path.Base(path.Dir(n.ID)) + "/" + text
			}
			s := &spot{x: x + float64(i/mostRows)*(nodeWide+subGap), y: mapTop + float64(i%mostRows)*(nodeHigh+nodeGap), n: n, text: text}
			c.spots[n.ID] = s
			c.order = append(c.order, s)
		}
		rows = max(rows, min(len(ns), mostRows))
		x += w + colGap
	}
	c.w, c.h = x-colGap+mapLeft, mapTop+float64(rows)*(nodeHigh+nodeGap)+40
	if c.spots[c.sel] == nil {
		c.sel = ""
	}
}

func (c *codeView) choose(id string) { c.sel, c.hover, c.trace = id, "", nil }

// back leaves the way of calls, then the selection; false: there was nothing to leave.
func (c *codeView) back() bool {
	switch {
	case c.trace != nil:
		c.trace = nil
	case c.sel != "":
		c.choose("")
	default:
		return false
	}
	return true
}

func curve(a, b *spot) []rop {
	ay, by := a.y+nodeHigh/2, b.y+nodeHigh/2
	if math.Abs(a.x-b.x) < 2 { // the same column: an arc at the right
		out, bend := a.x+nodeWide, 28+math.Min(90, math.Abs(by-ay)/4)
		return []rop{move(out, ay), bez(out+bend, ay, out+bend, by, out, by)}
	}
	x1, x2 := a.x, b.x+nodeWide
	if b.x > a.x {
		x1, x2 = a.x+nodeWide, b.x
	}
	mid := (x1 + x2) / 2
	return []rop{move(x1, ay), bez(mid, ay, mid, by, x2, by)}
}

// hops is the order of the files on the way, and the steps between them.
func (t *trace) hops() (order []string, hops [][2]string, claude []bool) {
	last, by := "", false
	for _, s := range t.steps {
		if s.Kind == "claude" {
			by = true
			continue
		}
		if s.Kind == "route" || s.File == "" {
			continue
		}
		if !slices.Contains(order, s.File) {
			order = append(order, s.File)
		}
		if last != "" && last != s.File {
			hops, claude = append(hops, [2]string{last, s.File}), append(claude, by)
		}
		last, by = s.File, false
	}
	return
}

// lines draws the connections once for each state: Gio keeps the finished paths.
func (c *codeView) lines(z float64) op.CallOp {
	focus := or(c.hover, c.sel)
	if c.trace != nil {
		focus = ""
	}
	state := fmt.Sprintf("%p %v %s", c.data, z, focus)
	if c.trace != nil {
		state += fmt.Sprintf(" %p", c.trace)
	}
	if state == c.drawn {
		return c.lineCall
	}
	c.drawn = state
	c.lineOps.Reset()
	m := op.Record(&c.lineOps)
	type pen struct {
		ink   string
		width int
		on    bool
	}
	groups := map[pen][]rop{}
	var pens []pen
	add := func(p pen, ops []rop) {
		if groups[p] == nil {
			pens = append(pens, p)
		}
		groups[p] = append(groups[p], ops...)
	}
	for _, e := range c.data.Edges {
		a, b := c.spots[e.From], c.spots[e.To]
		if a == nil || b == nil {
			continue
		}
		on := focus != "" && (e.From == focus || e.To == focus)
		if !on && a.n.Col == b.n.Col {
			continue // inside a column only when asked for
		}
		ops := curve(a, b)
		if e.Kind == "data" || e.Kind == "ext" || e.Kind == "asset" {
			ops = dashed(ops, []float64{5, 4})
		}
		add(pen{or(edgeInk[e.Kind], "#868e96"), 1 + int(math.Min(3, math.Log2(float64(max(1, e.N))))), on}, ops)
	}
	alpha := 0.28
	if focus != "" {
		alpha = 0.06
	}
	if c.trace != nil && len(c.trace.steps) > 0 {
		alpha = 0.04
	}
	slices.SortStableFunc(pens, func(a, b pen) int {
		if a.on == b.on {
			return 0
		} else if b.on {
			return -1
		}
		return 1
	})
	for _, p := range pens {
		k := hex(p.ink)
		if k.A = uint8(255 * alpha); p.on {
			k.A = 242
		}
		paint.FillShape(&c.lineOps, k, clip.Stroke{Path: pathOf(&c.lineOps, groups[p], z), Width: float32(float64(p.width) * z)}.Op())
	}
	if c.trace != nil {
		_, hops, claude := c.trace.hops()
		for i, h := range hops {
			a, b := c.spots[h[0]], c.spots[h[1]]
			if a == nil || b == nil {
				continue
			}
			ops, ink := curve(a, b), "#e8590c"
			if claude[i] {
				ops, ink = dashed(ops, []float64{7, 5}), "#9c36b5"
			}
			paint.FillShape(&c.lineOps, hex(ink), clip.Stroke{Path: pathOf(&c.lineOps, ops, z), Width: float32(3 * z)}.Op())
		}
	}
	c.lineCall = m.Stop()
	return c.lineCall
}

func pathOf(o *op.Ops, ops []rop, z float64) clip.PathSpec {
	var p clip.Path
	p.Begin(o)
	pt := func(x, y float64) f32.Point { return f32.Pt(float32(x*z), float32(y*z)) }
	for _, r := range ops {
		switch r.kind {
		case 'M':
			p.MoveTo(pt(r.d[0], r.d[1]))
		case 'L':
			p.LineTo(pt(r.d[0], r.d[1]))
		case 'C':
			p.CubeTo(pt(r.d[0], r.d[1]), pt(r.d[2], r.d[3]), pt(r.d[4], r.d[5]))
		}
	}
	return p.End()
}

// ---------- the pane ----------

func (u *ui) codePane(gtx layout.Context) {
	c := u.area.code
	x0, y0 := int(u.side()), u.ceiling()
	w, h := u.size.X-int(u.right())-x0, u.size.Y-y0
	defer op.Offset(image.Pt(x0, y0)).Push(gtx.Ops).Pop()
	defer clip.Rect{Max: image.Pt(w, h)}.Push(gtx.Ops).Pop()
	paint.Fill(gtx.Ops, hex("#ffffff"))
	event.Op(gtx.Ops, &u.tags[13])
	pointer.CursorDefault.Add(gtx.Ops)
	top := gtx.Dp(64)
	if c.data == nil {
		at(gtx, gtx.Dp(16), gtx.Dp(16), func() { u.para(gtx, c.note, 13, font.Normal, greyInk) })
		return
	}
	find := strings.ToLower(strings.TrimSpace(u.editor("code:find").Text()))
	at(gtx, 0, top, func() { u.codeBoard(gtx, c, image.Pt(w, h-top), find) })
	u.codeHead(gtx, c, w, top)
	u.codeInfo(gtx, c, w, h)
}

func (u *ui) codeHead(gtx layout.Context, c *codeView, w, h int) {
	bar(gtx, 0, 0, w, h, hex(softBack))
	bar(gtx, 0, h-1, w, h, hex(softLine))
	in := gtx
	in.Constraints = layout.Constraints{Max: image.Pt(w, h)}
	x := gtx.Dp(16)
	word := func(s string, size unit.Sp, f font.Weight, ink string, y int) {
		at(gtx, x, y, func() { x += u.label(in, s, size, f, ink).Size.X })
		x += gtx.Dp(12)
	}
	changed := 0
	for _, n := range c.data.Nodes {
		if n.Changed != "" {
			changed++
		}
	}
	word(tr("Code map"), 13, font.SemiBold, codeInk, gtx.Dp(10))
	word(fmt.Sprintf(tr("%d nodes · %d links · %d ms"), len(c.data.Nodes), len(c.data.Edges), c.data.Ms), 12, font.Normal, greyInk, gtx.Dp(11))
	if changed > 0 {
		word(fmt.Sprintf(tr("%d changed"), changed), 12, font.Normal, "#bc4c00", gtx.Dp(11))
	}
	if n := gtx.Dp(160); x+n+gtx.Dp(12) < w {
		at(gtx, w-n-gtx.Dp(12), gtx.Dp(5), func() {
			gtx := gtx
			gtx.Constraints = layout.Constraints{Max: image.Pt(n, h)}
			u.field(gtx, "code:find", tr("find a file"), 1)
		})
	}
	x = gtx.Dp(16)
	for _, l := range []struct {
		ink, text string
		dash      bool
	}{{"#1971c2", tr("calls / loads"), false}, {"#2f9e44", tr("uses"), false}, {"#9c36b5", tr("data / SQL"), true}, {"#868e96", tr("outside request"), true}} {
		y := gtx.Dp(49)
		for i := range 3 {
			end := gtx.Dp(unit.Dp(6*i + 6))
			if l.dash {
				end = gtx.Dp(unit.Dp(6*i + 4))
			}
			bar(gtx, x+gtx.Dp(unit.Dp(6*i)), y, x+end, y+gtx.Dp(2), hex(l.ink))
		}
		x += gtx.Dp(24)
		word(l.text, 11.5, font.Normal, greyInk, gtx.Dp(41))
	}
}

func (u *ui) codeBoard(gtx layout.Context, c *codeView, size image.Point, find string) {
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	tag := &u.tags[17]
	event.Op(gtx.Ops, tag)
	z := u.scale
	clampScroll := func() {
		c.x = math.Max(0, math.Min(c.x, c.w*z-float64(size.X)))
		c.y = math.Max(0, math.Min(c.y, c.h*z-float64(size.Y)))
	}
	under := func(p f32.Point) string {
		x, y := (float64(p.X)+c.x)/z, (float64(p.Y)+c.y)/z
		for _, s := range c.order {
			if x >= s.x && x < s.x+nodeWide && y >= s.y && y < s.y+nodeHigh {
				return s.n.ID
			}
		}
		return ""
	}
	all := pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20}
	open := ""
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: tag, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Move | pointer.Leave | pointer.Scroll, ScrollX: all, ScrollY: all})
		if !ok {
			break
		}
		e, yes := ev.(pointer.Event)
		if !yes {
			continue
		}
		switch e.Kind {
		case pointer.Scroll:
			c.x, c.y = c.x+float64(e.Scroll.X), c.y+float64(e.Scroll.Y)
		case pointer.Move:
			c.hover = under(e.Position)
		case pointer.Leave:
			c.hover = ""
		case pointer.Press:
			gtx.Execute(key.FocusCmd{})
			c.at, c.from, c.moved = e.Position, pt{c.x, c.y}, false
		case pointer.Drag:
			if d := e.Position.Sub(c.at); c.moved || dist32(e.Position, c.at) > float32(4*z) {
				c.moved = true
				c.x, c.y = c.from[0]-float64(d.X), c.from[1]-float64(d.Y)
			}
		case pointer.Release:
			if c.moved {
				break
			}
			id := under(e.Position)
			switch {
			case id != "" && id != c.sel && e.Modifiers.Contain(key.ModShift) && isFile(id) && c.sel != "" && isFile(c.sel):
				u.traceTo(c, id)
			case c.trace != nil && id == "":
				c.trace = nil
			case id == c.sel:
				c.choose("")
			default:
				c.choose(id)
				open = id
			}
		}
		clampScroll()
	}
	clampScroll()
	if c.hover != "" {
		pointer.CursorPointer.Add(gtx.Ops)
	}
	defer op.Offset(image.Pt(-int(c.x), -int(c.y))).Push(gtx.Ops).Pop()
	dp := func(v float64) int { return int(math.Round(v * z)) }
	in := gtx
	for _, h := range c.heads {
		in.Constraints = layout.Constraints{Max: image.Pt(dp(h.w), dp(20))}
		at(gtx, dp(h.x), dp(28), func() { u.label(in, fmt.Sprintf("%s %d", h.title, h.n), 11, font.SemiBold, greyInk) })
		bar(gtx, dp(h.x), dp(48), dp(h.x+h.w), dp(50), hex(softLine))
	}
	lines := c.lines(z)
	lines.Add(gtx.Ops)

	near := map[string]bool{}
	focus := or(c.hover, c.sel)
	var order []string
	if c.trace != nil {
		focus = ""
		order, _, _ = c.trace.hops()
	}
	if focus != "" {
		near[focus] = true
		for _, e := range c.data.Edges {
			if e.From == focus || e.To == focus {
				near[e.From], near[e.To] = true, true
			}
		}
	}
	for _, s := range c.order {
		if float64(dp(s.x+nodeWide)) < c.x || float64(dp(s.x)) > c.x+float64(size.X) || float64(dp(s.y+nodeHigh)) < c.y || float64(dp(s.y)) > c.y+float64(size.Y) {
			continue
		}
		found := find != "" && strings.Contains(strings.ToLower(s.n.ID), find)
		step := slices.Index(order, s.n.ID)
		opacity := float32(1)
		if focus != "" && !near[s.n.ID] {
			opacity = 0.3
		}
		if find != "" && !found || len(order) > 0 && step < 0 {
			opacity = 0.25
		}
		at(gtx, dp(s.x), dp(s.y), func() {
			o := paint.PushOpacity(gtx.Ops, opacity)
			u.codeNode(gtx, s, image.Pt(dp(nodeWide), dp(nodeHigh)), s.n.ID == c.sel, found, step+1)
			o.Pop()
		})
	}
	if open != "" && isFile(open) {
		u.openFile(open, [2]int{})
	}
}

func (u *ui) codeNode(gtx layout.Context, s *spot, size image.Point, sel, found bool, step int) {
	n := s.n
	back, edge, side := "#ffffff", "#c4cdd5", paleInk
	switch n.Kind {
	case "js", "html", "css":
		side = "#1971c2"
	case "go", "sql":
		side = "#2f9e44"
	case "table", "data":
		back, side = "#faf3fc", "#9c36b5"
	case "ext":
		back, side = softBack, "#868e96"
	}
	if n.Changed != "" {
		back, edge, side = "#fff4e6", "#ffa94d", "#e8590c"
	}
	r := image.Rectangle{Max: size}
	switch {
	case step > 0:
		fill(gtx, r.Inset(-gtx.Dp(2)), 7, hex("#ffd8a8"))
		edge = "#e8590c"
	case found:
		fill(gtx, r.Inset(-gtx.Dp(2)), 7, hex("#ffd43b"))
	}
	fill(gtx, r, 5, hex(back))
	outlined(gtx, r, 5, 1, hex(edge))
	fill(gtx, image.Rect(0, 0, gtx.Dp(4), size.Y), 2, hex(side))
	if sel {
		outlined(gtx, r.Inset(-gtx.Dp(2)), 7, 2, hex("#2f81f7"))
	}
	word := func(x, most int, t string, sz unit.Sp, ink string, right bool) int {
		in := gtx
		in.Constraints = layout.Constraints{Max: image.Pt(max(0, most), size.Y)}
		m := op.Record(gtx.Ops)
		d := u.write(in, t, sz, codeFont, ink, 1)
		body := m.Stop()
		if right {
			x -= d.Size.X
		}
		at(gtx, x, (size.Y-d.Size.Y)/2, func() { body.Add(gtx.Ops) })
		return d.Size.X
	}
	x, end := gtx.Dp(10), size.X-gtx.Dp(8)
	extra := ""
	if len(n.Routes) > 0 {
		extra = fmt.Sprintf(tr("%d paths"), len(n.Routes))
	} else if n.Lines > 0 {
		extra = fmt.Sprint(n.Lines)
	}
	if extra != "" {
		end -= word(end, end-x, extra, 10.5, paleInk, true) + gtx.Dp(5)
	}
	if n.Note != "" {
		end -= word(end, end-x, "✎", 11, "#9c36b5", true) + gtx.Dp(4)
	}
	if n.Changed != "" {
		x += word(x, end-x, n.Changed, 12, "#bc4c00", false) + gtx.Dp(6)
	}
	word(x, end-x, s.text, 12, codeInk, false)
	if step > 0 {
		k := gtx.Dp(18)
		at(gtx, -gtx.Dp(9), -gtx.Dp(9), func() {
			fill(gtx, image.Rect(0, 0, k, k), 9, hex("#e8590c"))
			gtx := gtx
			gtx.Constraints = layout.Exact(image.Pt(k, k))
			centered(gtx, func(gtx layout.Context) layout.Dimensions {
				return u.label(gtx, fmt.Sprint(step), 11, font.SemiBold, "#ffffff")
			})
		})
	}
}

// traceTo asks for the calls that lead from the chosen file to this one.
func (u *ui) traceTo(c *codeView, to string) {
	t := &trace{from: c.sel, to: to, waiting: true}
	c.trace, u.again = t, true
	var v struct {
		Text  string
		Steps []traceStep
	}
	u.fetch(u.area, "/trace"+query("from", t.from, "to", to), &v, func(err error) {
		t.waiting, t.text, t.steps = false, v.Text, v.Steps
		if err != nil {
			t.text = err.Error()
		}
		c.drawn = ""
	})
}

// codeInfo is the card about the chosen file, or about the way of the calls.
func (u *ui) codeInfo(gtx layout.Context, c *codeView, w, h int) {
	s := c.spots[c.sel]
	if s == nil && c.trace == nil {
		return
	}
	u.island(gtx, &u.tags[18], func(size image.Point) image.Point {
		return image.Pt(gtx.Dp(14), h-size.Y-gtx.Dp(14))
	}, func(gtx layout.Context) layout.Dimensions {
		n := min(gtx.Dp(360), w-gtx.Dp(28))
		gtx.Constraints = layout.Constraints{Min: image.Pt(n, 0), Max: image.Pt(n, max(gtx.Dp(120), h*55/100))}
		return u.scrolled(gtx, "code", func(k *column) {
			if c.trace != nil {
				u.traceInfo(k, c)
				return
			}
			n := s.n
			if k.head(shortID(n.ID), codeInk, "code:close") {
				c.choose("")
			}
			switch n.Changed {
			case "":
			case "A":
				k.text(tr("new"), 12, font.SemiBold, "#bc4c00")
			default:
				k.text(tr("changed"), 12, font.SemiBold, "#bc4c00")
			}
			if n.Note != "" {
				k.text(n.Note, 12.5, font.Normal, greyInk)
			}
			if len(n.Routes) > 0 {
				k.title(fmt.Sprintf(tr("Paths it answers · %d"), len(n.Routes)), greyInk)
				for _, r := range n.Routes {
					k.item(func(gtx layout.Context) layout.Dimensions { return u.write(gtx, r, 11, codeFont, "#1a7f37", 1) })
				}
			}
			list := func(title string, out bool) {
				var es []*codeEdge
				for i := range c.data.Edges {
					if e := &c.data.Edges[i]; out && e.From == n.ID || !out && e.To == n.ID {
						es = append(es, e)
					}
				}
				if len(es) == 0 {
					return
				}
				k.title(fmt.Sprintf("%s · %d", title, len(es)), greyInk)
				for i, e := range es {
					if i == 40 {
						k.text(fmt.Sprintf(tr("… %d more"), len(es)-40), 11.5, font.Normal, paleInk)
						break
					}
					other := e.From
					if out {
						other = e.To
					}
					about := strings.Join(e.Names, ", ")
					if about == "" {
						about = map[string]string{"import": "import", "asset": tr("loads"), "data": tr("reads / writes"), "ext": tr("request"), "sql": "SQL", "ref": "FK"}[e.Kind]
					}
					if k.link(fmt.Sprint("code:", title, i), shortID(other), about) {
						c.choose(other)
						u.bringCode(c, other, w, h)
						if isFile(other) {
							u.openFile(other, [2]int{})
						}
					}
				}
			}
			list(tr("What it uses"), true)
			list(tr("Used by"), false)
			if isFile(n.ID) {
				k.gap(4)
				if k.pills(pill{id: "code:ask", text: tr("? Ask"), hint: tr("What is this file, and why is it so")}) == 0 {
					u.openAsk(&asking{file: n.ID})
				}
				k.text(tr("Shift + click: the way of the calls from here to another file"), 11, font.Normal, paleInk)
			}
		})
	})
}

func (u *ui) traceInfo(k *column, c *codeView) {
	t := c.trace
	if k.head(tr("Call path"), codeInk, "code:close") {
		c.trace = nil
	}
	k.text(baseName(t.from)+" → "+baseName(t.to), 12, font.Normal, greyInk)
	switch {
	case t.waiting:
		k.text(tr("reading the code…"), 12.5, font.Normal, greyInk)
		return
	case len(t.steps) == 0:
		k.text(or(t.text, tr("no path was found")), 12.5, font.Normal, greyInk)
		return
	}
	order, _, _ := t.hops()
	for i, s := range t.steps {
		switch s.Kind {
		case "claude":
			k.text(tr("◆ Claude calls the tool (not seen in the code)"), 12, font.SemiBold, "#9c36b5")
		case "route":
			k.item(func(gtx layout.Context) layout.Dimensions {
				return u.write(gtx, "→ "+s.Name, 11, codeFont, "#1971c2", 1)
			})
		default:
			if k.link(fmt.Sprint("code:step", i), fmt.Sprintf("%d  %s", slices.Index(order, s.File)+1, s.Name), fmt.Sprintf("%s:%d", baseName(s.File), s.From)) {
				u.openFile(s.File, [2]int{s.From, s.To})
			}
		}
	}
	k.gap(4)
	k.text(tr("Click a step to open its code in the editor. Tell Claude “draw this path” to get a sequence diagram."), 11, font.Normal, paleInk)
}

// bringCode scrolls to a file that is out of sight.
func (u *ui) bringCode(c *codeView, id string, w, h int) {
	s := c.spots[id]
	if s == nil {
		return
	}
	z, x, y := u.scale, float64(w), float64(h)-64*u.scale
	c.x = math.Min(math.Max(c.x, (s.x+nodeWide+20)*z-x), (s.x-20)*z)
	c.y = math.Min(math.Max(c.y, (s.y+nodeHigh+20)*z-y), (s.y-20)*z)
}

// link is a row with a name that can be clicked and a word about it.
func (c *column) link(id, name, about string) (hit bool) {
	u := c.u
	c.item(func(gtx layout.Context) layout.Dimensions {
		size := image.Pt(c.w, gtx.Dp(20))
		hit, _ = u.button(gtx, id, "", size, color0, hover, func(gtx layout.Context) layout.Dimensions {
			in := gtx
			in.Constraints = layout.Constraints{Max: image.Pt(size.X*3/4, size.Y)}
			x := gtx.Dp(2)
			at(gtx, x, gtx.Dp(2), func() { x += u.write(in, name, 12, codeFont, "#0969da", 1).Size.X + gtx.Dp(8) })
			in.Constraints.Max.X = max(0, size.X-x)
			at(gtx, x, gtx.Dp(1), func() { u.label(in, about, 11, font.Normal, paleInk) })
			return layout.Dimensions{Size: size}
		})
		return layout.Dimensions{Size: size}
	})
	return
}
