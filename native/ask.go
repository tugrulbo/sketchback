package main

// ask.go: "? Sor": why is this so? The server gathers the evidence about the selected elements or lines of code (why.go; no
// tokens); "Ask Claude" sends the question together with it.

import (
	"fmt"
	"image"
	"net/url"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
)

type whyRow struct {
	Kind  string    `json:"kind"`
	Text  string    `json:"text"`
	Time  time.Time `json:"time"`
	ID    string    `json:"id"`
	File  string    `json:"file"`
	From  int       `json:"from"`
	To    int       `json:"to"`
	Board string    `json:"board"`
	URL   string    `json:"url"`
}

type asking struct {
	board       string
	ids         []string
	file, lines string
	title       string
	rows        []whyRow
	loaded      bool
}

var whyIcons = map[string]string{"what": "▸", "made": "+", "edit": "✎", "ask": "”", "said": "”", "read": "◎", "link": "⟷", "arrow": "↔", "group": "▣", "code": "‹›", "note": "✎",
	"commit": "⎇", "claude": "◆", "source": "↗", "unsaved": "•", "box": "▢", "def": "ƒ", "caller": "↖", "callee": "↘"}

func (u *ui) openAsk(a *asking) {
	if u.doc == nil {
		return
	}
	u.closeCard()
	a.board = u.doc.id
	u.card, u.ask, u.focusField = "ask", a, "card:ask"
	q := "ids=" + url.QueryEscape(strings.Join(a.ids, ","))
	if a.file != "" {
		q = "file=" + url.QueryEscape(a.file) + "&lines=" + url.QueryEscape(a.lines)
	}
	go func() {
		var v struct {
			Title string   `json:"title"`
			Rows  []whyRow `json:"rows"`
		}
		err := u.waitSaved(a.board)
		if err == nil {
			err = u.c.get(boardPath(a.board, "/why?"+q), &v)
		}
		u.mu.Lock()
		defer u.mu.Unlock()
		if u.ask != a {
			return
		}
		if a.loaded = true; err != nil {
			u.cardError = err.Error()
		}
		a.title, a.rows = v.Title, v.Rows
		u.refresh()
	}()
}

func (u *ui) sendAsk() {
	a := u.ask
	text := or(strings.TrimSpace(u.editor("card:ask").Text()), tr("What is this, and why is it so?"))
	what := map[string]any{"ids": a.ids}
	if a.file != "" {
		what = map[string]any{"file": a.file, "lines": a.lines}
	}
	u.cardSend(func() error { return u.tell(a.board, "/chat", map[string]any{"text": text, "ask": what}) }, func() {
		if u.ask == a {
			u.closeCard()
			u.openChat(true)
		}
	})
}

func since(t, now time.Time) string {
	switch s := now.Sub(t); {
	case t.IsZero():
		return ""
	case s < time.Minute:
		return tr("just now")
	case s < time.Hour:
		return fmt.Sprintf(tr("%.0f min ago"), s.Minutes())
	case s < 24*time.Hour:
		return fmt.Sprintf(tr("%.0f h ago"), s.Hours())
	}
	t = t.Local()
	return fmt.Sprint(t.Day(), " ", shortMonth(t.Month()))
}

func (u *ui) askCard(gtx layout.Context) {
	a := u.ask
	if a == nil {
		return
	}
	u.island(gtx, &u.tags[20], func(s image.Point) image.Point {
		x := u.middle() - s.X/2
		return image.Pt(max(int(u.side())+gtx.Dp(8), x), u.bars+gtx.Dp(12))
	}, func(gtx layout.Context) layout.Dimensions {
		w := max(gtx.Dp(200), min(gtx.Dp(480), u.room()))
		pad, most := gtx.Dp(8), max(gtx.Dp(200), u.size.Y-u.rise-u.bars-gtx.Dp(80))
		sent, hit := false, -1
		m := op.Record(gtx.Ops)
		foot := &column{u: u, gtx: gtx, w: w - 2*pad}
		foot.trouble()
		sent = foot.field("card:ask", tr("What is this, and why is it so?"), 1)
		hit = foot.pills(pill{id: "ask:send", text: tr("Ask Claude"), hint: tr("Sends the question together with this evidence"), back: purple})
		bottom := m.Stop()
		gtx.Constraints = layout.Constraints{Min: image.Pt(w, 0), Max: image.Pt(w, most-foot.y-gtx.Dp(8))}
		d := u.scrolled(gtx, "card:ask", func(c *column) {
			if c.head(tr("? Why   ")+a.title, "#1f2328", "card:close") {
				u.closeCard()
				return
			}
			switch {
			case !a.loaded:
				c.text(tr("Gathering the evidence…"), 13, font.Normal, muted)
			case len(a.rows) == 0 && u.cardError == "":
				c.text(tr("No evidence was found: you can ask Claude"), 13, font.Normal, muted)
			}
			for i := range a.rows {
				u.whyLine(c, i, &a.rows[i], len(a.ids) > 0)
			}
		})
		at(gtx, pad, d.Size.Y+gtx.Dp(4), func() { bottom.Add(gtx.Ops) })
		if u.ask == a && (sent || hit == 0) {
			u.sendAsk()
		}
		return layout.Dimensions{Size: image.Pt(w, d.Size.Y+gtx.Dp(4)+foot.y)}
	})
}

func (u *ui) whyLine(c *column, i int, r *whyRow, drawn bool) {
	text, tail, weight, ink := r.Text, "", font.Normal, "#1f2328"
	var open func()
	switch {
	case r.File != "" && u.area != nil:
		lines := [2]int{r.From, or(r.To, r.From)}
		open = func() { u.openFile(r.File, lines) }
		if r.Kind == "code" {
			ink = "#0969da"
		} else if r.From > 0 {
			tail = fmt.Sprintf("%s:%d", baseName(r.File), r.From)
		}
	case r.Board != "":
		tail = tr("↗ board")
		open = func() { u.goTo(r.Board) }
	case strings.HasPrefix(r.URL, "https://"), strings.HasPrefix(r.URL, "http://"):
		if at, err := url.Parse(r.URL); err == nil {
			tail = "↗ " + at.Hostname()
			open = func() { go openLink(r.URL) }
		}
	}
	if r.Kind == "what" {
		weight = font.SemiBold
		if i > 0 {
			c.gap(6)
		}
	}
	if r.Kind == "def" {
		text = tr("definition: ") + text
	}
	id := fmt.Sprint("why:", i)
	c.item(func(gtx layout.Context) layout.Dimensions {
		x := gtx.Dp(22)
		in := gtx
		in.Constraints = layout.Constraints{Max: image.Pt(c.w/2, gtx.Dp(24))}
		m := op.Record(gtx.Ops)
		when := u.label(in, since(r.Time, gtx.Now), 11, font.Normal, muted)
		small := m.Stop()
		in.Constraints = layout.Constraints{Max: image.Pt(c.w-x-when.Size.X-gtx.Dp(10), 1<<20)}
		m = op.Record(gtx.Ops)
		d := u.para(in, text, 13, weight, ink)
		h := d.Size.Y
		if tail != "" {
			at(gtx, 0, h, func() { h += u.label(in, tail, 12, font.Normal, "#0969da").Size.Y })
		}
		body := m.Stop()
		size := image.Pt(c.w, h+gtx.Dp(6))
		over := color0
		if open != nil {
			over = hover
		}
		hit, _ := u.button(gtx, id, "", size, color0, over, func(gtx layout.Context) layout.Dimensions {
			free := gtx
			free.Constraints.Min = image.Point{}
			at(gtx, gtx.Dp(2), gtx.Dp(3), func() { u.label(free, or(whyIcons[r.Kind], "·"), 13, font.Normal, muted) })
			at(gtx, x, gtx.Dp(3), func() { body.Add(gtx.Ops) })
			at(gtx, c.w-when.Size.X-gtx.Dp(2), gtx.Dp(4), func() { small.Add(gtx.Ops) })
			return layout.Dimensions{Size: size}
		})
		if r.ID != "" && drawn && u.clickable(id).Hovered() {
			u.light(r.ID)
		}
		if hit && open != nil {
			open()
		}
		return layout.Dimensions{Size: size}
	})
}
