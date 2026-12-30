package main

// pane.go: the editor of the project area: tabs with files, differences and steps of Claude; writing a file.

import (
	"encoding/json"
	"fmt"
	"image"
	"path"
	"slices"
	"strconv"
	"strings"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
)

type fileView struct {
	File    string       `json:"file"`
	Lines   []string     `json:"lines"`
	Changed [][2]int     `json:"changed"`
	Removed []*goneLines `json:"removed"`
	Blame   []blameRange `json:"blame"`
	Bin     bool         `json:"bin"`
	Cut     bool         `json:"cut"`
	Hash    string       `json:"hash"`
}

type tab struct {
	key, title string
	kind       byte // f file, d difference, s step of Claude
	path       string
	rev        string
	step       int
	lines      [2]int
	view       *fileView
	sheet      *sheet
	draft      *sheet // being written
	base       string // the hash of the file that the draft started from
	saved      int    // the version of the draft that is on the disk
	saving     bool
	closing    bool   // asks what to do with the draft
	note       string // loading, or what went wrong
	bad        bool
	loads      int
}

func (t *tab) dirty() bool { return t.draft != nil && t.draft.version != t.saved }

func (u *ui) addTab(t *tab) *tab {
	a := u.area
	a.timelineFocus = false
	i := slices.IndexFunc(a.tabs, func(x *tab) bool { return x.key == t.key })
	if i >= 0 {
		a.tabs[i].lines, t = t.lines, a.tabs[i]
	} else {
		a.tabs = append(a.tabs, t)
		if len(a.tabs) > mostTabs {
			if i := slices.IndexFunc(a.tabs, func(x *tab) bool { return x != t && x != a.active && !x.dirty() }); i >= 0 {
				a.tabs = slices.Delete(a.tabs, i, i+1)
			}
		}
	}
	a.active = t
	u.openChat(false)
	u.listOf("tabs:" + a.board).Position = layout.Position{First: slices.Index(a.tabs, t)}
	u.again = true
	return t
}

func (u *ui) openFile(file string, lines [2]int) {
	u.closeDeveloper()
	t := u.addTab(&tab{key: "f:" + file, title: path.Base(file), kind: 'f', path: file, lines: lines})
	if t.draft != nil {
		if lines[0] > 0 {
			t.draft.show = lines[0]
		}
		return
	}
	if t.sheet != nil && lines[0] > 0 {
		t.sheet.show, t.sheet.link = lines[0], lines
	}
	u.loadTab(t)
}

func (u *ui) openDiff(rev string) {
	title := tr("Changes")
	if rev != "" {
		title = "⎇ " + rev
	}
	u.loadTab(u.addTab(&tab{key: "d:" + rev, title: title, kind: 'd', rev: rev}))
}

// loadTab fetches what the tab shows; what is there stays until the answer comes.
func (u *ui) loadTab(t *tab) {
	a := u.area
	if t.loads++; t.sheet == nil {
		t.note, t.bad = tr("loading…"), false
	}
	n := t.loads
	done := func(err error) bool {
		if n != t.loads || t.draft != nil {
			return false
		}
		if t.note, t.bad = "", err != nil; err != nil {
			t.note, t.sheet = err.Error(), nil
		}
		return err == nil
	}
	switch t.kind {
	case 'f':
		v := new(fileView)
		u.fetch(a, "/file"+query("path", t.path), v, func(err error) {
			if done(err) {
				t.showFile(v)
			}
		})
	case 'd':
		v := new(struct {
			Text string
			Cut  bool
		})
		p := "/diff"
		if t.rev != "" {
			p += query("rev", t.rev)
		}
		u.fetch(a, p, v, func(err error) {
			if done(err) {
				t.showSheet(diffSheet(or(v.Text, tr("no changes")), v.Cut))
			}
		})
	case 's':
		v := new(stepView)
		u.fetch(a, "/step/"+strconv.Itoa(t.step), v, func(err error) {
			if done(err) {
				t.path = ""
				if v.Tool != "Read" {
					t.path = v.File
				}
				t.showSheet(v.sheet())
			}
		})
	}
}

// showSheet replaces the sheet; a reader stays where they were.
func (t *tab) showSheet(s *sheet) {
	if old := t.sheet; old != nil {
		s.x, s.y, s.show, s.ceiling = old.x, old.y, old.show, old.ceiling
		s.caret, s.other = s.clamp(old.caret), s.clamp(old.other)
		s.pressAt, s.clicks = old.pressAt, old.clicks
		if s.caret != old.caret || s.other != old.other {
			s.other = s.caret
		}
	}
	t.sheet = s
}

func (t *tab) showFile(v *fileView) {
	t.view = v
	if v.Bin {
		t.sheet, t.note = nil, tr("binary file: not shown")
		return
	}
	if old := t.sheet; old != nil && slices.Equal(old.lines, v.Lines) { // the same text, maybe other marks: keep the focus
		old.mark(v)
		return
	}
	s := newSheet(v.Lines)
	s.numbers, s.hash, s.cut, s.link = true, hashFiles.MatchString(v.File), v.Cut, t.lines
	s.mark(v)
	if t.sheet == nil {
		s.show = t.lines[0]
		if s.show == 0 { // the first change
			for n := range s.added {
				if s.show == 0 || n < s.show {
					s.show = n
				}
			}
			for n := range s.gone {
				if s.show == 0 || n < s.show {
					s.show = n
				}
			}
			s.show = max(0, s.show-1)
		}
	}
	t.showSheet(s)
}

// mark takes over who wrote the lines and what is not in git.
func (s *sheet) mark(v *fileView) {
	s.added, s.gone, s.blame = map[int]bool{}, map[int]*goneLines{}, v.Blame
	for _, r := range v.Changed {
		for n := r[0]; n <= r[1]; n++ {
			s.added[n] = true
		}
	}
	for _, g := range v.Removed {
		s.gone[g.Before] = g
	}
	s.owner = make([]int, len(s.lines))
	for i := range s.owner {
		s.owner[i] = -1
	}
	for i, b := range v.Blame {
		for n := max(1, b.From); n <= b.To && n <= len(s.owner); n++ {
			s.owner[n-1] = i
		}
	}
	s.rowsOf.version = -1
}

func diffSheet(text string, cut bool) *sheet {
	lines := strings.Split(text, "\n")
	if cut {
		lines = append(lines, tr("… shortened"))
	}
	s := newSheet(lines)
	for _, l := range lines {
		kind := byte(' ')
		switch {
		case strings.HasPrefix(l, "+++"), strings.HasPrefix(l, "---"), strings.HasPrefix(l, "diff "), strings.HasPrefix(l, "index "):
			kind = 'h'
		case strings.HasPrefix(l, "@@"):
			kind = '@'
		case l != "" && (l[0] == '+' || l[0] == '-'):
			kind = l[0]
		}
		s.kinds = append(s.kinds, kind)
	}
	return s
}

type stepView struct {
	Title, Tool, File, Old, New, Out, Text string
	Err                                    bool
}

func (v *stepView) sheet() *sheet {
	lines, kinds := []string{v.Title}, []byte{'h'}
	add := func(sign string, kind byte, text string) {
		if text == "" {
			return
		}
		for _, l := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
			lines, kinds = append(lines, sign+strings.TrimSuffix(l, "\r")), append(kinds, kind)
		}
	}
	add("-", '-', v.Old)
	add("+", '+', v.New)
	if v.Out != "" {
		if v.Err {
			add("", 'h', tr("✕ error"))
			add("", '-', v.Out)
		} else {
			add("", 'h', tr("output"))
			add("", ' ', v.Out)
		}
	}
	if len(lines) == 1 {
		add("", ' ', v.Text)
	}
	s := newSheet(lines)
	s.kinds = kinds
	return s
}

// ---------- writing ----------

func (t *tab) startDraft() {
	old := t.sheet
	d := newSheet(old.lines)
	d.numbers, d.edit, d.hash, d.link = true, true, old.hash, old.link
	d.caret, d.other = old.caret, old.other
	d.ceiling = old.topLine()
	t.draft, t.base, t.saved, t.note, t.closing = d, t.view.Hash, 0, "", false
}

func (t *tab) dropDraft() {
	t.sheet.ceiling = t.draft.topLine()
	t.draft, t.closing, t.note, t.bad = nil, false, "", false
}

func (u *ui) saveTab(t *tab, then func()) {
	if t.draft == nil || t.saving {
		return
	}
	d, version, text := t.draft, t.draft.version, t.draft.text()
	body, _ := json.Marshal(map[string]any{"text": text, "base": t.base})
	t.saving, t.note, t.bad = true, tr("saving…"), false
	a := u.area
	go func() {
		var now struct{ Hash string }
		err := u.c.put(boardPath(a.board, "/file"+query("path", t.path)), body, &now)
		u.mu.Lock()
		defer u.mu.Unlock()
		defer u.refresh()
		if t.saving = false; err != nil {
			t.note, t.bad, t.closing = err.Error(), true, false
			return
		}
		u.say(fmt.Sprintf(tr("%s is saved"), t.title))
		if t.note = ""; t.draft == d {
			if t.saved, t.base = version, now.Hash; d.version == version { // nothing was written meanwhile
				t.dropDraft()
			}
		}
		if u.area == a {
			u.soon(false)
			u.loadTab(t)
		}
		if then != nil {
			then()
		}
	}()
}

func (u *ui) closeTab(t *tab) {
	a := u.area
	i := slices.Index(a.tabs, t)
	if i < 0 {
		return
	}
	a.tabs = slices.Delete(a.tabs, i, i+1)
	if a.active == t {
		if a.active = nil; len(a.tabs) > 0 {
			a.active = a.tabs[len(a.tabs)-1]
			if a.active.draft == nil {
				u.loadTab(a.active)
			}
		}
	}
	u.again = true
}

// ---------- the pane ----------

func (u *ui) editorPane(gtx layout.Context) {
	a := u.area
	if a.active == nil || u.chatOpen || a.timelineFocus {
		return
	}
	w, y := int(u.paneWidth()), u.ceiling()
	x, h := u.size.X-int(u.right()), u.size.Y-y
	defer op.Offset(image.Pt(x, y)).Push(gtx.Ops).Pop()
	defer clip.Rect{Max: image.Pt(w, h)}.Push(gtx.Ops).Pop()
	paint.Fill(gtx.Ops, hex("#ffffff"))
	event.Op(gtx.Ops, &u.tags[14])
	pointer.CursorDefault.Add(gtx.Ops)

	// tabs
	tall := gtx.Dp(34)
	bar(gtx, 0, 0, w, tall, hex(softBack))
	var chosen, closed *tab
	at(gtx, 1, 0, func() {
		gtx := gtx
		gtx.Constraints = layout.Exact(image.Pt(w-tall, tall))
		defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
		l := u.listOf("tabs:" + a.board)
		l.Axis = layout.Horizontal
		l.Layout(gtx, len(a.tabs), func(gtx layout.Context, i int) layout.Dimensions {
			t := a.tabs[i]
			ink, back := greyInk, hex(softBack)
			if t == a.active {
				ink, back = codeInk, hex("#ffffff")
			}
			in := gtx
			in.Constraints = layout.Constraints{Max: image.Pt(gtx.Dp(170), tall)}
			m := op.Record(gtx.Ops)
			title := t.title
			if t.dirty() {
				title = "● " + title
			}
			d := u.label(in, title, 12, font.Normal, ink)
			body := m.Stop()
			n := gtx.Dp(18)
			size := image.Pt(d.Size.X+n+gtx.Dp(20), tall)
			hit, dim := u.button(gtx, "tab:"+t.key, or(t.path, t.title), size, back, back, func(gtx layout.Context) layout.Dimensions {
				if t == a.active {
					bar(gtx, 0, 0, size.X, gtx.Dp(2), hex(workspaceAccent))
				}
				bar(gtx, size.X-1, 0, size.X, tall, hex(softLine))
				at(gtx, gtx.Dp(10), (tall-d.Size.Y)/2, func() { body.Add(gtx.Ops) })
				return layout.Dimensions{Size: size}
			})
			if hit {
				chosen = t
			}
			at(gtx, size.X-n-gtx.Dp(6), (tall-n)/2, func() {
				if u.symbol(gtx, "close:"+t.key, "×", tr("Close the tab"), n) {
					closed = t
				}
			})
			return dim
		})
	})
	at(gtx, w-tall+gtx.Dp(3), gtx.Dp(3), func() {
		if u.symbol(gtx, "pane:hide", "⇥", tr("Close the editor"), gtx.Dp(28)) {
			a.active = nil
			u.again = true
		}
	})
	bar(gtx, 0, tall-1, w, tall, hex(softLine))
	t := a.active
	if t == nil {
		return
	}

	// file, state and buttons
	top := tall + gtx.Dp(34)
	at(gtx, 0, tall, func() { u.paneBar(gtx, t, w, gtx.Dp(34)) })
	bar(gtx, 0, top-1, w, top, hex("#eaeef2"))
	if t.closing || t.note != "" && t.bad {
		at(gtx, 0, top, func() {
			c := &column{u: u, gtx: gtx, w: w - gtx.Dp(24), y: gtx.Dp(8)}
			at(gtx, gtx.Dp(12), 0, func() {
				if t.closing {
					c.text(t.title+tr(" is not saved. What about your changes?"), 12.5, font.Normal, "#1e1e1e")
					switch c.pills(pill{id: "draft:save", text: tr("Save"), back: hex("#1f883d")}, pill{id: "draft:drop", text: tr("Throw away"), ink: "#cf222e"}, pill{id: "draft:stay", text: tr("Cancel")}) {
					case 0:
						u.saveTab(t, func() { u.closeTab(t) })
					case 1:
						u.closeTab(t)
					case 2:
						t.closing = false
					}
				} else {
					c.text(t.note, 12.5, font.Normal, "#cf222e")
				}
			})
			top += c.y + gtx.Dp(4)
		})
	}
	s := t.sheet
	if t.draft != nil {
		s = t.draft
	}
	if s != nil && h > top {
		var ev sheetEvent
		at(gtx, 1, top, func() { ev = u.layoutSheet(gtx, s, image.Pt(w-1, h-top)) })
		if ev.save {
			u.saveTab(t, nil)
		}
		if b := ev.blame; b != nil && b.Rev != "" {
			u.openDiff(b.Rev)
		} else if b != nil && b.Step > 0 {
			if i := slices.IndexFunc(a.events, func(e moment) bool { return e.Step == b.Step }); i >= 0 {
				u.pick(i)
			}
		}
	} else if s == nil && !t.bad {
		at(gtx, gtx.Dp(14), top+gtx.Dp(12), func() { u.para(gtx, t.note, 13, font.Normal, paleInk) })
	}
	bar(gtx, 0, 0, 1, h, hex(softLine))

	switch {
	case closed != nil && closed.dirty():
		a.active, closed.closing = closed, true
	case closed != nil:
		u.closeTab(closed)
	case chosen != nil && chosen != t:
		if a.active = chosen; chosen.draft == nil {
			u.loadTab(chosen)
		}
		u.again = true
	}
}

// paneBar: what is open, and how it is shown.
func (u *ui) paneBar(gtx layout.Context, t *tab, w, h int) {
	look := &u.look
	type act struct {
		id, text, hint string
		on, strong     bool
		do             func()
	}
	size := func(d float64) func() {
		return func() { look.Font = max(10, min(18, look.Font+d)) }
	}
	acts := []act{{"pane:wrap", "↩", tr("Wrap long lines"), look.Wrap, false, func() { look.Wrap = !look.Wrap }},
		{"pane:small", "A−", tr("Smaller text"), false, false, size(-1)}, {"pane:big", "A+", tr("Larger text"), false, false, size(1)}}
	if t.kind == 'f' && t.draft == nil {
		acts = append(acts, act{"pane:blame", tr("who"), tr("Who wrote the line, and when"), look.Blame, false, func() { look.Blame = !look.Blame }})
	}
	if t.kind == 'f' && t.draft == nil && t.sheet != nil && t.sheet.caret != t.sheet.other {
		acts = append(acts, act{"pane:ask", tr("? Ask"), tr("What are the selected lines, and why: commit, Claude's step, plan box, callers"), false, false, func() {
			a, b := t.sheet.span()
			lines := strconv.Itoa(a.line + 1)
			if b.line > a.line {
				lines += "-" + strconv.Itoa(b.line+1)
			}
			u.openAsk(&asking{file: t.path, lines: lines})
		}})
	}
	acts = append(acts, act{"pane:wide", "⤢", tr("Wide editor: the board stays as a strip on the left (double click on the left edge)"), look.wide, false, func() { look.wide = !look.wide }})
	text, ink := t.path, greyInk
	switch {
	case t.draft != nil:
		text, ink = tr("editing"), "#9a6700"
		if t.note != "" && !t.bad {
			text = t.note
		}
		acts = append(acts, act{"pane:cancel", tr("Cancel"), "", false, false, func() {
			if t.dirty() {
				t.closing = true
			} else {
				t.dropDraft()
				u.loadTab(t)
			}
		}}, act{"pane:save", tr("Save"), "Ctrl+S", false, true, func() { u.saveTab(t, nil) }})
	case t.kind == 'f' && t.sheet != nil && t.view != nil && !t.view.Cut:
		acts = append(acts, act{"pane:edit", tr("✎ Edit"), tr("Edit the file, Save writes it to disk"), false, false, func() {
			t.startDraft()
			u.focusSheet = t.draft
		}})
	case t.kind == 's' && t.path != "":
		acts = append(acts, act{"pane:file", tr("Open the file"), t.path, false, false, func() { u.openFile(t.path, [2]int{}) }})
	case t.view != nil && t.view.Cut:
		text = t.path + tr(" · very long: the rest is not shown")
	}
	x := w - gtx.Dp(8)
	var hit func()
	for i := len(acts) - 1; i >= 0; i-- {
		b := acts[i]
		free := gtx
		free.Constraints = layout.Constraints{Max: image.Pt(w, h)}
		back, c := hex("#ffffff"), greyInk
		if b.on {
			back, c = chosen, workspaceAccent
		} else if b.strong {
			back, c = green, "#ffffff"
		}
		m := op.Record(gtx.Ops)
		d := u.label(free, b.text, 12, font.Normal, c)
		body := m.Stop()
		n := image.Pt(d.Size.X+gtx.Dp(14), gtx.Dp(24))
		framed := b.id == "pane:edit" || b.id == "pane:cancel" || b.id == "pane:file" || b.id == "pane:ask"
		if framed || b.strong {
			n.X += gtx.Dp(6)
		}
		x -= n.X
		at(gtx, x, (h-n.Y)/2, func() {
			on, _ := u.button(gtx, b.id, b.hint, n, back, back, func(gtx layout.Context) layout.Dimensions {
				if !b.on && !b.strong && u.clickable(b.id).Hovered() {
					fill(gtx, image.Rectangle{Max: n}, 6, hex("#eaeef2"))
				}
				if framed {
					outlined(gtx, image.Rectangle{Max: n}, 6, 1, hex(softLine))
				}
				at(gtx, (n.X-d.Size.X)/2, (n.Y-d.Size.Y)/2, func() { body.Add(gtx.Ops) })
				return layout.Dimensions{Size: n}
			})
			if on {
				hit = b.do
			}
		})
		x -= gtx.Dp(2)
	}
	in := gtx
	in.Constraints = layout.Constraints{Max: image.Pt(max(0, x-gtx.Dp(18)), h)}
	if t.dirty() && text == tr("editing") {
		text = tr("● not saved")
	}
	at(gtx, gtx.Dp(12), gtx.Dp(8), func() { u.label(in, text, 12, font.Normal, ink) })
	if hit != nil {
		hit()
		u.keepLook()
		u.again = true
	}
	if s := u.focusSheet; s != nil { // it exists since the frame before
		gtx.Execute(key.FocusCmd{Tag: s})
		if u.focusSheet = nil; !gtx.Focused(s) {
			u.focusSheet, u.again = s, true
		}
	}
}

// grip is the left edge of the editor: drag it to make the editor wider, press it twice for as wide as possible.
func (u *ui) grip(gtx layout.Context) {
	if u.area.active == nil || u.chatOpen || u.area.timelineFocus {
		return
	}
	x, y, tag := u.size.X-int(u.right()), u.ceiling(), &u.tags[16]
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: tag, Kinds: pointer.Press | pointer.Drag | pointer.Release})
		if !ok {
			break
		}
		e, yes := ev.(pointer.Event)
		if !yes {
			continue
		}
		switch e.Kind {
		case pointer.Press:
			if e.Time-u.gripAt < doubleTap {
				u.look.wide = !u.look.wide
			}
			u.gripAt, u.gripX = e.Time, float64(x)-float64(e.Position.X)
		case pointer.Drag:
			if d := float64(e.Position.X) + u.gripX - float64(x); d > 2 || d < -2 {
				u.look.wide = false
				u.look.Width = (float64(u.size.X) - u.timeWidth() - float64(e.Position.X) - u.gripX) / u.scale
			}
		case pointer.Release:
			u.keepLook()
		}
		u.again = true
	}
	n := gtx.Dp(4)
	defer clip.Rect(image.Rect(x-n, y, x+n, u.size.Y)).Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, tag)
	pointer.CursorColResize.Add(gtx.Ops)
}
