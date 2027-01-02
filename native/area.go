package main

// area.go: the project area: a board whose project has a code folder looks like an editor. Here: what
// it knows, how it is loaded, where its panels lie, the bar at the top and the tree of files.

import (
	"encoding/json"
	"fmt"
	"image"
	"math"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

const (
	barHeight  = 40
	timeClosed = 34
	mostTabs   = 8
)

type fileChange struct {
	File    string `json:"file"`
	Added   int    `json:"added"`
	Deleted int    `json:"deleted"`
	New     bool   `json:"new"`
	Gone    bool   `json:"gone"`
	Bin     bool   `json:"bin"`
}

type fileList struct {
	Name    string       `json:"name"`
	Branch  string       `json:"branch"`
	Git     bool         `json:"git"`
	Changed []fileChange `json:"changed"`
	All     []string     `json:"all"`
	Linked  []string     `json:"linked"`
	Cut     bool         `json:"cut"`
}

// workspace is what the window knows about the project of one board. It stays while other boards are open: drafts must not get lost.
type workspace struct {
	board  string
	files  *fileList
	tree   []treeRow
	open   map[string]bool // folders
	tabs   []*tab
	active *tab
	timer  *time.Timer // reload everything soon
	quick  *time.Timer // reload the timeline soon

	events  []moment
	part    string // only the steps of the helper with this box (helpers.go)
	rows    []timeRow
	picked  int // in events, -1: now
	past    *scene
	pastIDs []string
	pastAt  string
	note    string // about the past picture

	code          *codeView
	last          string // the element whose code was opened
	timelineFocus bool   // compact layout: show activity instead of the editor/chat
}

// look is how the user likes to read. It is kept between sessions.
type look struct {
	Width float64 // of the editor, in dp; 0: a part of the window
	Font  float64
	Wrap  bool
	Blame bool

	SideClosed bool
	MoreStyle  bool              // the whole style panel is open
	Folded     map[string]bool   // projects whose boards are not listed
	ReadAloud  bool              // Anlat
	Invited    map[string]string // project → the day it was last asked to remember

	wide       bool // the editor takes nearly everything
	timeClosed bool
	hidden     map[string]bool // kinds of moments
	file       string
}

func newLook() look {
	return look{Font: 12.5, Wrap: true, hidden: map[string]bool{"read": true}}
}

// loadLook reads the settings of this window; none: the usual ones.
func (u *ui) loadLook() {
	dir, err := os.UserConfigDir()
	if err != nil {
		return
	}
	u.look.file = filepath.Join(dir, "Sketchback", "window.json")
	if b, err := os.ReadFile(u.look.file); err == nil {
		_ = json.Unmarshal(b, &u.look)
		u.look.Font = math.Max(10, math.Min(18, u.look.Font))
	}
}

func (u *ui) keepLook() {
	if u.look.file == "" {
		return
	}
	b, _ := json.Marshal(u.look)
	file := u.look.file
	go func() {
		_ = os.MkdirAll(filepath.Dir(file), 0o755)
		_ = os.WriteFile(file, b, 0o644)
	}()
}

// ---------- places ----------

// ceiling is where the board starts, below the bar of the project.
func (u *ui) ceiling() int {
	if u.area == nil {
		return int(workspaceHeaderHeight * u.scale)
	}
	return int((workspaceHeaderHeight + barHeight) * u.scale)
}

func (u *ui) timeWidth() float64 {
	switch {
	case u.area == nil:
		return 0
	case u.timelineFolded():
		return timeClosed * u.scale
	}
	return math.Max(timeClosed*u.scale, math.Min(float64(u.size.X)-u.side()-100*u.scale, math.Min(280*u.scale, math.Max(220*u.scale, float64(u.size.X)*0.18))))
}

// On smaller workspaces the timeline folds automatically. Opening it takes the
// place of the editor, without closing its tabs, drafts, or chat.
func (u *ui) compactTimeline() bool {
	return u.area != nil && float64(u.size.X)-u.side() < 1040*u.scale &&
		(u.chatOpen || u.area.active != nil)
}

func (u *ui) timelineFolded() bool {
	return u.area != nil && !u.area.timelineFocus && (u.look.timeClosed || u.compactTimeline())
}

func (u *ui) toggleTimeline() {
	if u.area == nil {
		return
	}
	u.keepMiddle(func() {
		if u.area.timelineFocus {
			u.area.timelineFocus = false
			u.look.timeClosed = true
		} else if u.compactTimeline() {
			u.area.timelineFocus = true
		} else {
			u.look.timeClosed = !u.look.timeClosed
		}
	})
	u.again = true
}

// paneWidth is the width of the chat, or of the editor that lies in the same place.
func (u *ui) paneWidth() float64 {
	if u.area == nil {
		if !u.chatOpen || u.brainOn {
			return 0
		}
		return math.Min(chatWidth*u.scale, float64(u.size.X)/2)
	}
	if u.area.timelineFocus || !u.chatOpen && u.area.active == nil {
		return 0
	}
	available := float64(u.size.X) - u.timeWidth() - u.side()
	most := math.Max(60*u.scale, available-math.Min(240*u.scale, available*0.30))
	least := math.Min(340*u.scale, most)
	want := math.Min(500*u.scale, float64(u.size.X)*0.3)
	if u.look.wide {
		want = most
	} else if u.look.Width > 0 {
		want = u.look.Width * u.scale
	}
	return math.Round(math.Min(most, math.Max(least, want)))
}

func (u *ui) mapOn() bool  { return u.area != nil && u.area.code != nil && u.area.code.on }
func (u *ui) pastOn() bool { return u.area != nil && u.area.past != nil && !u.mapOn() }

// boardHidden: the board cannot be edited now.
func (u *ui) boardHidden() bool { return u.mapOn() || u.pastOn() || u.brainOn }

// readOnly: the mouse only moves what is shown.
func (u *ui) readOnly() bool { return u.pastOn() || u.brainOn || u.play != nil }

// ---------- loading ----------

// tendArea makes the area of the open board, or takes up the one that it had.
func (u *ui) tendArea() {
	if u.doc == nil || u.doc.root == "" || u.brainOn || u.canvasOnly {
		u.area = nil
		return
	}
	if u.area != nil && u.area.board == u.doc.id {
		u.followSelection()
		return
	}
	a := u.areas[u.doc.id]
	if a == nil {
		a = &workspace{board: u.doc.id, open: map[string]bool{}, picked: -1}
		u.areas[u.doc.id] = a
	}
	u.area = a
	a.picked, a.past, a.pastAt, a.last = -1, nil, "", ""
	if a.code != nil {
		a.code.on = false
	}
	u.reloadArea()
}

// fetch gets something for the area in the background; then runs with the lock.
func (u *ui) fetch(a *workspace, path string, out any, then func(err error)) {
	go func() {
		err := u.c.get(boardPath(a.board, path), out)
		u.mu.Lock()
		defer u.mu.Unlock()
		then(err)
		u.refresh()
	}()
}

func (u *ui) reloadArea() {
	a := u.area
	if a == nil {
		return
	}
	u.loadTime()
	files := new(fileList)
	u.fetch(a, "/files", files, func(err error) {
		if err != nil {
			files = nil
		}
		a.files = files
		if files != nil {
			for _, c := range files.Changed {
				for d := path.Dir(c.File); d != "."; d = path.Dir(d) {
					if _, known := a.open[d]; !known {
						a.open[d] = true
					}
				}
			}
		}
		a.plant()
	})
	if t := a.active; t != nil && t.draft == nil && (t.kind == 'f' || t.kind == 'd' && t.rev == "") {
		u.loadTab(t)
	}
	if u.mapOn() {
		u.loadCode()
	}
}

// soon reloads when things have calmed down; quick: only the timeline.
func (u *ui) soon(quick bool) {
	a := u.area
	if a == nil {
		return
	}
	t, wait, f := &a.timer, 500*time.Millisecond, u.reloadArea
	if quick {
		t, wait, f = &a.quick, 800*time.Millisecond, u.loadTime
	}
	if *t != nil {
		(*t).Stop()
	}
	*t = time.AfterFunc(wait, func() {
		u.mu.Lock()
		defer u.mu.Unlock()
		if u.area == a {
			f()
		}
	})
}

// areaHeard takes the events of the server that concern the project.
func (u *ui) areaHeard(ev serverEvent) {
	if u.area == nil || u.area.board != ev.Board {
		return
	}
	switch {
	case ev.Type == "ops":
		u.soon(true)
	case ev.Type == "timeline", ev.Type == "chat" && (ev.Kind == "tool" || ev.Kind == "done"):
		u.soon(false)
	}
}

// followSelection opens the code that the selected element belongs to.
func (u *ui) followSelection() {
	a := u.area
	if u.busy() || u.boardHidden() {
		return
	}
	id := ""
	if len(u.sel) == 1 {
		for id = range u.sel {
		}
	}
	if id == a.last {
		return
	}
	a.last = id
	e := u.doc.find(id)
	if e == nil {
		return
	}
	link, _ := e.raw["code"].(map[string]any)
	file, _ := link["file"].(string)
	if file == "" {
		return
	}
	var lines [2]int
	if l, _ := link["lines"].([]any); len(l) == 2 {
		x, _ := l[0].(float64)
		y, _ := l[1].(float64)
		lines = [2]int{int(x), int(y)}
	}
	u.openFile(file, lines)
	r := u.onScreen(e.bounds(u.measure))
	if over := r.Max.X + int(20*u.scale) - (u.size.X - int(u.right())); over > 0 { // do not cover it
		u.view.x -= float64(max(0, min(over, r.Min.X-int(u.side()+20*u.scale))))
	}
}

// ---------- the bar at the top ----------

func (u *ui) claudeState() string {
	t := u.taskOn(u.doc.id)
	switch {
	case t == nil && u.settings == nil:
		return tr("checking…")
	case t == nil && !u.aiConnected():
		return tr("not connected")
	case t == nil:
		return tr("ready")
	case len(t.Perms) > 0:
		return tr("waiting for permission")
	}
	return tr("working · ") + longPath.ReplaceAllString(or(t.Step, tr("started")), "$1")
}

func (u *ui) topBar(gtx layout.Context) {
	a, h := u.area, gtx.Dp(barHeight)
	defer op.Offset(image.Pt(0, gtx.Dp(workspaceHeaderHeight))).Push(gtx.Ops).Pop()
	defer clip.Rect{Max: image.Pt(u.size.X, h)}.Push(gtx.Ops).Pop()
	paint.Fill(gtx.Ops, hex("#f8f8fa"))
	bar(gtx, 0, h-1, u.size.X, h, hex(workspaceBorder))
	event.Op(gtx.Ops, &u.tags[12])
	pointer.CursorDefault.Add(gtx.Ops)
	x := gtx.Dp(14)
	word := func(s string, size unit.Sp, w font.Weight, ink string, most int) {
		in := gtx
		in.Constraints = layout.Constraints{Max: image.Pt(max(0, most), h)}
		m := op.Record(gtx.Ops)
		d := u.label(in, s, size, w, ink)
		body := m.Stop()
		at(gtx, x, (h-d.Size.Y)/2, func() { body.Add(gtx.Ops) })
		x += d.Size.X
	}
	name, git := u.doc.project, ""
	if f := a.files; f != nil {
		name, git = f.Name, fmt.Sprintf(tr("%d changes"), len(f.Changed))
		if f.Branch != "" {
			git = "⎇ " + f.Branch + " · " + git
		}
	}
	word(name, 14, font.SemiBold, workspaceInk, min(gtx.Dp(200), u.size.X/5))
	x += gtx.Dp(14)
	if u.size.X >= gtx.Dp(950) {
		word(git, 12, font.Normal, muted, gtx.Dp(260))
		x += gtx.Dp(24)
	}
	diff := a.active != nil && a.active.kind == 'd' && a.active.rev == "" && !u.chatOpen
	for i, t := range []struct {
		id, text, hint string
		on             bool
	}{{"area:board", tr("Board"), "", !diff && !u.mapOn()}, {"area:map", tr("Code map"), tr("Files, HTTP paths, data and how outside services connect"), u.mapOn()}, {"area:diff", tr("Changes"), tr("What changed since the last commit"), diff}} {
		ink := muted
		if t.on || u.clickable(t.id).Hovered() {
			ink = workspaceAccent
		}
		m := op.Record(gtx.Ops)
		free := gtx
		free.Constraints.Min = image.Point{}
		d := u.label(free, t.text, 13, font.Normal, ink)
		body := m.Stop()
		size := image.Pt(d.Size.X+gtx.Dp(24), h)
		at(gtx, x, 0, func() {
			hit, _ := u.button(gtx, t.id, t.hint, size, hex("#f8f8fa"), hover, func(gtx layout.Context) layout.Dimensions {
				at(gtx, gtx.Dp(12), (h-d.Size.Y)/2, func() { body.Add(gtx.Ops) })
				if t.on {
					bar(gtx, 0, h-gtx.Dp(3), size.X, h, hex(workspaceAccent))
				}
				return layout.Dimensions{Size: size}
			})
			if hit {
				switch i {
				case 0:
					a.active = nil
					u.showCode(false)
				case 1:
					u.showCode(true)
				case 2:
					u.openDiff("")
				}
				u.again = true
			}
		})
		x += size.X + gtx.Dp(2)
	}
	// Claude at the end
	state := "✦ Claude · " + u.claudeState()
	m := op.Record(gtx.Ops)
	in := gtx
	in.Constraints = layout.Constraints{Max: image.Pt(max(gtx.Dp(60), min(gtx.Dp(340), u.size.X-x-gtx.Dp(60))), h)}
	d := u.label(in, state, 12, font.Normal, workspaceInk)
	body := m.Stop()
	size := image.Pt(d.Size.X+gtx.Dp(20), gtx.Dp(26))
	at(gtx, u.size.X-size.X-gtx.Dp(14), (h-size.Y)/2, func() {
		hit, _ := u.button(gtx, "area:claude", tr("Chat with Claude"), size, hex("#ffffff"), hover, func(gtx layout.Context) layout.Dimensions {
			edge := workspaceBorder
			if u.clickable("area:claude").Hovered() {
				edge = workspaceAccent
			}
			outlined(gtx, image.Rectangle{Max: size}, 6, 1, hex(edge))
			at(gtx, gtx.Dp(10), (size.Y-d.Size.Y)/2, func() { body.Add(gtx.Ops) })
			return layout.Dimensions{Size: size}
		})
		if hit {
			u.openChat(!u.chatOpen || a.timelineFocus)
		}
	})
}

// ---------- the tree of files ----------

type treeRow struct {
	path, name string
	depth      int
	dir, dirty bool
	linked     bool
	change     *fileChange
}

// plant lists the rows of the tree: open folders with what is in them.
func (a *workspace) plant() {
	a.tree = nil
	if a.files == nil {
		return
	}
	type folder struct {
		dirs  map[string]*folder
		files []string
		dirty bool
	}
	root := &folder{dirs: map[string]*folder{}}
	changed := map[string]*fileChange{}
	all := slices.Clone(a.files.All)
	for i := range a.files.Changed {
		c := &a.files.Changed[i]
		changed[c.File] = c
		all = append(all, c.File)
	}
	slices.Sort(all)
	for _, f := range slices.Compact(all) {
		d := root
		parts := strings.Split(f, "/")
		for _, p := range parts[:len(parts)-1] {
			sub := d.dirs[p]
			if sub == nil {
				sub = &folder{dirs: map[string]*folder{}}
				d.dirs[p] = sub
			}
			if d = sub; changed[f] != nil {
				d.dirty = true
			}
		}
		d.files = append(d.files, f)
	}
	var walk func(d *folder, at string, depth int)
	walk = func(d *folder, at string, depth int) {
		names := make([]string, 0, len(d.dirs))
		for n := range d.dirs {
			names = append(names, n)
		}
		slices.Sort(names)
		for _, n := range names {
			p := path.Join(at, n)
			a.tree = append(a.tree, treeRow{path: p, name: n, depth: depth, dir: true, dirty: d.dirs[n].dirty})
			if a.open[p] {
				walk(d.dirs[n], p, depth+1)
			}
		}
		for _, f := range d.files {
			a.tree = append(a.tree, treeRow{path: f, name: path.Base(f), depth: depth, change: changed[f], linked: slices.Contains(a.files.Linked, f)})
		}
	}
	walk(root, "", 0)
	if a.files.Cut {
		a.tree = append(a.tree, treeRow{name: tr("… there are more files")})
	}
}

// explorer lays out the tree at the top of the sidebar and tells how high it is.
func (u *ui) explorer(gtx layout.Context, w, most int) int {
	a := u.area
	if a.files == nil {
		return 0
	}
	head, line := gtx.Dp(28), gtx.Dp(22)
	title := tr("FILES")
	if !a.files.Git {
		title += tr(" · no git")
	}
	in := gtx
	in.Constraints = layout.Constraints{Max: image.Pt(w-gtx.Dp(28), head)}
	at(gtx, gtx.Dp(14), gtx.Dp(8), func() { u.label(in, title, 11, font.SemiBold, greyInk) })
	h := min(most-head, len(a.tree)*line+gtx.Dp(6))
	toggle := ""
	at(gtx, 0, head, func() {
		gtx := gtx
		gtx.Constraints = layout.Exact(image.Pt(w, h))
		defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
		u.listOf("tree:"+a.board).Layout(gtx, len(a.tree), func(gtx layout.Context, i int) layout.Dimensions {
			r := &a.tree[i]
			size := image.Pt(w, line)
			back := hex("#f8f8fa")
			if t := a.active; t != nil && !r.dir && t.path == r.path && r.path != "" {
				back = hex("#ddf4ff")
			}
			hit, d := u.button(gtx, "file:"+r.path, "", size, back, hover, func(gtx layout.Context) layout.Dimensions {
				if back != hex("#ddf4ff") && u.clickable("file:"+r.path).Hovered() {
					bar(gtx, 0, 0, w, line, hex("#eaeef2"))
				}
				u.treeRow(gtx, r, w, line)
				return layout.Dimensions{Size: size}
			})
			if hit && r.dir {
				toggle = r.path
			} else if hit && r.path != "" && (r.change == nil || !r.change.Gone) {
				u.openFile(r.path, [2]int{})
			}
			return d
		})
	})
	if toggle != "" {
		a.open[toggle] = !a.open[toggle]
		a.plant()
		u.again = true
	}
	bar(gtx, 0, head+h, w, head+h+1, hex(softLine))
	return head + h + gtx.Dp(4)
}

func (u *ui) treeRow(gtx layout.Context, r *treeRow, w, h int) {
	x := gtx.Dp(unit.Dp(8 + r.depth*12))
	word := func(s string, size unit.Sp, ink string) {
		in := gtx
		in.Constraints = layout.Constraints{Max: image.Pt(max(0, w-x-gtx.Dp(6)), h)}
		m := op.Record(gtx.Ops)
		d := u.write(in, s, size, codeFont, ink, 1)
		body := m.Stop()
		at(gtx, x, (h-d.Size.Y)/2, func() { body.Add(gtx.Ops) })
		x += d.Size.X
	}
	if r.dir {
		ink, sign := greyInk, "▸ "
		if r.dirty {
			ink = "#9a6700"
		}
		if u.area.open[r.path] {
			sign = "▾ "
		}
		word(sign+r.name, 12.5, ink)
		return
	}
	mark, ink, markInk := "", codeInk, "#9a6700"
	if c := r.change; c != nil {
		switch {
		case c.Gone:
			mark, ink, markInk = "D", "#cf222e", "#cf222e"
		case c.New:
			mark, markInk = "A", "#1a7f37"
		default:
			mark = "M"
		}
	}
	left := x
	word(mark, 12.5, markInk)
	x = left + gtx.Dp(14)
	from := x
	word(r.name, 12.5, ink)
	if mark == "D" {
		bar(gtx, from, h/2, x, h/2+1, hex("#cf222e"))
	}
	if r.linked {
		x += gtx.Dp(4)
		word("◆", 9, "#0969da")
	}
	if c := r.change; c != nil && !c.Bin && x < w-gtx.Dp(30) {
		n := ""
		if c.Added > 0 {
			n = fmt.Sprintf("+%d", c.Added)
		}
		if c.Deleted > 0 {
			n = strings.TrimSpace(fmt.Sprintf("%s −%d", n, c.Deleted))
		}
		x += gtx.Dp(8)
		word(n, 11, map[bool]string{true: "#1a7f37", false: greyInk}[c.New])
	}
}

// ---------- small things ----------

func query(kv ...string) string {
	v := url.Values{}
	for i := 0; i < len(kv); i += 2 {
		v.Set(kv[i], kv[i+1])
	}
	return "?" + v.Encode()
}

func clock(t time.Time) string { return t.Local().Format("15:04") }

func ago(t, now time.Time) string {
	s := now.Sub(t).Seconds()
	round := func(v float64) int { return int(math.Round(v)) }
	switch {
	case s < 3600:
		return fmt.Sprintf("%ddk", max(1, round(s/60)))
	case s < 86400:
		return fmt.Sprintf("%dsa", round(s/3600))
	case s < 86400*60:
		return fmt.Sprintf("%dg", round(s/86400))
	}
	return fmt.Sprintf("%day", round(s/86400/30))
}
