package main

// Wireframe: Claude gives the screens and their parts from top to bottom, the server does the layout.
// Every part is an element of its own: the user moves, deletes and corrects them one by one. When a frame (shape phone | browser) moves its
// contents follow. Arrows between screens go from a part to the target screen and run between the screens.

import (
	"fmt"
	"math"
	"slices"
	"strings"
)

type wireItem struct {
	Kind    string   `json:"kind" jsonschema:"heading | text | link | field | textarea | dropdown | button | checkbox | radio | image | avatar | list | tabs | nav | table | divider | space (fills the room left, pushes what is below to the bottom) | bar-chart | row-chart | line-chart | pie-chart | row (side by side) | column | card (box with a border) | end (closes row / column / card)"`
	Label   string   `json:"label,omitempty" jsonschema:"text of the part; for field its name or sample content"`
	ID      string   `json:"id,omitempty" jsonschema:"English id; give one to a part an arrow is tied to or that will change later"`
	Items   []string `json:"items,omitempty" jsonschema:"list / tabs / nav: options; table: rows, cells separated by |, the first is the heading; chart: rows (name | number)"`
	Active  string   `json:"active,omitempty" jsonschema:"tabs / nav: the selected one"`
	Primary bool     `json:"primary,omitempty" jsonschema:"button: the main action of the screen"`
	Checked bool     `json:"checked,omitempty" jsonschema:"checkbox / radio: checked"`
	W       float64  `json:"w,omitempty" jsonschema:"fixed width inside a row, px (left out: the room left is shared)"`
	H       float64  `json:"h,omitempty" jsonschema:"height of image / textarea / chart, px"`
	To      string   `json:"to,omitempty" jsonschema:"id of the screen it opens when tapped: an arrow is drawn"`
}

type wireScreen struct {
	ID     string     `json:"id" jsonschema:"screen id (English, short; e.g. login)"`
	Title  string     `json:"title" jsonschema:"name written above the frame"`
	Device string     `json:"device,omitempty" jsonschema:"phone (default, 320 px) | tablet (600) | desktop (900, browser window) | dialog (400, small window)"`
	Items  []wireItem `json:"items" jsonschema:"parts, from top to bottom"`
}

type wireframeIn struct {
	Board   string       `json:"board" jsonschema:"board id"`
	ID      string       `json:"id,omitempty" jsonschema:"id of the wireframe (default: wireframe). Calling again with the same id updates all screens"`
	Screens []wireScreen `json:"screens" jsonschema:"screens, from left to right in the order of the flow"`
	X       *float64     `json:"x,omitempty" jsonschema:"top left corner x (left out: its old place on an update, else right of the existing drawing)"`
	Y       *float64     `json:"y,omitempty" jsonschema:"top left corner y"`
	Style   string       `json:"style,omitempty" jsonschema:"sketch (default, hand-drawn) | clean (straight lines)"`
}

const (
	wireFont = 15.0
	wireGap  = 14.0
	wireRow  = 42.0 // field, button, list row
	wireInk  = "#495057"
	wireSoft = "#adb5bd"
	wireHead = 34.0 // name of the screen above the frame
)

type wireDevice struct {
	w, minH, pad, top, bottom float64
	shape                     string
}

var wireDevices = map[string]wireDevice{
	"phone":   {320, 600, 20, 40, 34, "phone"},
	"tablet":  {600, 760, 28, 44, 38, "phone"},
	"desktop": {900, 540, 28, 56, 28, "browser"},
	"dialog":  {400, 0, 24, 52, 24, "browser"},
}

var (
	wireBoxes = []string{"row", "column", "card"}
	wireKinds = []string{"heading", "text", "link", "field", "textarea", "dropdown", "button", "checkbox", "radio", "image",
		"avatar", "list", "tabs", "nav", "table", "divider", "space", "bar-chart", "row-chart", "line-chart", "pie-chart"}
)

// wireNode is a part of the layout tree; root = inside of the screen.
type wireNode struct {
	wireItem
	kids []*wireNode
}

// wireTree turns the flat list (row … end) into a tree.
func wireTree(s wireScreen) (*wireNode, error) {
	root := &wireNode{wireItem: wireItem{Kind: "column"}}
	stack := []*wireNode{root}
	count := map[string]int{}
	for k, it := range s.Items {
		top := stack[len(stack)-1]
		switch {
		case it.Kind == "end":
			if len(stack) == 1 {
				return nil, fmt.Errorf("screen %q, part %d: no open row / column / card for end", s.ID, k)
			}
			stack = stack[:len(stack)-1]
			continue
		case !slices.Contains(wireBoxes, it.Kind) && !slices.Contains(wireKinds, it.Kind):
			return nil, fmt.Errorf("screen %q, part %d: unknown kind %q (%s, %s, end)", s.ID, k, it.Kind, strings.Join(wireKinds, ", "), strings.Join(wireBoxes, ", "))
		}
		if it.ID == "" {
			count[it.Kind]++
			it.ID = fmt.Sprintf("%s-%s-%d", s.ID, it.Kind, count[it.Kind])
		}
		if len(it.Items) == 0 && slices.Contains([]string{"list", "tabs", "nav", "table"}, it.Kind) {
			return nil, fmt.Errorf("screen %q, %s: items is required", s.ID, it.Kind)
		}
		n := &wireNode{wireItem: it}
		top.kids = append(top.kids, n)
		if slices.Contains(wireBoxes, it.Kind) {
			stack = append(stack, n)
		}
	}
	return root, nil
}

// wrapText breaks a text into lines by width.
func wrapText(text string, fs, w float64) string {
	var out []string
	for _, para := range strings.Split(text, "\n") {
		line := ""
		for _, word := range strings.Fields(para) {
			if next := strings.TrimSpace(line + " " + word); line != "" {
				if tw, _ := textSize(next, fs); tw > w {
					out, line = append(out, line), word
					continue
				}
				line = next
			} else {
				line = word
			}
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func (n *wireNode) font() float64 {
	if n.Kind == "heading" {
		return 22
	}
	return wireFont
}

func (n *wireNode) caption() string {
	mark := map[string][2]string{"checkbox": {"☐ ", "☑ "}, "radio": {"○ ", "● "}}[n.Kind]
	if n.Checked {
		return mark[1] + n.Label
	}
	return mark[0] + n.Label
}

// natural are parts that take the room of their text when side by side; 0: shares the room left.
func (n *wireNode) natural() float64 {
	if n.W > 0 {
		return n.W
	}
	tw, _ := textSize(n.caption(), n.font())
	switch n.Kind {
	case "button":
		return max(tw+36, 84)
	case "link", "checkbox", "radio":
		return tw + 2
	case "avatar":
		return wireRow
	}
	return 0
}

// widths are the widths of the parts in a row. If there are only buttons they share a narrow screen equally.
func (n *wireNode) widths(w float64) []float64 {
	out := make([]float64, len(n.kids))
	free, flex, buttons := w-wireGap*float64(len(n.kids)-1), 0, true
	for i, k := range n.kids {
		out[i] = k.natural()
		free -= out[i]
		buttons = buttons && k.Kind == "button" && k.W == 0
		if out[i] == 0 {
			flex++
		}
	}
	for i := range out {
		if buttons && w < 420 && len(out) > 1 {
			out[i] = (w - wireGap*float64(len(out)-1)) / float64(len(out))
		} else if out[i] == 0 {
			out[i] = max(free/float64(flex), 40)
		}
	}
	return out
}

const cardPad = 14.0

func (n *wireNode) height(w float64) float64 {
	h := func(def float64) float64 {
		if n.H > 0 {
			return n.H
		}
		return def
	}
	switch n.Kind {
	case "row":
		out := 0.0
		for i, kw := range n.widths(w) {
			out = max(out, n.kids[i].height(kw))
		}
		return out
	case "card":
		return max(n.stack(w-2*cardPad)+2*cardPad, n.H)
	case "column":
		return max(n.stack(w), n.H)
	case "heading", "text", "link", "checkbox", "radio":
		_, th := textSize(wrapText(n.caption(), n.font(), w), n.font())
		return th
	case "textarea":
		return h(96)
	case "image":
		return h(min(140, w))
	case "list":
		return wireRow * float64(len(n.Items))
	case "table":
		return 34 * float64(len(n.Items))
	case "divider":
		return 2
	case "space":
		return n.H
	case "bar-chart", "row-chart", "line-chart", "pie-chart":
		return h(210)
	}
	return wireRow // field, dropdown, button, avatar, tabs, nav
}

func (n *wireNode) stack(w float64) float64 {
	out := 0.0
	for i, k := range n.kids {
		if i > 0 {
			out += wireGap
		}
		out += k.height(w)
	}
	return out
}

// tall are parts that make no sense centred in a row (aligned to the top).
func (n *wireNode) tall() bool {
	return slices.Contains([]string{"column", "card", "list", "table", "image", "textarea", "text"}, n.Kind) || strings.HasSuffix(n.Kind, "-chart")
}

// wirePainter turns parts into elements. anchor: the element the arrow leaves from (first row of a list …).
type wirePainter struct {
	put    func(id string, e Element)
	narrow bool
	anchor map[string]string
	links  []*wireNode
}

func (p *wirePainter) box(id string, x, y, w, h float64, extra Element) {
	e := Element{"type": "rect", "x": round1(x), "y": round1(y), "w": round1(w), "h": round1(h), "stroke": wireInk, "strokeWidth": 1.0, "fontSize": wireFont, "fill": "#ffffff", "fillStyle": "solid"}
	for k, v := range extra {
		e[k] = v
	}
	if str(e, "label") == "" {
		delete(e, "label")
		delete(e, "fontSize")
	}
	p.put(id, e)
}

func (p *wirePainter) line(id string, x, y, w float64, color string, width float64) {
	p.put(id, Element{"type": "line", "x": round1(x), "y": round1(y), "points": []any{[]any{0.0, 0.0}, []any{round1(w), 0.0}}, "stroke": color, "strokeWidth": width})
}

func (p *wirePainter) text(id, text string, x, y, fs float64, color string) {
	p.put(id, Element{"type": "text", "x": round1(x), "y": round1(y), "text": text, "fontSize": fs, "stroke": color})
}

func (p *wirePainter) draw(n *wireNode, x, y, w, h float64) {
	id := n.ID
	if n.To != "" {
		p.links = append(p.links, n)
		p.anchor[id] = id
	}
	switch n.Kind {
	case "row":
		for i, kw := range n.widths(w) {
			k := n.kids[i]
			kh, dy := k.height(kw), 0.0
			if k.Kind == "card" || k.Kind == "column" { // cards side by side have the same height
				kh = h
			} else if !slices.ContainsFunc(n.kids, (*wireNode).tall) {
				dy = (h - kh) / 2
			}
			p.draw(k, x, y+dy, kw, kh)
			x += kw + wireGap
		}
	case "card", "column":
		pad := 0.0
		if n.Kind == "card" {
			pad = cardPad
			p.box(id, x, y, w, h, Element{"round": true, "stroke": wireSoft, "fill": "transparent"})
		} else if n.To != "" && len(n.kids) > 0 {
			p.anchor[id] = n.kids[0].ID
		}
		p.stack(n, x+pad, y+pad, w-2*pad, h-2*pad)
	case "heading", "text", "checkbox", "radio":
		p.text(id, wrapText(n.caption(), n.font(), w), x, y, n.font(), map[bool]string{true: "#1e1e1e", false: wireInk}[n.Kind == "heading"])
	case "link":
		p.text(id, wrapText(n.Label, n.font(), w), x, y, n.font(), "#1971c2")
	case "field", "textarea":
		e := Element{"label": n.Label, "align": "left", "labelColor": "#868e96"}
		if n.Kind == "textarea" {
			e["label"] = wrapText(n.Label, wireFont, w-20)
		}
		p.box(id, x, y, w, h, e)
	case "dropdown":
		p.box(id, x, y, w, h, Element{"shape": "dropdown", "label": n.Label, "align": "left", "labelColor": "#868e96"})
	case "button":
		e := Element{"label": n.Label, "round": true, "strokeWidth": 2.0}
		if n.Primary {
			e["fill"], e["fillStyle"], e["stroke"] = "#a5d8ff", "solid", "#1971c2"
		}
		if !p.narrow {
			w = min(w, max(n.natural(), n.W))
		}
		p.box(id, x, y, w, h, e)
	case "image":
		p.box(id, x, y, w, h, Element{"shape": "image", "stroke": wireSoft, "label": n.Label, "labelColor": wireInk})
	case "avatar":
		p.box(id, x, y, wireRow, wireRow, Element{"type": "ellipse", "label": n.Label, "fill": "#e9ecef", "fillStyle": "solid", "stroke": wireSoft, "labelColor": wireInk})
	case "divider":
		p.line(id, x, y+1, w, wireSoft, 1)
	case "list":
		for i, t := range n.Items {
			p.box(fmt.Sprintf("%s-%d", id, i+1), x, y+wireRow*float64(i), w, wireRow, Element{"label": t, "align": "left", "stroke": wireSoft, "labelColor": wireInk})
		}
		p.anchor[id] = id + "-1"
	case "tabs", "nav":
		cell := w / float64(len(n.Items))
		p.line(id, x, map[bool]float64{true: y, false: y + h}[n.Kind == "nav" && p.narrow], w, wireSoft, 1)
		for i, t := range n.Items {
			tw, th := textSize(t, wireFont)
			cx := x + cell*(float64(i)+0.5)
			if !p.narrow { // on a wide screen they line up on the left
				cx = x + tw/2
				x += tw + 28
			}
			color := "#868e96"
			if t == n.Active {
				color = "#1971c2"
				if n.Kind == "tabs" || !p.narrow {
					p.line(id+"-active", cx-tw/2, y+h, tw, color, 3)
				}
			}
			p.text(fmt.Sprintf("%s-%d", id, i+1), t, cx-tw/2, y+(h-th)/2, wireFont, color)
		}
		p.anchor[id] = id + "-1"
	case "table":
		p.table(n, x, y, w)
		p.anchor[id] = id + "-1-1"
	default:
		if strings.HasSuffix(n.Kind, "-chart") {
			rows := n.Items
			if len(rows) == 0 {
				rows = []string{"A | 4", "B | 7", "C | 5", "D | 9"}
			}
			p.put(id, Element{"type": "rect", "shape": n.Kind, "x": round1(x), "y": round1(y), "w": round1(w), "h": round1(h), "fontSize": 13.0,
				"label": strings.Join(append([]string{n.Label}, rows...), "\n")})
		}
	}
}

// stack puts the parts below each other; space takes the room left, the bottom bar (nav) goes to the foot of the screen.
func (p *wirePainter) stack(n *wireNode, x, y, w, h float64) {
	spare, spaces := h-n.stack(w), 0
	for i, k := range n.kids {
		if k.Kind == "space" {
			spaces++
		}
		if last := i == len(n.kids)-1; last && spaces == 0 && k.Kind == "nav" && p.narrow {
			y += spare
		}
		kh := k.height(w)
		p.draw(k, x, y, w, kh)
		y += kh + wireGap
		if k.Kind == "space" {
			total := 0
			for _, o := range n.kids {
				if o.Kind == "space" {
					total++
				}
			}
			y += max(spare, 0) / float64(total)
		}
	}
}

func (p *wirePainter) table(n *wireNode, x, y, w float64) {
	const fs, rh = 14.0, 34.0
	rows := make([][]string, len(n.Items))
	var need []float64
	for i, r := range n.Items {
		for j, c := range strings.Split(r, "|") {
			c = strings.TrimSpace(c)
			rows[i] = append(rows[i], c)
			if j == len(need) {
				need = append(need, 50)
			}
			tw, _ := textSize(c, fs)
			need[j] = max(need[j], tw+22)
		}
	}
	sum := 0.0
	for _, v := range need {
		sum += v
	}
	for i, r := range rows {
		cx := x
		for j, v := range need {
			e := Element{"align": "left", "fontSize": fs, "stroke": wireSoft, "labelColor": wireInk}
			if j < len(r) {
				e["label"] = r[j]
			}
			if i == 0 {
				e["fill"], e["fillStyle"] = "#e9ecef", "solid"
			}
			p.box(fmt.Sprintf("%s-%d-%d", n.ID, i+1, j+1), cx, y+rh*float64(i), w*v/sum, rh, e)
			cx += w * v / sum
		}
	}
}

func buildWireframe(in wireframeIn, existing []Element) ([]Op, []string, string, error) {
	gid := in.ID
	if gid == "" {
		gid = "wireframe"
	}
	if len(in.Screens) == 0 {
		return nil, nil, "", fmt.Errorf("at least one screen is required")
	}
	g := newGroupDraw(existing, gid, in.Style)
	index := map[string]int{}
	type screen struct {
		x, w, h float64
		dev     wireDevice
		root    *wireNode
	}
	list := make([]screen, len(in.Screens))
	for i, s := range in.Screens {
		if s.ID == "" {
			return nil, nil, "", fmt.Errorf("screen %d: id is required", i)
		}
		if _, dup := index[s.ID]; dup {
			return nil, nil, "", fmt.Errorf("screen id used twice: %q", s.ID)
		}
		index[s.ID] = i
		if s.Device == "" {
			s.Device = "phone"
		}
		dev, ok := wireDevices[s.Device]
		if !ok {
			return nil, nil, "", fmt.Errorf("screen %q: unknown device %q (phone, tablet, desktop, dialog)", s.ID, s.Device)
		}
		root, err := wireTree(s)
		if err != nil {
			return nil, nil, "", err
		}
		list[i] = screen{w: dev.w, h: math.Ceil(max(dev.minH, root.stack(dev.w-2*dev.pad)+dev.top+dev.bottom)), dev: dev, root: root}
	}

	// Arrows: to the next screen through the space between, to others below the screens. A track of its own for every turn.
	type link struct {
		from, to        int
		out, in, bottom int // track in the space of leaving and of arriving, track below (-1: none)
		above           int // a button with another part on its right leaves from below and enters the target from above: track at the top (-1: none)
		node            *wireNode
	}
	var links []link
	lanes := make([]int, len(list)+1) // lanes[i]: space left of screen i
	below, above := 0, 0
	var walk func(n *wireNode, from int, blocked bool) error
	walk = func(n *wireNode, from int, blocked bool) error {
		if n.To != "" {
			to, ok := index[n.To]
			if !ok || to == from {
				return fmt.Errorf("%s: to=%q must be the id of another screen", n.ID, n.To)
			}
			l := link{from: from, to: to, bottom: -1, above: -1, node: n}
			if blocked {
				l.above = above
				above++
			} else {
				l.out = lanes[from+1]
				lanes[from+1]++
			}
			if blocked || to != from+1 {
				l.in, l.bottom = lanes[to], below
				lanes[to]++
				below++
			}
			links = append(links, l)
		}
		for i, k := range n.kids {
			if err := walk(k, from, blocked || n.Kind == "row" && i < len(n.kids)-1); err != nil {
				return err
			}
		}
		return nil
	}
	for i := range list {
		if err := walk(list[i].root, i, false); err != nil {
			return nil, nil, "", err
		}
	}
	const lane, margin = 16.0, 34.0
	x, bottom := 0.0, 0.0
	for i := range list {
		if i > 0 {
			x += 2*margin + lane*float64(max(lanes[i]-1, 0))
		}
		list[i].x = x
		x += list[i].w
		bottom = max(bottom, list[i].h)
	}

	ox, oy := placeGroup(existing, gid, in.X, in.Y)
	if in.Y == nil && !g.old { // names of the screens above the frame
		oy += wireHead + lane*float64(above)
	}
	parts := &wirePainter{anchor: map[string]string{}}
	parts.put = g.put
	for i, s := range in.Screens {
		c := list[i]
		g.put(s.ID, Element{"type": "rect", "shape": c.dev.shape, "x": round1(ox + c.x), "y": round1(oy), "w": c.w, "h": c.h, "label": s.Title,
			"fontSize": 18.0, "fill": "#ffffff", "fillStyle": "solid", "stroke": "#343a40"})
		parts.narrow = c.w < 420
		parts.stack(c.root, ox+c.x+c.dev.pad, oy+c.dev.top, c.w-2*c.dev.pad, c.h-c.dev.top-c.dev.bottom)
	}
	if g.err != nil {
		return nil, nil, "", g.err
	}
	for _, l := range links {
		from := parts.anchor[l.node.ID]
		s, _ := shapeOf(g.elems[from])
		target := list[l.to]
		m1, m2 := s.x+s.w+arrowGap, ox+target.x-arrowGap
		arrive := ox + target.x - margin - lane*float64(l.in)
		if l.to > 0 { // tracks of a space are counted from left to right
			arrive = ox + list[l.to-1].x + list[l.to-1].w + margin + lane*float64(l.in)
		}
		under := oy + bottom + 30 + lane*float64(l.bottom)
		turn := ox + list[l.from].x + list[l.from].w + margin + lane*float64(l.out) // upright piece in the space of leaving
		e := Element{"type": "arrow", "from": from, "to": in.Screens[l.to].ID, "elbow": "x", "stroke": "#9c36b5",
			"x": m1, "y": round1(s.cy()), "points": []any{[]any{0.0, 0.0}, []any{round1(m2 - m1), round1(oy + target.h/2 - s.cy())}}}
		if l.above >= 0 {
			y1, y2 := s.y+s.h+arrowGap, oy-arrowGap
			e["elbow"], e["x"], e["y"] = "y", round1(s.cx()), round1(y1)
			e["via"] = []any{round1(under - y1), round1(arrive - s.cx()), round1(wireHead + lane*float64(l.above))}
			e["points"] = []any{[]any{0.0, 0.0}, []any{round1(ox + target.x + target.w/2 - s.cx()), round1(y2 - y1)}}
		} else if l.bottom < 0 {
			e["bend"] = math.Round((turn-m1)/(m2-m1)*1000) / 1000
		} else {
			e["via"] = []any{round1(turn - m1), round1(under - s.cy()), round1(m2 - arrive)}
		}
		g.put(l.node.ID+"-to-"+l.node.To, e)
	}
	if g.err != nil {
		return nil, nil, "", g.err
	}
	g.arrange(func(e Element) int { // arrows above the frame and behind the parts: they must not cross out the text of the button next to it
		switch {
		case isFrame(e):
			return 0
		case str(e, "type") == "arrow":
			return 1
		}
		return 2
	})
	ops, removed := g.ops()
	info := fmt.Sprintf("wireframe %q: %d screens, %d elements, %d transitions · area (%.0f, %.0f) → (%.0f, %.0f)",
		gid, len(list), len(g.order), len(links), ox, oy-wireHead-lane*float64(above), ox+x, oy+bottom+map[bool]float64{true: 30 + lane*float64(below), false: 0}[below > 0])
	return ops, g.touched, info + removed, nil
}

// ---------- writing the drawing to a group ----------

// groupDraw collects the elements of a drawing tool: checks for id clashes, keeps the wobble (seed), deletes what is gone.
type groupDraw struct {
	gid      string
	existing []Element
	byID     map[string]Element
	elems    map[string]Element
	rough    float64
	old      bool // the drawing was there already: it is being updated
	keep     map[string]bool
	puts     []Op
	order    []any
	touched  []string
	err      error
}

func newGroupDraw(existing []Element, gid, style string) *groupDraw {
	g := &groupDraw{gid: gid, existing: existing, byID: map[string]Element{}, elems: map[string]Element{}, rough: 1, keep: map[string]bool{}}
	if style == "clean" {
		g.rough = 0
	}
	for _, e := range existing {
		g.byID[str(e, "id")] = e
		g.old = g.old || str(e, "group") == gid
	}
	return g
}

func (g *groupDraw) put(id string, e Element) {
	old, ok := g.byID[id]
	switch {
	case g.err != nil:
		return
	case g.keep[id]:
		g.err = fmt.Errorf("id used twice: %q", id)
		return
	case ok && str(old, "group") != g.gid:
		g.err = fmt.Errorf("the id %q is used by another element on the board; give another id", id)
		return
	case ok && old["seed"] != nil:
		e["seed"] = old["seed"]
		if str(e, "shape") == "image" && isPicture(old) { // keep a picture put in the place of the image
			for _, k := range []string{"src", "svg"} {
				if old[k] != nil {
					e[k] = old[k]
				}
			}
		}
	}
	e["id"], e["group"] = id, g.gid
	if _, ok := e["roughness"]; !ok {
		e["roughness"] = g.rough
	}
	g.keep[id], g.elems[id] = true, e
	g.order, g.touched = append(g.order, id), append(g.touched, id)
	g.puts = append(g.puts, Op{"op": "put", "element": e})
}

// arrange orders the elements by layer (the smaller one behind); the order within a layer does not change.
func (g *groupDraw) arrange(layer func(Element) int) {
	slices.SortStableFunc(g.puts, func(a, b Op) int { return layer(a["element"].(Element)) - layer(b["element"].(Element)) })
	for i, op := range g.puts {
		g.order[i] = op["element"].(Element)["id"]
	}
}

func (g *groupDraw) ops() ([]Op, string) {
	ops, removed := dropOld(g.existing, g.gid, g.keep, g.puts)
	if g.old { // on an update new elements should stand in the right order too
		ids := []any{}
		for _, e := range g.existing {
			if str(e, "group") != g.gid {
				ids = append(ids, str(e, "id"))
			}
		}
		ops = append(ops, Op{"op": "order", "ids": append(ids, g.order...)})
	}
	return ops, removed
}
