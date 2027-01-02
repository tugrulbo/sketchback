package main

// talk.go: "Say": what the user says while drawing. The server ties every sentence to what was drawn
// or pointed at meanwhile (speech.go), and Claude Code can listen and answer here. The words are typed: not every language of
// the app has a recognizer in Windows that a program can use.

import (
	"errors"
	"fmt"
	"image"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
)

const pointTime = 400 * time.Millisecond // resting this long on an element points at it

type spoken struct {
	ID       string   `json:"id"`
	Text     string   `json:"text"`
	Where    string   `json:"where"`
	Elements []string `json:"elements"`
	Pointed  []string `json:"pointed"`

	known []string
	reply string // of Claude, instead of a sentence
}

type stay struct {
	id       string
	from, to time.Time
}

type talk struct {
	board     string
	lines     []*spoken
	listening bool
	began     time.Time // of the sentence that is being written
	stays     []stay    // where the mouse rested
	trouble   string
	edit      string // the sentence that is being corrected
}

func (u *ui) openTalk() {
	if u.talk != nil {
		u.closeTalk()
		return
	}
	if u.doc == nil {
		return
	}
	t := &talk{board: u.doc.id}
	u.talk, u.focusField, u.again = t, "talk", true
	go func() {
		var v []*spoken
		err := u.c.get(boardPath(t.board, "/speech"), &v)
		u.mu.Lock()
		defer u.mu.Unlock()
		if err == nil && u.talk == t {
			t.lines = append(v, t.lines...)
			u.refresh()
		}
	}()
}

func (u *ui) closeTalk() {
	t := u.talk
	if t == nil {
		return
	}
	u.talk, u.again = nil, true
	delete(u.editors, "talk")
	delete(u.editors, "talk:edit")
	if !t.began.IsZero() || len(t.lines) > 0 {
		go func() { _ = u.speak(t.board, map[string]any{"end": true}, nil) }()
	}
}

// speak sends to the server; a sentence that starts with "Claude, …" reaches Claude, so trials keep everything here.
func (u *ui) speak(board string, body map[string]any, out any) error {
	if u.quiet {
		return errQuiet
	}
	return u.c.post(boardPath(board, "/speech"), body, out)
}

// rested notes which element the mouse is on.
func (u *ui) rested() {
	t := u.talk
	if t == nil || !u.over || u.act != nil {
		return
	}
	id := ""
	if e := u.top(u.toBoard(u.mouse)); e != nil {
		id = e.ID
	}
	if n := len(t.stays); n > 0 {
		t.stays[n-1].to = u.now
		if t.stays[n-1].id == id {
			return
		}
	}
	t.stays = append(t.stays, stay{id, u.now, u.now})
	t.stays = t.stays[max(0, len(t.stays)-200):]
}

func (t *talk) pointed(since, now time.Time) []string {
	out, total := []string{}, map[string]time.Duration{}
	for i, s := range t.stays {
		if i == len(t.stays)-1 {
			s.to = now // it still rests there
		}
		if s.from.Before(since) {
			s.from = since
		}
		if d := s.to.Sub(s.from); s.id != "" && d > 0 {
			before := total[s.id]
			if total[s.id] = before + d; before < pointTime && before+d >= pointTime {
				out = append(out, s.id)
			}
		}
	}
	return out
}

func (u *ui) sayIt() {
	t, ed := u.talk, u.editor("talk")
	text := strings.TrimSpace(ed.Text())
	if text == "" {
		return
	}
	from := t.began
	if from.IsZero() {
		from = u.now
	}
	body := map[string]any{"text": text, "ms": u.now.Sub(from).Milliseconds(), "pointed": t.pointed(from.Add(-time.Second), u.now)}
	ed.SetText("")
	t.began, t.trouble = time.Time{}, ""
	go func() {
		var v struct {
			Speech *spoken
			Where  string
			Known  []struct {
				Name     string
				Boards   int
				Decision string
			}
		}
		err := u.waitSaved(t.board) // the server ties the words to what it knows is drawn
		if err == nil {
			err = u.speak(t.board, body, &v)
		}
		u.mu.Lock()
		defer u.mu.Unlock()
		if err == nil && v.Speech == nil {
			err = errors.New(tr("the words could not be saved"))
		}
		if err != nil {
			t.trouble = err.Error()
			if u.talk == t && ed.Text() == "" {
				ed.SetText(text)
			}
		} else {
			v.Speech.Where = v.Where
			for _, k := range v.Known {
				s := fmt.Sprintf(tr("✓ In the brain: %s, on %d boards"), k.Name, k.Boards)
				if k.Decision != "" {
					s += tr(" · decision: ") + k.Decision
				}
				v.Speech.known = append(v.Speech.known, s)
			}
			t.lines = append(t.lines, v.Speech)
		}
		u.refresh()
	}()
}

// correct changes a sentence; without a text it goes away.
func (u *ui) correct(x *spoken, text string) {
	t := u.talk
	t.edit = ""
	delete(u.editors, "talk:edit")
	if text == x.Text {
		return
	}
	go func() {
		err := u.speak(t.board, map[string]any{"id": x.ID, "text": text}, nil)
		u.mu.Lock()
		defer u.mu.Unlock()
		if err != nil {
			t.trouble = err.Error()
		} else if x.Text = text; text == "" {
			var left []*spoken
			for _, o := range t.lines {
				if o != x {
					left = append(left, o)
				}
			}
			t.lines = left
		}
		u.refresh()
	}()
}

// heardSpeech takes the events about speech: Claude listens, answers, or a sentence got tied to a later drawing.
func (u *ui) heardSpeech(ev serverEvent) {
	t := u.talk
	if t == nil || t.board != ev.Board {
		return
	}
	switch {
	case ev.Reply != "":
		t.lines = append(t.lines, &spoken{reply: ev.Reply})
	case ev.Speech != nil:
		for _, x := range t.lines {
			if x.ID == ev.Speech.ID {
				x.Text, x.Elements, x.Pointed, x.Where = ev.Speech.Text, ev.Speech.Elements, ev.Speech.Pointed, ev.Where
			}
		}
	default:
		t.listening = ev.Listening
	}
}

func (u *ui) talkCard(gtx layout.Context) {
	t := u.talk
	if t == nil {
		return
	}
	if t.board != u.doc.id {
		u.closeTalk()
		return
	}
	u.island(gtx, &u.tags[23], func(s image.Point) image.Point {
		p := image.Pt(u.size.X-int(u.right())-s.X-gtx.Dp(12), u.size.Y-s.Y-gtx.Dp(20))
		if u.toolsAt.Max.X+gtx.Dp(8) > p.X && !u.toolsAt.Empty() {
			p.Y = u.toolsAt.Min.Y - s.Y - gtx.Dp(8)
		}
		return p
	}, func(gtx layout.Context) layout.Dimensions {
		w := max(gtx.Dp(160), min(gtx.Dp(340), u.room()))
		gtx.Constraints = layout.Constraints{Min: image.Pt(w, 0), Max: image.Pt(w, max(gtx.Dp(160), u.size.Y/2))}
		return u.scrolled(gtx, "talk", func(c *column) {
			if c.head(tr("Say it while you draw"), "#862e9c", "talk:close") {
				u.closeTalk()
				return
			}
			if t.trouble != "" {
				c.text(t.trouble, 13, font.Normal, "#c92a2a")
			}
			said := false
			for i, x := range t.lines {
				said = said || x.ID != ""
				if i >= len(t.lines)-6 {
					u.spokenLine(c, x, i)
				}
			}
			switch {
			case t.listening:
				c.text(tr("Claude is listening."), 11.5, font.Normal, muted)
			case len(t.lines) == 0:
				c.text(tr("Write while you draw: “this stock feeds sales”. I tie it to what you draw or point at with the mouse."), 12, font.Normal, muted)
			}
			sent := c.field("talk", tr("What are you drawing?"), 1)
			if now := u.editor("talk").Text(); now != "" && t.began.IsZero() && !sent {
				t.began = u.now.Add(-pointTime)
				go func() { _ = u.speak(t.board, map[string]any{"speaking": true}, nil) }()
			} else if now == "" {
				t.began = time.Time{}
			}
			if sent {
				u.sayIt()
				u.focusField = "talk"
			}
			if said {
				if c.pills(pill{id: "talk:map", text: tr("Finish and map"), back: purple}) == 0 {
					u.closeTalk()
					u.requestMap(nil)
				}
			}
		})
	})
}

func (u *ui) spokenLine(c *column, x *spoken, i int) {
	t := u.talk
	if x.reply != "" {
		c.box(hex("#f8f0fc"), "", 7, func(c *column) { c.text(x.reply, 13, font.Normal, "#1e1e1e") })
		return
	}
	if t.edit == x.ID {
		text := c.edit("talk:edit", x.Text, tr("Empty deletes it"), 1)
		if hit := c.pills(pill{id: "talk:save", text: tr("Save"), back: green}, pill{id: "talk:cancel", text: tr("Cancel")}); hit == 0 {
			u.correct(x, text)
		} else if hit == 1 {
			t.edit = ""
			delete(u.editors, "talk:edit")
		}
		return
	}
	id := fmt.Sprint("talk:line", i)
	ids := append(append([]string{}, x.Elements...), x.Pointed...)
	u.readingRow(c, id, reading{Text: x.Text, Elements: ids}, "#f8f9fa")
	if x.Where != "" {
		c.text("→ "+x.Where, 11.5, font.Normal, "#862e9c")
	}
	for _, k := range x.known {
		c.text(k, 11.5, font.Normal, "#2b8a3e")
	}
	if c.pills(pill{id: id + ":fix", text: tr("Correct"), ink: softInk, plain: true}) == 0 {
		t.edit, u.focusField, u.again = x.ID, "talk:edit", true
	}
}
