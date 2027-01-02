package main

// developer.go: the page behind "Settings" in the list at the left: how Claude and the brain work (saved on the server), and what
// the server measures (/api/dev): memory, what was learned from the user, how Claude uses its tools, the very text Claude gets,
// tokens, the last tool calls. The server is asked only while the page is open.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

// developer is the open page.
type developer struct {
	tab     string
	wake    chan struct{}
	problem string    // why the server does not answer
	at      time.Time // of the last answer
	open    map[string]bool

	status  *devStatus
	signals *devSignals
	harness *devHarness
	prompt  *devPrompt

	// settings: as the server has them, and as chosen here until "Save"
	saved                                          *devSettings
	model, effort                                  string
	suggest, pencil, flow, visit, helpers, updates bool
	note                                           string
	bad                                            bool
	backup                                         backupSection // acts at once, "Save" has nothing to do with it

	// what Claude sees
	source, project string
	want, shown     string // the question whose answer is wanted and the one whose answer is shown
	text            string
}

var devTabs = [][2]string{{"settings", "Settings"}, {"status", "Status"}, {"signals", "Learning"}, {"harness", "Harness"}, {"context", "What Claude sees"}, {"tokens", "Tokens"}, {"log", "Log"}}

type devCall struct {
	Time   time.Time `json:"time"`
	Viewer string    `json:"viewer"`
	Tool   string    `json:"tool"`
	Target string    `json:"target"`
	Input  string    `json:"input"`
	Result string    `json:"result"`
	In     int64     `json:"in"`
	Out    int64     `json:"out"`
	Image  int64     `json:"image"`
	Ms     int64     `json:"ms"`
	Failed bool      `json:"failed"`
}

// devSpent is what a request, or a day, cost.
type devSpent struct {
	Time       time.Time `json:"time"`
	Board      string    `json:"board"`
	Request    string    `json:"request"`
	Effort     string    `json:"effort"`
	Rounds     int64     `json:"rounds"`
	Ms         int64     `json:"ms"`
	Error      string    `json:"error"`
	Day        string    `json:"day"`
	Runs       int64     `json:"runs"`
	Model      string    `json:"model"`
	Input      int64     `json:"input"`
	CacheRead  int64     `json:"cache_read"`
	CacheWrite int64     `json:"cache_write"`
	Output     int64     `json:"output"`
	Cost       float64   `json:"cost"`
}

type devStatus struct {
	RAM        int64     `json:"ram"`
	RAMBudget  int64     `json:"ram_budget"`
	Heap       int64     `json:"heap"`
	Goroutines int       `json:"goroutines"`
	Started    time.Time `json:"started"`
	Go         string    `json:"go"`
	DataDir    string    `json:"data_dir"`
	Tabs       int       `json:"tabs"`
	Open       []string  `json:"open"`
	Sessions   int       `json:"sessions"`
	Projects   int       `json:"projects"`
	Boards     int       `json:"boards"`
	Elements   int       `json:"elements"`
	Pending    []struct {
		Kind string `json:"kind"`
		ID   string `json:"id"`
	} `json:"pending"`
	Calls []devCall  `json:"calls"`
	Runs  []devSpent `json:"runs"`
	Usage []devSpent `json:"usage"`
}

type devSignals struct {
	Signals     []devSignal `json:"signals"`
	Skills      []devSkill  `json:"skills"`
	Corrections int         `json:"corrections"`
	Boards      int         `json:"boards"`
	Needed      int         `json:"needed"`
	Ready       bool        `json:"ready"`
}

type devSignal struct {
	ID      string       `json:"id"`
	Time    time.Time    `json:"time"`
	Kind    string       `json:"kind"`
	Board   string       `json:"board"`
	Project string       `json:"project"`
	Items   []devChanged `json:"items"`
	More    int          `json:"more"`
	Before  string       `json:"before"`
	After   string       `json:"after"`
}

type devChanged struct {
	ID    string         `json:"id"`
	What  string         `json:"what"`
	Op    string         `json:"op"`
	Yours bool           `json:"yours"`
	From  map[string]any `json:"from"`
	To    map[string]any `json:"to"`
}

type devSkillText struct {
	Name     string   `json:"name"`
	When     string   `json:"when"`
	Steps    []string `json:"steps"`
	Evidence []string `json:"evidence"`
}

type devSkill struct {
	devSkillText
	ID        string        `json:"id"`
	Home      string        `json:"home"`
	Confirmed *time.Time    `json:"confirmed"`
	Draft     *devSkillText `json:"draft"`
	Weak      bool          `json:"weak"`
	Uses      []any         `json:"uses"`
	Good      int           `json:"good"`
	Bad       int           `json:"bad"`
}

type devToolUse struct {
	Calls  int64 `json:"calls"`
	Failed int64 `json:"failed"`
	Warned int64 `json:"warned"`
	Ms     int64 `json:"ms"`
	MaxMs  int64 `json:"max_ms"`
	In     int64 `json:"in"`
	Out    int64 `json:"out"`
	Images int64 `json:"images"`
}

type devHarness struct {
	Days []struct {
		Day        string                `json:"day"`
		Tools      map[string]devToolUse `json:"tools"`
		Drew       int                   `json:"drew"`
		BrainFirst int                   `json:"brain_first"`
		Mapped     int                   `json:"mapped"`
		Wasted     int                   `json:"wasted"`
	} `json:"days"`
	Texts []struct {
		Name  string `json:"name"`
		Chars int    `json:"chars"`
		Limit int    `json:"limit"`
	} `json:"texts"`
	Schemas  int `json:"schemas"`
	Tools    int `json:"tools"`
	Brain    int `json:"brain"`
	BrainMax int `json:"brain_max"`
}

type devPrompt struct {
	MCP    string `json:"mcp"`
	Chat   string `json:"chat"`
	Map    string `json:"map"`
	Review string `json:"review"`
	Tools  []struct {
		Name   string         `json:"name"`
		Desc   string         `json:"desc"`
		Schema map[string]any `json:"schema"`
	} `json:"tools"`
}

type devTuning struct {
	NoSuggest    bool  `json:"no_suggest"`
	NoPencil     bool  `json:"no_pencil"`
	NoFlow       bool  `json:"no_flow"`
	NoHelpers    bool  `json:"no_helpers"`
	NoUpdates    bool  `json:"no_updates"`
	RecallDays   []int `json:"recall_days"`
	RecallRound  int   `json:"recall_round"`
	RecallInvite bool  `json:"recall_invite"`
	FadeDays     int   `json:"fade_days"`
	ArchiveDays  int   `json:"archive_days"`
}

type devSettings struct {
	KeySource string          `json:"key_source"`
	Model     string          `json:"model"`
	Effort    string          `json:"effort"`
	Models    []string        `json:"models"`
	Efforts   []string        `json:"efforts"`
	Language  string          `json:"language"`
	Languages []string        `json:"languages"`
	Tuning    json.RawMessage `json:"tuning"` // whole, so that what this page does not show is sent back unchanged
	Defaults  json.RawMessage `json:"defaults"`
}

// ---------- open, close, ask the server ----------

func (u *ui) openDeveloper() {
	if u.dev != nil {
		return
	}
	u.endAction()
	u.finishTyping()
	u.closeCard()
	u.stopTour()
	u.dev = &developer{tab: devTabs[0][0], wake: make(chan struct{}, 1), open: map[string]bool{}, source: "brain"}
	u.again = true
	go u.watchServer(u.dev)
	go u.loadBackup(u.dev)
}

func (u *ui) closeDeveloper() {
	d := u.dev
	if d == nil {
		return
	}
	u.dev, u.sure, u.again = nil, "", true
	mine := func(id string) bool { return strings.HasPrefix(id, "dev:") }
	for id := range u.editors {
		if mine(id) {
			delete(u.editors, id)
		}
	}
	for id := range u.clicks {
		if mine(id) {
			delete(u.clicks, id)
		}
	}
	for id := range u.scrolls {
		if mine(id) {
			delete(u.scrolls, id)
		}
	}
	d.poke()
}

// poke asks the server now and not at the next beat.
func (d *developer) poke() {
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// watchServer keeps the open tab up to date until the page is closed.
func (u *ui) watchServer(d *developer) {
	for {
		u.mu.Lock()
		open, tab, hwnd := u.dev == d, d.tab, u.hwnd
		u.mu.Unlock()
		if !open {
			return
		}
		if !minimized(hwnd) {
			u.askServer(d, tab)
		}
		select {
		case <-d.wake:
		case <-time.After(2 * time.Second):
		}
	}
}

func minimized(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	v, _, _ := isIconic.Call(hwnd)
	return v != 0
}

func (u *ui) askServer(d *developer, tab string) {
	u.mu.Lock()
	once := tab == "settings" && d.saved != nil || tab == "context" && d.prompt != nil
	if d.problem != "" {
		once = false // it may be another version now, and the page must notice that it is back
	}
	u.mu.Unlock()
	if once {
		return
	}
	var err error
	var take func()
	switch tab {
	case "settings":
		v := new(devSettings)
		err, take = u.c.get("/api/settings", v), func() {
			if d.saved == nil { // choices that are not saved yet stay
				u.fillSettings(v)
			}
		}
	case "signals":
		v := new(devSignals)
		err, take = u.c.get("/api/dev/signals", v), func() { d.signals = v }
	case "harness":
		v := new(devHarness)
		err, take = u.c.get("/api/dev/harness", v), func() { d.harness = v }
	case "context":
		v := new(devPrompt)
		err, take = u.c.get("/api/dev/prompt", v), func() { d.prompt, d.shown = v, "" }
	default:
		v := new(devStatus)
		err, take = u.c.get("/api/dev", v), func() { d.status = v }
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.dev != d {
		return
	}
	if d.problem = ""; err != nil {
		d.problem = tr("The server does not answer; this page recovers by itself once it does. (") + err.Error() + ")"
	} else {
		d.at = time.Now()
		take()
	}
	u.refresh()
}

// ---------- the page ----------

func (u *ui) developerPage(gtx layout.Context) {
	d := u.dev
	if d == nil {
		return
	}
	x := int(u.side())
	size := image.Pt(u.size.X-x, u.size.Y-u.ceiling())
	defer op.Offset(image.Pt(x, u.ceiling())).Push(gtx.Ops).Pop()
	defer clip.Rect(image.Rectangle{Max: size}).Push(gtx.Ops).Pop()
	paint.Fill(gtx.Ops, hex("#f8f8fa"))
	event.Op(gtx.Ops, &u.tags[26])
	pointer.CursorDefault.Add(gtx.Ops)
	pad := gtx.Dp(24)
	navWidth := 0
	if size.X >= gtx.Dp(650) {
		navWidth = gtx.Dp(216)
	}
	w := max(gtx.Dp(120), min(size.X-navWidth-2*pad, gtx.Dp(1080)))
	head := &column{u: u, gtx: gtx, w: w, y: gtx.Dp(14)}
	closed := false
	selectTab := func(i int) {
		if i >= 0 && devTabs[i][0] != d.tab {
			d.tab, u.sure = devTabs[i][0], ""
			d.poke()
		}
	}
	if navWidth > 0 {
		fill(gtx, image.Rect(0, 0, navWidth, size.Y), 0, hex("#ffffff"))
		bar(gtx, navWidth-1, 0, navWidth, size.Y, hex(workspaceBorder))
		at(gtx, gtx.Dp(16), gtx.Dp(18), func() {
			c := &column{u: u, gtx: gtx, w: navWidth - gtx.Dp(32)}
			c.text(tr("Settings"), 18, font.Bold, workspaceInk)
			c.gap(12)
			for i, t := range devTabs {
				c.item(func(in layout.Context) layout.Dimensions {
					back, ink := color0, workspaceInk
					if d.tab == t[0] {
						back, ink = chosen, workspaceAccent
					}
					size := image.Pt(c.w, in.Dp(36))
					hit, dim := u.button(in, "dev:tab:"+t[0], "", size, back, hover, func(in layout.Context) layout.Dimensions {
						at(in, in.Dp(12), in.Dp(9), func() { u.label(in, tr(t[1]), 13, font.Medium, ink) })
						return layout.Dimensions{Size: size}
					})
					if hit {
						selectTab(i)
					}
					return dim
				})
				c.gap(4)
			}
		})
	}
	at(gtx, navWidth+pad, 0, func() {
		closed = head.head(tr("Settings and status"), workspaceInk, "dev:close")
		if navWidth == 0 {
			var ps []pill
			for _, t := range devTabs {
				ps = append(ps, pill{id: "dev:tab:" + t[0], text: tr(t[1]), on: d.tab == t[0]})
			}
			selectTab(head.pills(ps...))
		}
		if d.problem != "" {
			head.box(hex("#fff5f5"), "#ffc9c9", 8, func(c *column) { c.text(d.problem, 12.5, font.Normal, "#c92a2a") })
		}
	})
	if closed {
		u.closeDeveloper()
		return
	}
	paint.FillShape(gtx.Ops, hex("#ececf1"), clip.Rect(image.Rect(navWidth, head.y, size.X, head.y+max(1, gtx.Dp(1)))).Op())
	rows := u.developerRows(d)
	if len(rows) == 0 && d.problem == "" {
		rows = append(rows, func(c *column) { c.text(tr("Asking…"), 13, font.Normal, muted) })
	}
	at(gtx, navWidth, head.y+gtx.Dp(1), func() {
		gtx := gtx
		gtx.Constraints = layout.Exact(image.Pt(size.X-navWidth, max(0, size.Y-head.y-gtx.Dp(1))))
		paint.FillShape(gtx.Ops, hex("#ffffff"), clip.Rect{Max: gtx.Constraints.Max}.Op())
		u.listOf("dev:"+d.tab).Layout(gtx, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
			c := &column{u: u, gtx: gtx, w: w}
			if i == 0 {
				c.y = gtx.Dp(10)
			}
			at(gtx, pad, 0, func() { rows[i](c) })
			if i == len(rows)-1 {
				c.y += gtx.Dp(24)
			}
			return layout.Dimensions{Size: image.Pt(size.X-navWidth, c.y)}
		})
	})
}

// developerRows are the parts of the open tab; only the ones in sight are laid out.
func (u *ui) developerRows(d *developer) []func(*column) {
	switch {
	case d.tab == "settings" && d.saved != nil:
		return []func(*column){u.settingsForm}
	case d.tab == "status" && d.status != nil:
		return u.statusRows(d)
	case d.tab == "signals" && d.signals != nil:
		return u.signalRows(d)
	case d.tab == "harness" && d.harness != nil:
		return harnessRows(d.harness)
	case d.tab == "context" && d.prompt != nil:
		return u.contextRows(d)
	case d.tab == "tokens" && d.status != nil:
		return tokenRows(d.status)
	case d.tab == "log" && d.status != nil:
		return u.logRows(d)
	}
	return nil
}

// ---------- parts of a page ----------

func devHeading(s, note string) func(*column) {
	return func(c *column) {
		c.gap(12)
		c.text(s, 15, font.SemiBold, "#1e1e1e")
		if note != "" {
			c.text(note, 12.5, font.Normal, muted)
		}
	}
}

// figure is a number with its name; with a limit also a bar that shows how much of it is used.
type figure struct {
	title, value, note string
	used, limit        float64
}

func devFigures(list ...figure) func(*column) {
	return func(c *column) {
		gap := c.gtx.Dp(10)
		n := max(1, min(len(list), (c.w+gap)/(c.gtx.Dp(196)+gap)))
		w := (c.w - gap*(n-1)) / n
		for from := 0; from < len(list); from += n {
			part := list[from:min(len(list), from+n)]
			calls, high := make([]op.CallOp, len(part)), 0
			for i, f := range part {
				m := op.Record(c.gtx.Ops)
				in := &column{u: c.u, gtx: c.gtx, w: w - c.gtx.Dp(24), y: c.gtx.Dp(10)}
				in.text(f.title, 12, font.Normal, "#495057")
				in.text(f.value, 19, font.SemiBold, "#1e1e1e")
				if f.limit > 0 {
					ink, share := "#2f9e44", f.used/f.limit
					if share > 1 {
						ink = "#e03131"
					} else if share > 0.9 {
						ink = "#e8590c"
					}
					h := c.gtx.Dp(5)
					fill(c.gtx, image.Rect(0, in.y, in.w, in.y+h), 2, hex("#e9ecef"))
					fill(c.gtx, image.Rect(0, in.y, max(h, int(min(1, share)*float64(in.w))), in.y+h), 2, hex(ink))
					in.y += h + c.gtx.Dp(6)
				}
				if f.note != "" {
					in.text(f.note, 12, font.Normal, muted)
				}
				calls[i], high = m.Stop(), max(high, in.y+c.gtx.Dp(8))
			}
			for i, call := range calls {
				at(c.gtx, i*(w+gap), c.y, func() {
					fill(c.gtx, image.Rect(0, 0, w, high), 8, hex("#f8f8fa"))
					outlined(c.gtx, image.Rect(0, 0, w, high), 8, 1, hex("#ececf1"))
					at(c.gtx, c.gtx.Dp(12), 0, func() { call.Add(c.gtx.Ops) })
				})
			}
			c.y += high + gap
		}
	}
}

// col is a column of a table: its share of the width; numbers stand at the right.
type col struct {
	name   string
	share  float64
	number bool
}

type cell struct {
	text, more, ink string // more: smaller, below
	bold            bool
	button, hint    string // the id of a button that has the text
}

func plain(s ...string) (out []cell) {
	for _, x := range s {
		out = append(out, cell{text: x})
	}
	return
}

// line lays out a row of a table; it tells the id of the button that was clicked.
func (c *column) line(cols []col, cells []cell) (hit string) {
	total := 0.0
	for _, k := range cols {
		total += k.share
	}
	gap, x, high := c.gtx.Dp(12), 0.0, 0
	y := c.gtx.Dp(6)
	for i, k := range cols {
		w := k.share / total * float64(c.w+gap)
		if i < len(cells) {
			v := cells[i]
			m := op.Record(c.gtx.Ops)
			in := &column{u: c.u, gtx: c.gtx, w: max(1, int(w)-gap)}
			wide := 0
			put := func(s string, size unit.Sp, weight font.Weight, ink string) {
				in.item(func(gtx layout.Context) layout.Dimensions {
					if !k.number {
						return c.u.para(gtx, s, size, weight, ink)
					}
					r := op.Record(gtx.Ops)
					d := c.u.para(gtx, s, size, weight, ink)
					body := r.Stop()
					at(gtx, in.w-d.Size.X, 0, func() { body.Add(gtx.Ops) })
					wide = max(wide, d.Size.X)
					return d
				})
			}
			weight := font.Normal
			if v.bold {
				weight = font.SemiBold
			}
			switch {
			case v.button != "":
				if in.pills(pill{id: v.button, text: v.text, hint: v.hint, ink: v.ink}) == 0 {
					hit = v.button
				}
			case v.text != "":
				put(v.text, 12.5, weight, or(v.ink, "#343a40"))
			}
			if v.more != "" {
				put(v.more, 12, font.Normal, or(v.ink, muted))
			}
			call := m.Stop()
			at(c.gtx, int(x), c.y+y, func() { call.Add(c.gtx.Ops) })
			high = max(high, in.y)
		}
		x += w
	}
	c.y += high + 2*y
	paint.FillShape(c.gtx.Ops, hex("#f1f3f5"), clip.Rect(image.Rect(0, c.y-max(1, c.gtx.Dp(1)), c.w, c.y)).Op())
	return
}

func devTable(cols []col, rows [][]cell, empty string) (out []func(*column)) {
	if len(rows) == 0 {
		return []func(*column){func(c *column) { c.text(empty, 12.5, font.Normal, muted) }}
	}
	out = append(out, tableHead(cols))
	for _, r := range rows {
		out = append(out, func(c *column) { c.line(cols, r) })
	}
	return
}

func tableHead(cols []col) func(*column) {
	var names []cell
	for _, k := range cols {
		names = append(names, cell{text: k.name, bold: true, ink: "#495057"})
	}
	return func(c *column) { c.line(cols, names) }
}

// check is a box to tick with its text.
func (c *column) check(id, s string, on bool) bool {
	hit := false
	c.item(func(gtx layout.Context) layout.Dimensions {
		left, n := gtx.Dp(26), gtx.Dp(16)
		in := gtx
		in.Constraints.Max.X = c.w - left - gtx.Dp(8)
		m := op.Record(gtx.Ops)
		d := c.u.para(in, s, 13, font.Normal, "#1e1e1e")
		body := m.Stop()
		size := image.Pt(min(c.w, left+d.Size.X+gtx.Dp(8)), d.Size.Y+gtx.Dp(8))
		hit, _ = c.u.button(gtx, id, "", size, color0, hover, func(gtx layout.Context) layout.Dimensions {
			r := image.Rect(0, 0, n, n).Add(image.Pt(gtx.Dp(3), gtx.Dp(5)))
			if on {
				fill(gtx, r, 4, purple)
				at(gtx, r.Min.X, r.Min.Y, func() {
					in := gtx
					in.Constraints = layout.Exact(image.Pt(n, n))
					centered(in, func(gtx layout.Context) layout.Dimensions { return c.u.label(gtx, "✓", 11, font.Bold, "#ffffff") })
				})
			} else {
				outlined(gtx, r, 4, 1, hex("#adb5bd"))
			}
			at(gtx, left, gtx.Dp(4), func() { body.Add(gtx.Ops) })
			return layout.Dimensions{Size: size}
		})
		return layout.Dimensions{Size: size}
	})
	return hit
}

// ---------- settings ----------

func (u *ui) fillSettings(s *devSettings) {
	d := u.dev
	d.saved, d.model, d.effort = s, s.Model, s.Effort
	u.fillTuning(s.Tuning)
}

func (u *ui) fillTuning(raw json.RawMessage) {
	var t devTuning
	if json.Unmarshal(raw, &t) != nil {
		return
	}
	d := u.dev
	d.suggest, d.pencil, d.flow, d.visit, d.helpers, d.updates = !t.NoSuggest, !t.NoPencil, !t.NoFlow, t.RecallInvite, !t.NoHelpers, !t.NoUpdates
	var days []string
	for _, n := range t.RecallDays {
		days = append(days, strconv.Itoa(n))
	}
	u.editor("dev:days").SetText(strings.Join(days, ", "))
	for id, n := range map[string]int{"dev:round": t.RecallRound, "dev:fade": t.FadeDays, "dev:archive": t.ArchiveDays} {
		u.editor(id).SetText(strconv.Itoa(n))
	}
}

// chosenTuning is the form as the server takes it.
func (u *ui) chosenTuning() (map[string]any, error) {
	d := u.dev
	t := map[string]any{}
	if err := json.Unmarshal(d.saved.Tuning, &t); err != nil {
		return nil, err
	}
	days := []int{}
	for _, s := range strings.FieldsFunc(u.editor("dev:days").Text(), func(r rune) bool { return strings.ContainsRune(" ,;\n\t", r) }) {
		n, err := strconv.Atoi(s)
		if err != nil {
			return nil, errors.New(tr("The intervals must be whole numbers: 1, 3, 7"))
		}
		days = append(days, n)
	}
	for id, f := range map[string][2]string{"dev:round": {"recall_round", tr("The number of questions")}, "dev:fade": {"fade_days", tr("The fading time")}, "dev:archive": {"archive_days", tr("The archive time")}} {
		n, err := strconv.Atoi(strings.TrimSpace(u.editor(id).Text()))
		if err != nil {
			return nil, fmt.Errorf(tr("%s must be a whole number"), f[1])
		}
		t[f[0]] = n
	}
	t["recall_days"], t["recall_invite"] = days, d.visit
	t["no_suggest"], t["no_pencil"], t["no_flow"], t["no_helpers"], t["no_updates"] = !d.suggest, !d.pencil, !d.flow, !d.helpers, !d.updates
	return t, nil
}

func (u *ui) saveDeveloper() {
	d := u.dev
	t, err := u.chosenTuning()
	if err != nil {
		d.note, d.bad = err.Error(), true
		return
	}
	body, _ := json.Marshal(map[string]any{"model": d.model, "effort": d.effort, "tuning": t})
	d.note, d.bad = tr("Saving…"), false
	go func() {
		s := new(devSettings)
		err := u.c.put("/api/settings", body, s)
		if err == nil {
			defer u.loadSettings() // the panel of Claude shows the model too
		}
		u.mu.Lock()
		defer u.mu.Unlock()
		if u.dev != d {
			return
		}
		if d.note, d.bad = tr("Saved, it holds at once."), false; err != nil {
			d.note, d.bad = err.Error(), true
		} else {
			u.fillSettings(s)
		}
		u.refresh()
	}()
}

// chooseLanguage does not wait for "Save"; the server tells every window (changeLanguage).
func (u *ui) chooseLanguage(lang string) {
	d := u.dev
	was := d.saved.Language
	d.saved.Language = lang
	body, _ := json.Marshal(map[string]any{"language": lang})
	go func() {
		err := u.c.put("/api/settings", body, new(devSettings))
		u.mu.Lock()
		defer u.mu.Unlock()
		if err != nil {
			d.saved.Language, d.note, d.bad = was, err.Error(), true
		}
		u.refresh()
	}()
}

func (u *ui) settingsForm(c *column) {
	d := u.dev
	c.w = min(c.w, c.gtx.Dp(620))
	choose := func(id string, now *string, all []string, name func(string) string) {
		var ps []pill
		for _, m := range all {
			ps = append(ps, pill{id: "dev:" + id + ":" + m, text: name(m), hint: m, on: m == *now})
		}
		if hit := c.pills(ps...); hit >= 0 {
			*now, d.note = all[hit], ""
		}
	}
	small := func(s string) { c.text(s, 12, font.Normal, muted) }
	label := func(s string) {
		c.gap(6)
		c.text(s, 13, font.Normal, "#1e1e1e")
	}
	tick := func(id, s string, on *bool) {
		if c.check("dev:"+id, s, *on) {
			*on, d.note = !*on, ""
		}
	}
	number := func(id, s, hint string, wide unit.Dp) {
		label(s)
		w := c.w
		c.w = min(w, c.gtx.Dp(wide))
		u.editor("dev:" + id).SingleLine = true
		if c.field("dev:"+id, hint, 1) {
			u.saveDeveloper()
		}
		c.w = w
	}

	devHeading(tr("Language"), "")(c)
	var tongues []pill
	for _, l := range d.saved.Languages {
		tongues = append(tongues, pill{id: "dev:language:" + l, text: or(languageNames[l], l), on: l == d.saved.Language})
	}
	if hit := c.pills(tongues...); hit >= 0 && d.saved.Languages[hit] != d.saved.Language {
		u.chooseLanguage(d.saved.Languages[hit])
	}
	small(tr("Changes at once. Claude answers in the language you write in."))

	u.backupForm(c)

	devHeading(tr("AI connection"), "")(c)
	if u.doc != nil && c.pills(pill{id: "dev:connection", text: tr("Manage AI connection"), ink: workspaceAccent}) == 0 {
		u.closeDeveloper()
		u.leaveBrain()
		u.openChat(true)
		u.chat.gear = true
		go u.loadSettings()
		return
	}
	switch d.saved.KeySource {
	case "env":
		small(tr("The API key comes from the environment variable ANTHROPIC_API_KEY."))
	case "file":
		small(tr("The API key is saved, on this computer only."))
	default:
		small(tr("No API key. Enter one with ⚙ in the Claude panel of a board; it is not needed when working with your Claude Code subscription."))
	}
	label(tr("Model"))
	choose("model", &d.model, d.saved.Models, func(m string) string {
		if m == "auto" {
			return tr("by the work (Haiku · Sonnet · Opus)")
		}
		return modelName(m)
	})
	label(tr("Effort"))
	choose("effort", &d.effort, d.saved.Efforts, effortName)
	small(tr("Higher means it thinks more, and is slower and more expensive."))
	tick("helpers", tr("Share big work out to helpers that work side by side"), &d.helpers)
	small(tr("Only with Claude Code. You say yes to the plan first; at most 3 helpers at a time. It uses more of your subscription than one Claude."))

	devHeading(tr("Suggestions while drawing"), "")(c)
	tick("suggest", tr("When I name a shape, show suggestions from earlier boards"), &d.suggest)
	small(tr("They come from the links in the brain and from old drawings; Claude is not called, no tokens are used."))
	tick("pencil", tr("On a board I drew, let Claude suggest in pencil (off: it draws directly)"), &d.pencil)
	tick("flow", tr("Let Claude's drawing appear piece by piece (off: all at once)"), &d.flow)

	devHeading(tr("Recall questions"), "")(c)
	number("days", tr("Intervals (days)"), "1, 3, 7, 21", 320)
	small(tr("When you remember it moves on to the next one, when you forget it starts again. A changed decision is first asked at the third interval. Dates already set do not change."))
	number("round", tr("Most questions in one sitting"), "3", 110)
	tick("visit", tr("Invite me once a day when I come back to a project"), &d.visit)

	devHeading(tr("Fading and archive"), "")(c)
	number("fade", tr("A board fades after (days)"), "30", 110)
	number("archive", tr("Suggest archiving after (days)"), "90", 110)
	small(tr("It is only suggested; you decide about archiving."))

	devHeading(tr("Updates"), "")(c)
	if u.update != nil {
		c.text(u.update.line(), 13, font.Normal, "#1e1e1e")
	}
	tick("updates", tr("Once a day, ask GitHub for a new version"), &d.updates)
	small(tr("Nothing is downloaded before you press Update."))

	c.gap(10)
	switch c.pills(pill{id: "dev:save", text: tr("Save"), back: purple}, pill{id: "dev:defaults", text: tr("Fill in the defaults")}) {
	case 0:
		u.saveDeveloper()
	case 1:
		u.fillTuning(d.saved.Defaults)
		d.note, d.bad = tr("Filled in; press Save to make it hold."), false
	}
	if d.note != "" {
		ink := "#2f9e44"
		if d.bad {
			ink = "#c92a2a"
		}
		c.text(d.note, 13, font.SemiBold, ink)
	}
}

// ---------- how the server is doing ----------

func (u *ui) statusRows(d *developer) []func(*column) {
	s := d.status
	ram := figure{title: tr("Memory of the server"), value: mebibytes(s.RAM), note: tr("budget ") + mebibytes(s.RAMBudget) + tr(" (idle)"), used: float64(s.RAM), limit: float64(s.RAMBudget)}
	if s.RAM == 0 {
		ram.value = tr("could not be measured")
	}
	rows := []func(*column){
		devFigures(ram,
			figure{title: tr("Connected"), value: fmt.Sprintf(tr("%d windows"), s.Tabs), note: fmt.Sprintf(tr("%d Claude Code sessions"), s.Sessions)},
			figure{title: tr("Boards"), value: fmt.Sprint(s.Boards), note: fmt.Sprintf(tr("%d projects · %s elements"), s.Projects, amount(float64(s.Elements)))},
			figure{title: tr("Running for"), value: lasted(time.Since(s.Started)), note: tr("started: ") + stampOf(s.Started)}),
		devHeading(tr("Requests waiting for Claude"), ""),
	}
	if len(s.Pending) == 0 {
		rows = append(rows, func(c *column) { c.text(tr("Nothing is waiting."), 12.5, font.Normal, muted) })
	}
	cols := []col{{"", 1, false}, {"", 3, false}, {"", 1, false}}
	for _, p := range s.Pending {
		kind := map[string]string{"map": tr("Map"), "review": tr("Review")}[p.Kind]
		rows = append(rows, func(c *column) {
			if c.line(cols, []cell{{text: or(kind, p.Kind), bold: true}, {text: p.ID}, {text: tr("Remove"), button: "dev:pending:" + p.Kind + p.ID}}) != "" {
				u.later(func() error {
					return u.c.do("DELETE", "/api/dev/pending/"+url.PathEscape(p.Kind)+"/"+url.PathEscape(p.ID), nil, "")
				}, d.poke)
			}
		})
	}
	rows = append(rows, devHeading(tr("Server"), ""))
	for _, f := range [][2]string{{tr("Data folder"), s.DataDir}, {tr("Open boards"), or(strings.Join(s.Open, ", "), tr("none"))}, {"Go", s.Go}, {tr("Go heap"), mebibytes(s.Heap)}, {"Goroutine", fmt.Sprint(s.Goroutines)}} {
		rows = append(rows, func(c *column) {
			c.line([]col{{"", 1, false}, {"", 4, false}}, []cell{{text: f[0], ink: muted}, {text: f[1]}})
		})
	}
	return rows
}

// ---------- what was learned from the user ----------

var (
	devReactions = map[string]string{
		"accept": "You accepted a suggestion", "reject": "You threw away a suggestion", "edit": "You corrected Claude's drawing", "remove": "You deleted from Claude's drawing", "confirm": "You confirmed a map",
		"reply": "You answered a map", "plan_ok": "You approved a plan", "plan_fix": "You corrected a plan", "plan_pick": "You picked a design", "fact_accept": "You confirmed a fact", "fact_fix": "You corrected a fact", "fact_dismiss": "You refused a fact",
	}
	devOps    = map[string]string{"put": "new", "update": "change", "remove": "deletion"}
	devFields = map[string]string{"x": "place across", "y": "place down", "w": "width", "h": "height", "label": "text", "text": "text", "stroke": "line colour", "fill": "fill", "fontSize": "text size", "type": "type", "shape": "shape", "from": "start", "to": "end"}
	devShapes = map[string]string{"rect": "box", "ellipse": "ellipse", "diamond": "diamond", "arrow": "arrow", "line": "line", "pen": "pen drawing", "text": "text", "dim": "dimension", "table": "table", "pill": "start/end", "cylinder": "cylinder", "document": "document", "cloud": "cloud"}
	firstWord = regexp.MustCompile(`^\w+`)
)

// changedText says what the user did to one element.
func changedText(i devChanged) string {
	var out []string
	if s := tr(devOps[i.Op]); s != "" {
		out = append(out, s)
	}
	out = append(out, firstWord.ReplaceAllStringFunc(or(i.What, i.ID), func(w string) string { return tr(or(devShapes[w], w)) }))
	if i.Yours {
		out = append(out, tr("(your drawing)"))
	}
	var changes []string
	for _, k := range slices.Sorted(maps.Keys(i.To)) {
		changes = append(changes, tr(or(devFields[k], k))+": "+shortValue(i.From[k])+" → "+shortValue(i.To[k]))
	}
	if len(changes) > 0 {
		out = append(out, "· "+strings.Join(changes, ", "))
	}
	return strings.Join(out, " ")
}

func shortValue(v any) string {
	s, _ := v.(string)
	switch n := v.(type) {
	case nil:
		return tr("none")
	case float64:
		return amount(n)
	case string:
	default:
		b, _ := json.Marshal(v)
		s = string(b)
	}
	if r := []rune(s); len(r) > 80 {
		s = string(r[:80]) + "…"
	}
	return or(s, tr("none"))
}

func (u *ui) signalRows(d *developer) []func(*column) {
	v := d.signals
	count := func(kinds ...string) (n int) {
		for _, s := range v.Signals {
			if slices.Contains(kinds, s.Kind) {
				n += max(1, len(s.Items)+s.More)
			}
		}
		return
	}
	yes, no, boards := count("accept"), count("reject"), map[string]bool{}
	for _, s := range v.Signals {
		if s.Board != "" {
			boards[s.Board] = true
		}
	}
	note := fmt.Sprintf(tr("A skill needs at least %d corrections and 2 different boards; now there are %d corrections and %d boards."), v.Needed, v.Corrections, v.Boards)
	if v.Ready {
		note = tr("There are enough reactions. Tell Claude \"review\" and it writes a draft skill if something repeats.")
	} else if v.Corrections >= v.Needed && v.Boards > 1 {
		note = tr("Claude has read these reactions; it will look again when a new correction comes.")
	}
	rows := []func(*column){
		devFigures(figure{title: tr("Suggestions"), value: percent(yes, yes+no), note: fmt.Sprintf(tr("%d accepted, %d refused"), yes, no)},
			figure{title: tr("You corrected"), value: fmt.Sprint(count("edit", "remove")), note: tr("elements Claude drew")},
			figure{title: tr("Maps"), value: fmt.Sprint(count("confirm")), note: fmt.Sprintf(tr("confirmed, %d written corrections"), count("reply"))},
			figure{title: tr("Boards"), value: fmt.Sprint(len(boards)), note: tr("with reactions")}),
		devHeading(tr("Skills"), note),
	}
	for _, k := range v.Skills {
		rows = append(rows, func(c *column) { u.skillBox(c, d, k) })
	}
	if len(v.Skills) == 0 {
		rows = append(rows, func(c *column) {
			c.text(tr("None yet. When the same reaction repeats on two boards Claude writes a draft and you approve it on the Review card."), 12.5, font.Normal, muted)
		})
	}
	rows = append(rows, devHeading(tr("Reactions"), tr("Your reactions to Claude's work; skills come from these. The last 500 stay on this computer (data/signals.json), Claude reads them only when it writes a skill. Delete the ones that should not count.")))
	cols := []col{{tr("Time"), 1.3, false}, {tr("What you did"), 2, false}, {tr("Board"), 1.6, false}, {tr("Detail"), 5, false}, {"", 0.7, false}}
	if len(v.Signals) == 0 {
		return append(rows, devTable(cols, nil, tr("None yet. They show here when you accept or throw away a suggestion of Claude or correct what it drew."))...)
	}
	rows = append(rows, tableHead(cols))
	for _, s := range v.Signals {
		rows = append(rows, func(c *column) {
			var what []string
			for _, i := range s.Items {
				what = append(what, changedText(i))
			}
			if s.More > 0 {
				what = append(what, fmt.Sprintf(tr("and %d more elements"), s.More))
			}
			if s.Before != "" && s.After != "" {
				what = append(what, s.Before+" → "+s.After)
			} else if s.Before != "" {
				what = append(what, s.Before)
			}
			cells := append(plain(stampOf(s.Time), tr(or(devReactions[s.Kind], s.Kind)), or(s.Board, s.Project), strings.Join(what, "\n")), cell{text: tr("Delete"), button: "dev:signal:" + s.ID})
			if c.line(cols, cells) != "" {
				u.later(func() error { return u.c.do("DELETE", "/api/dev/signals/"+url.PathEscape(s.ID), nil, "") }, d.poke)
			}
		})
	}
	return rows
}

func (u *ui) skillBox(c *column, d *developer, k devSkill) {
	body, state := k.devSkillText, tr("holds")
	if k.Draft != nil {
		body = *k.Draft
	}
	switch {
	case k.Confirmed == nil:
		state = tr("waiting for your approval")
	case k.Draft != nil:
		state = tr("its new version is waiting for your approval")
	case k.Weak:
		state = tr("does not help")
	}
	border := "#ececf1"
	if k.Weak {
		border = "#ffc9c9"
	}
	id := "dev:skill:" + k.ID
	c.box(hex("#fbfbfd"), border, 10, func(c *column) {
		c.text(body.Name, 13.5, font.SemiBold, "#1e1e1e")
		c.text(body.When, 12.5, font.Normal, muted)
		for i, s := range body.Steps {
			c.text(fmt.Sprintf("%d. %s", i+1, s), 13, font.Normal, "#343a40")
		}
		if len(body.Evidence) > 0 {
			c.title(tr("Evidence"), muted)
			for _, s := range body.Evidence {
				c.text("• "+s, 12, font.Normal, "#495057")
			}
		}
		c.text(fmt.Sprintf(tr("%s · used %d times · %d accepted, %d refused"), state, len(k.Uses), k.Good, k.Bad), 12, font.SemiBold, "#495057")
		if u.sure != id {
			if c.pills(pill{id: id, text: tr("Delete")}) == 0 {
				u.sure = id
			}
			return
		}
		switch c.pills(pill{id: id + ":yes", text: tr("Delete the skill"), back: hex("#c92a2a")}, pill{id: id + ":no", text: tr("Cancel")}) {
		case 0:
			u.sure = ""
			u.later(func() error {
				return u.c.post("/api/projects/"+url.PathEscape(k.Home)+"/facts/"+url.PathEscape(k.ID), map[string]any{"action": "delete"}, nil)
			}, d.poke)
		case 1:
			u.sure = ""
		}
	})
}

// ---------- how Claude uses its tools ----------

func harnessRows(h *devHarness) []func(*column) {
	from := dayOf(29)
	var drew, first, mapped, wasted int
	all, tools := devToolUse{}, map[string]*devToolUse{}
	add := func(t *devToolUse, o devToolUse) {
		t.Calls, t.Failed, t.Warned, t.Ms = t.Calls+o.Calls, t.Failed+o.Failed, t.Warned+o.Warned, t.Ms+o.Ms
		t.In, t.Out, t.Images, t.MaxMs = t.In+o.In, t.Out+o.Out, t.Images+o.Images, max(t.MaxMs, o.MaxMs)
	}
	for _, d := range h.Days {
		if d.Day < from {
			continue
		}
		drew, first, mapped, wasted = drew+d.Drew, first+d.BrainFirst, mapped+d.Mapped, wasted+d.Wasted
		for name, t := range d.Tools {
			if tools[name] == nil {
				tools[name] = &devToolUse{}
			}
			add(tools[name], t)
			add(&all, t)
		}
	}
	names := slices.Sorted(maps.Keys(tools))
	slices.SortStableFunc(names, func(a, b string) int { return int(tools[b].Calls - tools[a].Calls) })
	chars := func(n int) string { return amount(float64(n)) + tr(" characters") }
	limited := func(name string, n, limit int, note string) figure {
		return figure{title: name, value: chars(n), note: tr("limit ") + chars(limit) + note, used: float64(n), limit: float64(limit)}
	}
	var texts []figure
	for _, t := range h.Texts[:min(4, len(h.Texts))] {
		texts = append(texts, limited(t.Name, t.Chars, t.Limit, ""))
	}
	texts = append(texts, figure{title: tr("Tool definitions"), value: chars(h.Schemas), note: fmt.Sprint(h.Tools, tr(" tools"))}, limited(tr("Longest digest of the brain"), h.Brain, h.BrainMax, tr(", whatever the number of boards")))
	var lines [][]cell
	for _, name := range names {
		t := tools[name]
		lines = append(lines, plain(name, amount(float64(t.Calls)), amount(float64(t.Failed)), amount(float64(t.Warned)), amount(float64(t.Ms)/float64(max(1, t.Calls)))+" ms", amount(float64(t.MaxMs))+" ms", sized(t.Out), sized(t.In), amount(float64(t.Images))))
	}
	rows := []func(*column){
		devHeading(tr("Last 30 days"), ""),
		devFigures(figure{title: tr("Read the brain before drawing"), value: percent(first, drew), note: fmt.Sprint(drew, tr(" sessions that drew"))},
			figure{title: tr("Mapped its work"), value: percent(mapped, drew), note: fmt.Sprintf(tr("%d sessions"), mapped)},
			figure{title: tr("Failed calls"), value: percent(int(all.Failed), int(all.Calls)), note: fmt.Sprintf(tr("%d / %s calls"), all.Failed, amount(float64(all.Calls)))},
			figure{title: tr("Needless looks"), value: fmt.Sprint(wasted), note: tr("get_board again after a drawing without warnings")}),
		devHeading(tr("Claude Code reads the start of a text and cuts it after the limit"), ""),
		devFigures(texts...),
		devHeading(tr("Tools"), tr("Only numbers are kept (data/harness.json, 90 days); your drawings and words are not written there.")),
	}
	cols := []col{{tr("Tool"), 2.2, false}, {tr("Calls"), 1, true}, {tr("Errors"), 0.8, true}, {tr("With warnings"), 1, true}, {tr("Mean"), 1.2, true}, {tr("Longest"), 1.2, true}, {tr("To Claude"), 1.3, true}, {tr("From Claude"), 1.3, true}, {tr("Pictures"), 1, true}}
	return append(rows, devTable(cols, lines, tr("No tool calls yet."))...)
}

// ---------- what Claude sees ----------

var devSources = [][2]string{{"brain", "Digest of the brain (get_brain)"}, {"chat", "Instructions: chat inside the app"}, {"mcp", "Instructions: Claude Code (MCP)"}, {"map", "Request: Map"}, {"review", "Request: Review"}, {"tools", "Tool definitions"}}

func (u *ui) contextRows(d *developer) []func(*column) {
	size, text := "", d.text
	var body []func(*column)
	switch d.source {
	case "tools":
		text = ""
		total := 0
		for _, t := range d.prompt.Tools {
			var b bytes.Buffer
			e := json.NewEncoder(&b)
			e.SetEscapeHTML(false)
			_ = e.Encode(map[string]any{"name": t.Name, "description": t.Desc, "input_schema": t.Schema})
			n := utf8.RuneCount(b.Bytes()) - 1
			total += n
			body = append(body, func(c *column) {
				c.foldable("dev:tool:"+t.Name, func(c *column) {
					c.text(t.Name+"  ·  "+amount(float64(n))+tr(" characters"), 13, font.SemiBold, "#1e1e1e")
					c.text(t.Desc, 12.5, font.Normal, "#495057")
				})
				if d.open["dev:tool:"+t.Name] {
					s, _ := json.MarshalIndent(t.Schema, "", "  ")
					c.mono(string(s))
				}
				c.gap(8)
			})
		}
		size = fmt.Sprintf(tr("%d tools · %s characters"), len(d.prompt.Tools), amount(float64(total)))
	case "chat":
		text = d.prompt.Chat
	case "mcp":
		text = d.prompt.MCP
	case "map":
		text = d.prompt.Map
	case "review":
		text = d.prompt.Review
	}
	if d.source != "tools" {
		size = amount(float64(utf8.RuneCountInString(text))) + tr(" characters")
		for _, l := range strings.Split(text, "\n") {
			body = append(body, func(c *column) {
				c.item(func(gtx layout.Context) layout.Dimensions {
					return u.write(gtx, or(l, " "), 12.5, font.Font{Typeface: "Consolas"}, "#343a40", 0)
				})
			})
		}
	}
	return append([]func(*column){func(c *column) {
		var ps []pill
		for _, s := range devSources {
			ps = append(ps, pill{id: "dev:source:" + s[0], text: tr(s[1]), on: d.source == s[0]})
		}
		if hit := c.pills(ps...); hit >= 0 {
			d.source = devSources[hit][0]
			u.again = true
		}
		if d.source == "brain" {
			c.title(tr("Project"), muted)
			names, ids := []pill{{id: "dev:project:", text: tr("all"), on: d.project == ""}}, []string{""}
			for _, p := range u.projects {
				names, ids = append(names, pill{id: "dev:project:" + p.ID, text: p.Title, on: d.project == p.ID}), append(ids, p.ID)
			}
			if hit := c.pills(names...); hit >= 0 {
				d.project = ids[hit]
			}
			w := c.w
			c.w = min(w, c.gtx.Dp(420))
			c.field("dev:task", tr("Work: e.g. correct the technical drawing"), 1)
			c.field("dev:query", tr("Search: e.g. stock"), 1)
			c.w = w
			u.askContext(d)
		}
		c.item(func(gtx layout.Context) layout.Dimensions { return u.label(gtx, size, 12, font.Normal, muted) })
		c.gap(4)
		if text != "" && c.pills(pill{id: "dev:copy", text: tr("⧉ Copy the text")}) == 0 {
			go writeClipboard(text)
			u.say(tr("Copied"))
		}
		c.gap(4)
	}}, body...)
}

// askContext fetches the text of get_brain for what is chosen, a moment after the last letter.
func (u *ui) askContext(d *developer) {
	q := url.Values{"project": {d.project}, "task": {u.editor("dev:task").Text()}, "query": {u.editor("dev:query").Text()}}.Encode()
	if q == d.shown || q == d.want {
		return
	}
	d.want = q
	go func() {
		time.Sleep(250 * time.Millisecond)
		u.mu.Lock()
		old := u.dev != d || d.want != q
		u.mu.Unlock()
		if old {
			return
		}
		var v struct{ Text string }
		err := u.c.get("/api/dev/context?"+q, &v)
		u.mu.Lock()
		defer u.mu.Unlock()
		if u.dev != d || d.want != q {
			return
		}
		if d.text, d.shown, d.want = v.Text, q, ""; err != nil {
			d.text = err.Error()
		}
		u.refresh()
	}()
}

// foldable is a part that opens and closes with a click.
func (c *column) foldable(id string, f func(*column)) {
	d := c.u.dev
	k := c.u.clickable(id)
	if k.Clicked(c.gtx) {
		d.open[id] = !d.open[id]
		c.u.again = true
	}
	c.item(func(gtx layout.Context) layout.Dimensions {
		return k.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			m := op.Record(gtx.Ops)
			in := &column{u: c.u, gtx: gtx, w: c.w}
			f(in)
			body := m.Stop()
			size := image.Pt(c.w, in.y)
			if k.Hovered() {
				fill(gtx, image.Rectangle{Max: size}, 4, hex("#f8f8fa"))
			}
			defer clip.Rect(image.Rectangle{Max: size}).Push(gtx.Ops).Pop()
			pointer.CursorPointer.Add(gtx.Ops)
			semantic.LabelOp(id).Add(gtx.Ops)
			body.Add(gtx.Ops)
			return layout.Dimensions{Size: size}
		})
	})
}

func (c *column) mono(s string) {
	c.box(hex("#f8f8fa"), "#ececf1", 10, func(c *column) {
		c.item(func(gtx layout.Context) layout.Dimensions {
			return c.u.write(gtx, s, 12, font.Font{Typeface: "Consolas"}, "#343a40", 0)
		})
	})
}

// ---------- tokens ----------

func tokenRows(s *devStatus) []func(*column) {
	since := func(title, from string) figure {
		var n devSpent
		for _, d := range s.Usage {
			if d.Day >= from {
				n.Cost, n.Runs, n.Input, n.CacheRead, n.CacheWrite, n.Output = n.Cost+d.Cost, n.Runs+d.Runs, n.Input+d.Input, n.CacheRead+d.CacheRead, n.CacheWrite+d.CacheWrite, n.Output+d.Output
			}
		}
		in := n.Input + n.CacheRead + n.CacheWrite
		f := figure{title: title, value: money(n.Cost), note: amount(float64(n.Runs)) + tr(" requests · ") + amount(float64(in+n.Output)) + tr(" tokens")}
		if in > 0 {
			f.note += fmt.Sprintf(tr(" · %s of the input from the cache"), percent(int(n.CacheRead), int(in)))
		}
		return f
	}
	n := func(v int64) string { return amount(float64(v)) }
	short := func(m string) string { return strings.TrimPrefix(m, "claude-") }
	var runs, days, tools [][]cell
	for _, r := range s.Runs {
		what := cell{text: r.Board, more: r.Request, bold: true}
		if r.Error != "" {
			what.more, what.ink = strings.TrimSpace(r.Request+"\n"+r.Error), "#c92a2a"
		}
		runs = append(runs, append([]cell{{text: clock(r.Time)}, what, {text: short(r.Model), more: r.Effort}},
			plain(n(r.Rounds), n(r.Input), n(r.CacheRead), n(r.CacheWrite), n(r.Output), money(r.Cost), amount(float64(r.Ms)/1000)+tr(" s"))...))
	}
	for _, d := range slices.Backward(s.Usage) {
		days = append(days, plain(dayText(d.Day), short(d.Model), n(d.Runs), n(d.Input), n(d.CacheRead), n(d.CacheWrite), n(d.Output), money(d.Cost)))
	}
	by := map[string]*devToolUse{}
	for _, c := range s.Calls {
		t := by[c.Tool]
		if t == nil {
			t = &devToolUse{}
			by[c.Tool] = t
		}
		t.Calls, t.In, t.Out = t.Calls+1, t.In+c.In, t.Out+c.Out
		if c.Image > 0 {
			t.Images++
		}
	}
	names := slices.Sorted(maps.Keys(by))
	slices.SortStableFunc(names, func(a, b string) int { return int(by[b].In + by[b].Out - by[a].In - by[a].Out) })
	for _, name := range names {
		t := by[name]
		tools = append(tools, plain(name, n(t.Calls), n(t.Out), n(t.In), n(t.Images)))
	}
	rows := []func(*column){
		devFigures(since(tr("Today"), dayOf(0)), since(tr("Last 7 days"), dayOf(6)), since(tr("Last 90 days"), "")),
		func(c *column) {
			c.text(tr("This is for the Claude inside the app (API), the cost is approximate. Claude Code spends from its own account; for that the table of tools below shows how much text it gets and gives."), 12.5, font.Normal, muted)
		},
		devHeading(tr("Last API requests"), ""),
	}
	rows = append(rows, devTable([]col{{tr("Time"), 0.8, false}, {tr("Board and request"), 3, false}, {tr("Model"), 1.3, false}, {tr("Rounds"), 0.7, true}, {tr("Input"), 1, true}, {tr("From cache"), 1.1, true}, {tr("To cache"), 1.1, true}, {tr("Output"), 1, true}, {tr("Cost"), 1, true}, {tr("Time taken"), 0.9, true}}, runs,
		tr("None yet. They show here when you write to Claude on a board, or press Map while there is an API key."))...)
	rows = append(rows, devHeading(tr("By day"), ""))
	rows = append(rows, devTable([]col{{tr("Day"), 1.3, false}, {tr("Model"), 1.6, false}, {tr("Requests"), 0.8, true}, {tr("Input"), 1, true}, {tr("From cache"), 1.1, true}, {tr("To cache"), 1.1, true}, {tr("Output"), 1, true}, {tr("Cost"), 1, true}}, days, tr("Nothing spent yet."))...)
	rows = append(rows, devHeading(tr("Which tool carries the most text"), tr("Last 100 calls, bytes.")))
	return append(rows, devTable([]col{{tr("Tool"), 2, false}, {tr("Calls"), 1, true}, {tr("To Claude"), 1, true}, {tr("From Claude"), 1, true}, {tr("Pictures"), 1, true}}, tools, tr("No tool calls yet."))...)
}

// ---------- the last tool calls ----------

func (u *ui) logRows(d *developer) []func(*column) {
	rows := []func(*column){devHeading(tr("Tool calls"), tr("Last 100; click a row for details. The log is in memory only and starts empty when the server restarts."))}
	cols := []col{{tr("Time"), 0.9, false}, {tr("From"), 1.2, false}, {tr("Tool"), 1.5, false}, {tr("Board / project"), 2.2, false}, {tr("Input"), 1, true}, {tr("Result"), 2, true}, {tr("Time taken"), 1, true}}
	if len(d.status.Calls) == 0 {
		return append(rows, devTable(cols, nil, tr("None yet. They show here when Claude Code or the chat looks at a board or draws on it."))...)
	}
	rows = append(rows, tableHead(cols))
	for _, k := range d.status.Calls {
		rows = append(rows, func(c *column) {
			id := "dev:call:" + k.Time.Format(time.RFC3339Nano) + k.Tool
			from, out, result, ink := "Claude Code", sized(k.Out), tr("result"), ""
			if strings.HasPrefix(k.Viewer, "chat:") {
				from = tr("chat")
			}
			if k.Image > 0 {
				out += tr(" + picture ") + sized(k.Image)
			}
			if k.Failed {
				result, ink = tr("error"), "#c92a2a"
			}
			cells := plain(k.Time.Local().Format("15:04:05"), from, k.Tool, k.Target, sized(k.In), out, amount(float64(k.Ms))+" ms")
			for i := range cells {
				cells[i].ink = ink
			}
			c.foldable(id, func(c *column) { c.line(cols, cells) })
			if d.open[id] {
				c.mono("girdi: " + k.Input + "\n\n" + result + ": " + k.Result)
			}
		})
	}
	return rows
}

// ---------- numbers and days ----------

// amount writes a number like 1,234.5 (in Turkish 1.234,5).
func amount(v float64) string { return decimals(v, 0, 1) }

func decimals(v float64, least, most int) string {
	s := strconv.FormatFloat(v, 'f', most, 64)
	thousand, mark := ",", "."
	if inTurkish() {
		thousand, mark = mark, thousand
	}
	whole, part, _ := strings.Cut(s, ".")
	for len(part) > least && strings.HasSuffix(part, "0") {
		part = part[:len(part)-1]
	}
	sign := ""
	if strings.HasPrefix(whole, "-") {
		sign, whole = "-", whole[1:]
	}
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + thousand + whole[i:]
	}
	if part != "" {
		whole += mark + part
	}
	return sign + whole
}

func money(v float64) string {
	if v > 0 && v < 0.1 {
		return "$" + decimals(v, 2, 4)
	}
	return "$" + decimals(v, 2, 2)
}

func percent(n, of int) string {
	if of == 0 {
		return "–"
	}
	return percentage(amount(100 * float64(n) / float64(of)))
}

func sized(n int64) string {
	switch {
	case n >= 1e6:
		return amount(float64(n)/1e6) + " MB"
	case n >= 1e3:
		return amount(float64(n)/1e3) + " KB"
	}
	return fmt.Sprint(n, " B")
}

// mebibytes counts like the Task Manager.
func mebibytes(n int64) string { return amount(float64(n)/(1<<20)) + " MB" }

func lasted(d time.Duration) string {
	m := int(d.Minutes())
	switch {
	case m < 60:
		return fmt.Sprint(m, tr(" min"))
	case m < 1440:
		return fmt.Sprintf(tr("%d h %d min"), m/60, m%60)
	}
	return fmt.Sprint(m/1440, tr(" days"))
}

func stampOf(t time.Time) string {
	t = t.Local()
	return fmt.Sprintf("%d %s %s", t.Day(), shortMonth(t.Month()), t.Format("15:04"))
}

// dayOf is the key of a day some days ago.
func dayOf(ago int) string { return time.Now().AddDate(0, 0, -ago).Format("2006-01-02") }

func dayText(key string) string {
	t, err := time.Parse("2006-01-02", key)
	if err != nil {
		return key
	}
	return fmt.Sprintf("%d %s", t.Day(), monthName(t.Month()))
}

func effortName(m string) string {
	switch m {
	case "low":
		return tr("low")
	case "medium":
		return tr("medium")
	case "high":
		return tr("high")
	case "xhigh":
		return tr("very high")
	case "max":
		return tr("highest")
	}
	return m
}
