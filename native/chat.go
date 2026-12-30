package main

// chat.go: the conversation with Claude next to the board: messages, permissions, settings, and
// the strip above the board that shows what Claude is doing on any board.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"regexp"
	"slices"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
)

type entry struct {
	Role   string  `json:"role"` // user | assistant | tool | model | error | info
	Text   string  `json:"text"`
	Helper *helper `json:"helper"` // the row of a helper (helpers.go)
	n      int     // the same tool so many times in a row
}

type permission struct {
	ID     string   `json:"id"`
	Tool   string   `json:"tool"`
	Detail string   `json:"detail"`
	Helper string   `json:"helper"` // who asks, empty: Claude
	Files  bool     `json:"files"`
	Diff   []string `json:"diff"`
}

type chat struct {
	board   string
	entries []entry
	perms   []permission
	running bool
	live    string // what Claude is writing now
	usage   string
	asking  bool // "start a new conversation?"
	gear    bool // settings are open
}

type settings struct {
	Language  string   `json:"language"`
	Provider  string   `json:"provider"`
	Ready     bool     `json:"ready"`
	KeySource string   `json:"key_source"`
	Model     string   `json:"model"`
	Effort    string   `json:"effort"`
	Models    []string `json:"models"`
	Efforts   []string `json:"efforts"`
	CLI       struct {
		Found    bool   `json:"found"`
		LoggedIn bool   `json:"logged_in"`
		Note     string `json:"note"`
	} `json:"cli"`
}

// task is Claude at work on a board.
type task struct {
	Board string       `json:"board"`
	Title string       `json:"title"`
	Step  string       `json:"step"`
	Perms []permission `json:"permissions"`
}

// ---------- what comes from the server ----------

func (u *ui) loadChat(board string) {
	var v struct {
		Display     []entry      `json:"display"`
		Permissions []permission `json:"permissions"`
		Running     bool         `json:"running"`
	}
	err := u.c.get(boardPath(board, "/chat"), &v)
	u.mu.Lock()
	defer u.mu.Unlock()
	if err != nil || u.doc == nil || u.doc.id != board {
		return
	}
	u.chat = chat{board: board, perms: v.Permissions, running: v.Running, gear: u.chat.gear}
	for _, e := range v.Display {
		if e.Helper != nil {
			u.chat.follow(e.Helper)
			continue
		}
		u.chat.add(e.Role, e.Text)
	}
	u.chatList.Position.BeforeEnd = false
	u.refresh()
}

func (c *chat) add(role, text string) {
	if n := len(c.entries); role == "tool" && n > 0 && c.entries[n-1].Role == role && c.entries[n-1].Text == text {
		c.entries[n-1].n++
		return
	}
	c.entries = append(c.entries, entry{Role: role, Text: text, n: 1})
}

func (u *ui) loadSettings() { u.fetchSettings("/api/settings") }

// lookForClaude lets the server check now whether Claude Code is there and signed in.
func (u *ui) lookForClaude() { u.fetchSettings("/api/settings?check=1") }

func (u *ui) fetchSettings(path string) {
	var s settings
	if u.c.get(path, &s) == nil {
		u.mu.Lock()
		u.settings = &s
		u.mu.Unlock()
		u.refresh()
	}
}

// loadWork fetches where Claude is working; fresh forgets what was known.
func (u *ui) loadWork(fresh bool) {
	var list []*task
	if u.c.get("/api/activity", &list) != nil {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if fresh {
		u.work = nil
	}
	for _, t := range list {
		if have := u.taskOn(t.Board); have != nil {
			have.Title = t.Title
		} else {
			u.work = append(u.work, t)
		}
	}
	u.refresh()
}

func (u *ui) taskOn(board string) *task {
	for _, t := range u.work {
		if t.Board == board {
			return t
		}
	}
	return nil
}

// heard takes over one chat event.
func (u *ui) heard(ev serverEvent) {
	u.heardWork(ev)
	c := &u.chat
	if c.board != ev.Board {
		return
	}
	switch ev.Kind {
	case "user":
		c.add("user", ev.Text)
		c.running, c.live = true, ""
		u.chatList.Position.BeforeEnd = false
	case "delta":
		c.live += ev.Text
	case "helper":
		if ev.Helper != nil {
			c.live = ""
			c.follow(ev.Helper)
		}
	case "assistant", "tool", "model", "error":
		if ev.Kind != "error" {
			c.live = ""
		} else if u.sending == "" && u.mapPhase() == "reading" {
			u.mapError = ev.Text
		}
		c.add(ev.Kind, ev.Text)
	case "permission":
		c.live = ""
		c.perms = append(c.perms, permission{ID: ev.ID, Tool: ev.Tool, Detail: ev.Text, Helper: ev.Who, Files: ev.Files, Diff: ev.Diff})
	case "permission-done":
		c.perms = slices.DeleteFunc(c.perms, func(p permission) bool { return p.ID == ev.ID })
	case "usage":
		c.usage = ev.Text
	case "done":
		c.running, c.live = false, ""
	case "reset":
		go u.loadChat(ev.Board)
	}
}

func (u *ui) heardWork(ev serverEvent) {
	t := u.taskOn(ev.Board)
	if t == nil && slices.Contains([]string{"user", "model", "tool", "helper", "permission", "error"}, ev.Kind) {
		t = &task{Board: ev.Board}
		u.work = append(u.work, t)
		go u.loadWork(false) // its title
	}
	if t == nil {
		return
	}
	switch ev.Kind {
	case "user":
		t.Step = tr("started")
	case "tool", "helper":
		t.Step = ev.Text
	case "model":
		id, _, _ := strings.Cut(ev.Text, " · ")
		t.Step = modelName(id) + tr(" started")
	case "error":
		t.Step = tr("error: ") + ev.Text
	case "permission":
		t.Perms = append(t.Perms, permission{ID: ev.ID, Tool: ev.Tool, Detail: ev.Text})
	case "permission-done":
		t.Perms = slices.DeleteFunc(t.Perms, func(p permission) bool { return p.ID == ev.ID })
	case "done":
		u.work = slices.DeleteFunc(u.work, func(x *task) bool { return x == t })
	}
}

var modelParts = regexp.MustCompile(`^claude-|-[\d-]+$`)

// modelName: claude-sonnet-5-5 → Sonnet
func modelName(id string) string {
	s := modelParts.ReplaceAllString(id, "")
	if s == "" {
		return id
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// ---------- what goes to the server ----------

type quietError struct{}

func (quietError) Error() string { return tr("quiet mode: it did not go to Claude") }

var errQuiet error = quietError{}

// waitSaved returns when the server has everything that was drawn on the board; Claude reads it there.
func (u *ui) waitSaved(board string) error {
	for range 25 {
		u.mu.Lock()
		if u.doc == nil || u.doc.id != board || u.doc.unsent().empty() {
			u.mu.Unlock()
			return nil
		}
		u.mu.Unlock()
		u.poke()
		time.Sleep(200 * time.Millisecond)
	}
	return errors.New(tr("your last drawings could not be saved"))
}

// tell sends something to Claude, once the board is saved. Trials (-quiet) stop here.
func (u *ui) tell(board, path string, body any) error {
	if u.quiet {
		return errQuiet
	}
	if err := u.waitSaved(board); err != nil {
		return err
	}
	return u.c.post(boardPath(board, path), body, nil)
}

func (u *ui) sendChat() {
	ed, c := u.editor("chat"), &u.chat
	board, text := c.board, strings.TrimSpace(ed.Text())
	if text == "" || board == "" || c.running {
		return
	}
	u.finishTyping()
	ed.SetText("")
	go func() {
		err := u.tell(board, "/chat", map[string]any{"text": text})
		u.mu.Lock()
		defer u.mu.Unlock()
		if err != nil && u.chat.board == board {
			u.chat.add("error", err.Error())
			if ed.Text() == "" {
				ed.SetText(text)
			}
		}
		u.refresh()
	}()
}

// later runs a request in the background and shows what went wrong in the chat.
func (u *ui) later(f func() error, then func()) {
	go func() {
		err := f()
		u.mu.Lock()
		defer u.mu.Unlock()
		if err != nil {
			u.say(err.Error())
			if u.chatOpen {
				u.chat.add("error", err.Error())
			}
		} else if then != nil {
			then()
		}
		u.refresh()
	}()
}

func (u *ui) answerPermission(board, id string, allow, always bool) {
	u.later(func() error {
		if u.quiet {
			return errQuiet
		}
		return u.c.post(boardPath(board, "/chat/permission/"+id), map[string]any{"allow": allow, "always": always}, nil)
	}, nil)
}

func (u *ui) saveSettings(change map[string]any) {
	u.later(func() error {
		b, _ := json.Marshal(change)
		return u.c.do("PUT", "/api/settings", bytes.NewReader(b), "application/json")
	}, func() { go u.loadSettings() })
}

func (u *ui) openChat(open bool) {
	if open && u.area != nil {
		if u.area.timelineFocus {
			u.again = true
		}
		u.area.timelineFocus = false
	}
	if open == u.chatOpen {
		return
	}
	before := u.middle()
	u.chatOpen = open
	u.view.x += float64(u.middle() - before) // what was in the middle stays there
	u.again = true
	if u.focusChat = open; open {
		go u.loadSettings()
	}
}

func (u *ui) claudeReady() bool { return u.settings != nil && u.settings.Ready }

func (u *ui) aiConnected() bool {
	return u.claudeReady() && (u.settings.Provider != "cli" || u.settings.CLI.LoggedIn)
}

// ---------- the panel ----------

func (u *ui) chatPanel(gtx layout.Context) {
	if !u.chatOpen || u.area != nil && u.area.timelineFocus {
		return
	}
	w := int(u.paneWidth())
	defer op.Offset(image.Pt(u.size.X-int(u.right()), u.ceiling())).Push(gtx.Ops).Pop()
	size := image.Pt(w, u.size.Y-u.ceiling())
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	paint.Fill(gtx.Ops, hex("#fbfbfd"))
	event.Op(gtx.Ops, &u.tags[10])
	pointer.CursorDefault.Add(gtx.Ops)
	line := func(y int) {
		paint.FillShape(gtx.Ops, hex("#e3e3ea"), clip.Rect(image.Rect(0, y, w, y+gtx.Dp(1))).Op())
	}
	paint.FillShape(gtx.Ops, hex("#e3e3ea"), clip.Rect(image.Rect(0, 0, gtx.Dp(1), size.Y)).Op())
	c := &u.chat
	col := func(x, width, y int) *column {
		return &column{u: u, gtx: gtx, w: width, y: y}
	}

	// head
	n, pad := gtx.Dp(30), gtx.Dp(12)
	in := gtx
	in.Constraints = layout.Constraints{Max: image.Pt(w-3*n-2*pad, n)}
	at(gtx, pad, gtx.Dp(7), func() { u.label(in, "Sketchback AI", 15, font.SemiBold, workspaceInk) })
	status, statusInk := tr("AI ready"), workspaceConfirmed
	if len(c.perms) != 0 {
		status, statusInk = tr("waiting for permission"), "#9a6700"
	} else if c.running {
		status, statusInk = tr("Working"), workspaceAccent
	} else if u.settings == nil {
		status, statusInk = tr("Checking AI"), muted
	} else if !u.aiConnected() {
		status, statusInk = tr("AI disconnected"), muted
	}
	at(gtx, pad, gtx.Dp(27), func() { u.label(in, status, 12, font.Normal, statusInk) })
	at(gtx, w-3*n-gtx.Dp(6), gtx.Dp(9), func() {
		if u.symbol(gtx, "chat:new", "+", tr("New chat on this board"), n) && !c.running {
			c.asking = !c.asking
		}
	})
	at(gtx, w-2*n-gtx.Dp(6), gtx.Dp(9), func() {
		if u.symbol(gtx, "chat:gear", "⚙", tr("Settings"), n) {
			if c.gear = !c.gear; c.gear {
				go u.loadSettings()
			}
		}
	})
	at(gtx, w-n-gtx.Dp(6), gtx.Dp(9), func() {
		if u.symbol(gtx, "chat:close", "×", tr("Close"), n) {
			u.openChat(false)
		}
	})
	top := gtx.Dp(48)
	line(top)

	at(gtx, pad, 0, func() {
		k := col(pad, w-2*pad, top)
		if c.asking {
			k.gap(8)
			k.text(tr("Start a new chat? The old one moves to the archive; the board does not change."), 12.5, font.Normal, "#1e1e1e")
			switch k.pills(pill{id: "chat:reset", text: tr("Start"), back: purple}, pill{id: "chat:keep", text: tr("Cancel")}) {
			case 0:
				c.asking = false
				board := c.board
				u.later(func() error { return u.c.do("DELETE", boardPath(board, "/chat"), nil, "") }, func() { go u.loadChat(board) })
			case 1:
				c.asking = false
			}
		}
		if s := u.settings; s != nil && (c.gear || !s.Ready) {
			u.settingsBox(k, s)
		}
		top = max(top, k.y)
	})

	// foot
	m := op.Record(gtx.Ops)
	foot := col(pad, w-2*pad, gtx.Dp(8))
	at(gtx, pad, 0, func() {
		hint := tr("Write to Claude… (it sees what you select)")
		if s := u.settings; s != nil && !s.Ready {
			if hint = tr("First add an API key in the settings"); s.Provider == "cli" {
				hint = tr("Claude Code is not installed: see ⚙ settings")
			}
		}
		button := gtx.Dp(34)
		wide := foot.w
		foot.w -= button + gtx.Dp(6)
		if foot.field("chat", hint, 2) {
			u.sendChat()
		}
		foot.w = wide
		if u.focusChat {
			gtx.Execute(key.FocusCmd{Tag: u.editor("chat")})
			u.focusChat = !gtx.Focused(u.editor("chat"))
			u.again = u.again || u.focusChat
		}
		sign, tip, back := "↑", tr("Send (Enter)"), purple
		if c.running {
			sign, tip, back = "■", tr("Stop"), hex("#e03131")
		} else if !u.claudeReady() {
			back = hex("#dee2e6")
		}
		at(gtx, wide-button, foot.y-button-gtx.Dp(6), func() {
			hit, _ := u.button(gtx, "chat:send", tip, image.Pt(button, button), back, back, func(gtx layout.Context) layout.Dimensions {
				return centered(gtx, func(gtx layout.Context) layout.Dimensions { return u.label(gtx, sign, 14, font.Bold, "#ffffff") })
			})
			if hit && c.running {
				board := c.board
				u.later(func() error { return u.c.post(boardPath(board, "/chat/stop"), map[string]any{}, nil) }, nil)
			} else if hit {
				u.sendChat()
			}
		})
		foot.item(func(gtx layout.Context) layout.Dimensions {
			return u.label(gtx, or(c.usage, " "), 11, font.Normal, muted)
		})
	})
	foot.gap(6)
	body := m.Stop()
	bottom := size.Y - foot.y
	at(gtx, 0, bottom, func() { body.Add(gtx.Ops) })
	line(bottom)

	// messages
	if bottom-top < gtx.Dp(40) {
		return
	}
	at(gtx, 0, top+gtx.Dp(1), func() {
		gtx := gtx
		gtx.Constraints = layout.Exact(image.Pt(w, bottom-top-gtx.Dp(1)))
		u.messageList(gtx)
	})
}

func (u *ui) messageList(gtx layout.Context) {
	c := &u.chat
	pad := gtx.Dp(12)
	row := func(f func(*column)) layout.ListElement {
		return func(gtx layout.Context, _ int) layout.Dimensions {
			k := &column{u: u, gtx: gtx, w: gtx.Constraints.Max.X - 2*pad, y: gtx.Dp(6)}
			at(gtx, pad, 0, func() { f(k) })
			return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, k.y)}
		}
	}
	if u.quizzing() { // it may give the answer away
		row(func(k *column) {
			k.gap(24)
			k.text(tr("The chat shows once you have given your answer."), 13, font.Normal, muted)
		})(gtx, 0)
		return
	}
	n := len(c.entries) + len(c.perms)
	busy := c.running && len(c.perms) == 0
	total := n
	if busy || n == 0 {
		total++
	}
	u.chatList.Layout(gtx, total, func(gtx layout.Context, i int) layout.Dimensions {
		return row(func(k *column) {
			switch {
			case i < len(c.entries):
				u.message(k, i)
			case i < n:
				u.permissionCard(k, c.board, c.perms[i-len(c.entries)])
			case busy && c.live != "":
				u.balloon(k, "assistant", c.live)
			case busy:
				k.text(tr("✎ Claude is working…"), 12, font.Normal, pencilInk)
			default:
				k.gap(20)
				k.text(tr("What shall we work on?"), 19, font.SemiBold, workspaceInk)
				k.text(tr("Draw or select something, then ask AI to work on it."), 13, font.Normal, muted)
				k.gap(10)
				for i, prompt := range []string{"Explain my drawing", "Help me plan this idea", "Suggest improvements"} {
					if k.pills(pill{id: fmt.Sprintf("chat:starter:%d", i), text: tr(prompt), ink: workspaceAccent}) == 0 {
						u.editor("chat").SetText(tr(prompt))
						u.focusChat, u.again = true, true
					}
				}
			}
		})(gtx, i)
	})
}

func (u *ui) message(k *column, i int) {
	e := u.chat.entries[i]
	switch e.Role {
	case "user", "error":
		u.balloon(k, e.Role, e.Text)
	case "helper":
		u.helperRow(k, e.Helper)
	case "assistant":
		id := fmt.Sprint("msg:", i)
		c := u.clickable(id)
		k.item(func(gtx layout.Context) layout.Dimensions {
			return c.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				in := &column{u: u, gtx: gtx, w: k.w}
				u.balloon(in, e.Role, e.Text)
				return layout.Dimensions{Size: image.Pt(k.w, in.y)}
			})
		})
		if c.Hovered() || u.clickable(id+":copy").Hovered() {
			n := k.gtx.Dp(24)
			at(k.gtx, k.w-n, k.gtx.Dp(6), func() {
				if u.symbol(k.gtx, id+":copy", "⧉", tr("Copy"), n) {
					go writeClipboard(e.Text)
					u.say(tr("Copied"))
				}
			})
		}
	case "tool":
		s := "✎ " + e.Text
		if e.n > 1 {
			s += fmt.Sprintf(" ×%d", e.n)
		}
		k.text(s, 12, font.Normal, pencilInk)
	case "model": // which model took the request; the buttons teach: similar requests go to that model next time
		id, why, _ := strings.Cut(e.Text, " · ")
		k.text("⚙ "+modelName(id)+" · "+why, 12, font.Normal, muted)
		var ps []pill
		var names []string
		for _, m := range []string{"haiku", "sonnet", "opus"} {
			if !strings.Contains(id, m) {
				text := fmt.Sprintf(tr("Should have been %s"), modelName(m))
				if m == "haiku" {
					text = tr("Haiku would have been enough")
				}
				names = append(names, m)
				ps = append(ps, pill{id: fmt.Sprint("route:", i, m), text: text, ink: muted, off: u.quiet})
			}
		}
		if strings.HasPrefix(why, "learned: ") || strings.HasPrefix(why, "öğrendim") { // chosen just now, in either language
			return
		}
		if hit := k.pills(ps...); hit >= 0 {
			asked := ""
			for j := i; j >= 0 && asked == ""; j-- {
				if u.chat.entries[j].Role == "user" {
					asked = u.chat.entries[j].Text
				}
			}
			board, m := u.chat.board, names[hit]
			u.later(func() error { return u.c.post("/api/routes", map[string]any{"text": asked, "model": m}, nil) }, func() {
				if u.chat.board == board && i < len(u.chat.entries) {
					u.chat.entries[i].Text = id + tr(" · learned: for similar work ") + modelName(m)
				}
			})
		}
	default:
		k.text(e.Text, 12, font.Normal, muted)
	}
}

func (u *ui) balloon(k *column, role, s string) {
	back, border, ink := "#ffffff", workspaceBorder, workspaceInk
	switch role {
	case "user":
		back, border = "#f0ebff", "#e0d7fb"
	case "error":
		back, border, ink = "#fff5f5", "#ffc9c9", "#c92a2a"
	}
	k.item(func(gtx layout.Context) layout.Dimensions {
		px, py := gtx.Dp(12), gtx.Dp(10)
		m := op.Record(gtx.Ops)
		in := gtx
		in.Constraints = layout.Constraints{Max: image.Pt(max(gtx.Dp(20), k.w*92/100-2*px), 1<<20)}
		d := u.rich(in, s, 13.5, ink)
		body := m.Stop()
		size, x := d.Size.Add(image.Pt(2*px, 2*py)), 0
		if role == "user" {
			x = k.w - size.X
		}
		at(gtx, x, 0, func() {
			fill(gtx, image.Rectangle{Max: size}, 12, hex(back))
			outlined(gtx, image.Rectangle{Max: size}, 12, 1, hex(border))
			at(gtx, px, py, func() { body.Add(gtx.Ops) })
		})
		return layout.Dimensions{Size: image.Pt(k.w, size.Y)}
	})
	k.gap(5)
}

// permissionCard: Claude Code wants to write a file or run a command.
func (u *ui) permissionCard(k *column, board string, p permission) {
	k.box(hex("#fffaf0"), "#efce8b", 10, func(k *column) {
		k.text(tr("Permission required"), 12, font.SemiBold, "#9a6700")
		if p.Helper != "" {
			k.text(p.Helper, 12, font.Normal, muted)
		}
		k.text("Claude "+p.Tool, 13, font.SemiBold, "#1e1e1e")
		k.item(func(gtx layout.Context) layout.Dimensions {
			return u.write(gtx, p.Detail, 12, font.Font{Typeface: "Consolas"}, "#495057", 12)
		})
		k.gap(6)
		if len(p.Diff) > 0 {
			lines := p.Diff
			if len(lines) > 40 {
				lines = lines[:40]
			}
			for _, l := range lines {
				back, ink := color.NRGBA{255, 255, 255, 255}, "#495057"
				if strings.HasPrefix(l, "+") {
					back, ink = hex("#e6ffec"), "#1a7f37"
				} else if strings.HasPrefix(l, "-") {
					back, ink = hex("#ffebe9"), "#cf222e"
				}
				k.item(func(gtx layout.Context) layout.Dimensions {
					h := gtx.Dp(17)
					fill(gtx, image.Rect(0, 0, k.w, h), 0, back)
					gtx.Constraints = layout.Constraints{Max: image.Pt(k.w-gtx.Dp(8), h)}
					at(gtx, gtx.Dp(4), gtx.Dp(1), func() { u.write(gtx, strings.ReplaceAll(l, "\t", "  "), 11.5, font.Font{Typeface: "Consolas"}, ink, 1) })
					return layout.Dimensions{Size: image.Pt(k.w, h)}
				})
			}
			if n := len(p.Diff) - len(lines); n > 0 {
				k.text(fmt.Sprintf(tr("… %d more lines"), n), 11.5, font.Normal, muted)
			}
			k.gap(6)
		}
		ps := []pill{{id: "perm:yes:" + p.ID, text: tr("✓ Allow"), back: green}, {id: "perm:no:" + p.ID, text: tr("✕ Refuse")}}
		if p.Files {
			ps = append(ps, pill{id: "perm:always:" + p.ID, text: tr("✓ Always allow files in this work")})
		}
		if hit := k.pills(ps...); hit >= 0 {
			u.answerPermission(board, p.ID, hit != 1, hit == 2)
		}
	})
}

func (u *ui) settingsBox(k *column, s *settings) {
	k.gap(8)
	k.text(tr("How should Claude work?"), 12, font.Normal, muted)
	cli := s.Provider == "cli"
	switch k.pills(pill{id: "set:cli", text: tr("Claude Code (your subscription)"), hint: tr("Reads files, writes code"), on: cli}, pill{id: "set:api", text: tr("API key (paid)"), hint: tr("Pay per token"), on: !cli}) {
	case 0:
		u.saveSettings(map[string]any{"provider": "cli"})
	case 1:
		u.saveSettings(map[string]any{"provider": "api"})
	}
	if cli {
		if s.CLI.Note != "" {
			k.text(s.CLI.Note, 12, font.Normal, muted)
		}
	} else {
		text := tr("No key. Get one at console.anthropic.com → API Keys and paste it here.")
		switch s.KeySource {
		case "env":
			text = tr("The key comes from the environment variable ANTHROPIC_API_KEY.")
		case "file":
			text = tr("The key is saved (on this computer only).")
		}
		k.text(text, 12, font.Normal, muted)
		ed := u.editor("chat:key")
		ed.Mask, ed.SingleLine = '•', true
		sent := k.field("chat:key", "sk-ant-…", 1)
		ps := []pill{{id: "set:key", text: tr("Save"), back: purple}}
		if s.KeySource == "file" {
			ps = append(ps, pill{id: "set:clear", text: tr("Delete the saved key"), ink: "#c92a2a"})
		}
		switch hit := k.pills(ps...); {
		case hit == 1:
			u.saveSettings(map[string]any{"clear_key": true})
		case (hit == 0 || sent) && strings.TrimSpace(ed.Text()) != "":
			u.saveSettings(map[string]any{"api_key": strings.TrimSpace(ed.Text())})
			ed.SetText("")
		}
	}
	choose := func(title, field, now string, all []string) {
		if len(all) == 0 {
			return
		}
		k.text(title, 12, font.Normal, muted)
		var ps []pill
		for _, m := range all {
			text := modelName(m)
			if m == "auto" {
				text = tr("by the work")
			} else if field == "effort" {
				text = m
			}
			ps = append(ps, pill{id: "set:" + field + m, text: text, hint: m, on: m == now})
		}
		if hit := k.pills(ps...); hit >= 0 && all[hit] != now {
			u.saveSettings(map[string]any{field: all[hit]})
		}
	}
	choose("Model", "model", s.Model, s.Models)
	choose(tr("Effort"), "effort", s.Effort, s.Efforts)
}

// ---------- the strip above the board ----------

var longPath = regexp.MustCompile(`(?:[A-Za-z]:)?[\\/][^\s:]*[\\/]([^\\/\s]+)`)

func (u *ui) workStrip(gtx layout.Context) {
	was := u.strip
	defer func() { u.again = u.again || u.strip != was }() // the cards make room for it
	if u.strip = (image.Rectangle{}); len(u.work) == 0 {
		return
	}
	t := u.work[0]
	rank := func(x *task) (n int) {
		if len(x.Perms) > 0 {
			n = 2
		}
		if x.Board == u.doc.id {
			n++
		}
		return
	}
	for _, x := range u.work {
		if rank(x) > rank(t) {
			t = x
		}
	}
	here, where := t.Board == u.doc.id, ""
	if !here {
		where = " · " + or(t.Title, t.Board)
	}
	text, c := tr("Claude is working")+where+" · "+longPath.ReplaceAllString(or(t.Step, tr("started")), "$1"), "#1971c2"
	var ps []pill
	if len(t.Perms) > 0 {
		p := t.Perms[0]
		text, c = tr("Claude asks for permission")+where+" · "+strings.TrimPrefix(strings.TrimSuffix(p.Tool, " istiyor"), "wants to ")+": "+longPath.ReplaceAllString(p.Detail, "$1"), "#e8590c"
		if n := len(t.Perms) - 1; n > 0 {
			text += fmt.Sprintf(" (+%d)", n)
		}
		ps = append(ps, pill{id: "strip:yes", text: tr("✓ Allow"), hint: p.Detail, back: green}, pill{id: "strip:no", text: tr("✕ Refuse")})
	}
	if !here {
		ps = append(ps, pill{id: "strip:go", text: tr("Go to the board")})
	} else if !u.chatOpen {
		ps = append(ps, pill{id: "strip:chat", text: tr("Chat")})
	}
	u.strip = u.island(gtx, &u.tags[9], func(s image.Point) image.Point { return image.Pt(u.middle()-s.X/2, max(u.stripTop, u.bars+gtx.Dp(8))) }, func(gtx layout.Context) layout.Dimensions {
		h := gtx.Dp(28)
		room := max(gtx.Dp(200), u.size.X-int(u.side()+u.right())-gtx.Dp(40))
		m := op.Record(gtx.Ops)
		in := gtx
		in.Constraints = layout.Constraints{Max: image.Pt(room, h)}
		hit, buttons := u.pills(in, ps)
		body := m.Stop()
		in.Constraints.Max.X = max(gtx.Dp(80), min(gtx.Dp(560), room-buttons.Size.X-gtx.Dp(40)))
		fill(gtx, image.Rect(gtx.Dp(6), h/2-gtx.Dp(4), gtx.Dp(14), h/2+gtx.Dp(4)), 4, hex(c))
		x := gtx.Dp(22)
		at(gtx, x, gtx.Dp(5), func() { x += u.label(in, text, 13, font.Normal, "#1e1e1e").Size.X + gtx.Dp(10) })
		if len(ps) > 0 {
			at(gtx, x, 0, func() { body.Add(gtx.Ops) })
			x += buttons.Size.X
		}
		if hit >= 0 {
			switch ps[hit].id {
			case "strip:yes", "strip:no":
				u.answerPermission(t.Board, t.Perms[0].ID, hit == 0, false)
			case "strip:go":
				u.goTo(t.Board)
			case "strip:chat":
				u.openChat(true)
			}
		}
		return layout.Dimensions{Size: image.Pt(x, max(h, buttons.Size.Y))}
	})
}
