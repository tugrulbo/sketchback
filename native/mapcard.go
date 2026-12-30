package main

// mapcard.go: "Map": Claude says what it read from the drawing, the user confirms or corrects it.

import (
	"fmt"
	"image"
	"regexp"
	"slices"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
)

type reading struct {
	Text     string   `json:"text"`
	Elements []string `json:"elements"`
	Fit      string   `json:"fit"`
	Against  string   `json:"against"`
}

type reply struct {
	Question string `json:"question"`
	Answer   string `json:"answer"`
}

type newDecision struct {
	Old  string    `json:"old"`
	New  string    `json:"new"`
	Why  string    `json:"why"`
	Time time.Time `json:"time"`
}

type boardMap struct {
	Summary   string          `json:"summary"`
	Mapped    string          `json:"mapped"` // sent back as it came
	Reading   []reading       `json:"reading"`
	Unsure    []string        `json:"unsure"`
	Order     []orderQuestion `json:"order"`
	Ideas     []string        `json:"suggestions"`
	Decisions []string        `json:"decisions"`
	Open      []string        `json:"open"`
	Changes   []newDecision   `json:"changes"`
	Replies   []reply         `json:"replies"`
	Confirmed bool            `json:"confirmed"`
	Links     []struct {
		From, Verb, To string
		Elements       []string
		Confirmed      *time.Time
	} `json:"links"`
	Same   []struct{ Name, Also string } `json:"same"`
	Recall []recallItem                  `json:"recall"`
}

// boardBrain is what the brain knows about a board.
type boardBrain struct {
	ID         string        `json:"id"`
	Title      string        `json:"title"`
	Count      int           `json:"count"`
	Pencil     int           `json:"pencil"` // suggestions that wait
	Map        *boardMap     `json:"map"`
	Stale      bool          `json:"stale"`
	Asked      bool          `json:"asked"`
	Changed    []newDecision `json:"changed"`
	Idle       int           `json:"idle"` // days
	Faded      bool          `json:"faded"`
	Archivable bool          `json:"archivable"`
	Archived   bool          `json:"archived"`
}

func (u *ui) loadBrain() {
	var v knowledge
	u.mu.Lock()
	drawn := u.drawn
	u.mu.Unlock()
	if u.c.get("/api/brain", &v) != nil {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.know, u.brain = v, map[string]*boardBrain{}
	if u.brainOn {
		go u.readBrain()
	}
	for _, p := range v.Projects {
		for _, b := range p.Boards {
			u.brain[b.ID] = b
		}
	}
	if b := u.info(); b != nil && b.Map != nil && u.drawn != drawn { // drawn while the answer was on its way
		b.Stale = true
	}
	u.newMap()
	u.refresh()
}

func (u *ui) info() *boardBrain {
	if u.doc == nil {
		return nil
	}
	return u.brain[u.doc.id]
}

// newMap opens the card when a map of the open board arrives.
func (u *ui) newMap() {
	mapped := ""
	if b := u.info(); b != nil && b.Map != nil {
		mapped = b.Map.Mapped
	}
	if u.mapBoard == u.doc.idOrNone() && mapped == u.mapSeen {
		u.mapKnown = u.mapKnown || u.info() != nil
		return
	}
	u.mapOpen = u.mapBoard == u.doc.idOrNone() && mapped != "" && u.mapKnown
	u.mapBoard, u.mapSeen, u.mapKnown, u.mapError, u.picks = u.doc.idOrNone(), mapped, u.info() != nil, "", map[string]string{}
	for id := range u.editors {
		if strings.HasPrefix(id, "map:") {
			delete(u.editors, id)
		}
	}
}

func (d *doc) idOrNone() string {
	if d == nil {
		return ""
	}
	return d.id
}

// drew: the drawing changed, so its map is old. The server finds the same; this shows it at once.
func (u *ui) drew() {
	u.drawn++
	if b := u.info(); b != nil && b.Map != nil {
		b.Stale = true
	}
}

// mapPhase: none | reading | waiting | failed | fresh | stale
func (u *ui) mapPhase() string {
	b := u.info()
	switch {
	case u.doc != nil && u.sending == u.doc.id || b != nil && b.Asked && u.chat.running:
		return "reading"
	case b != nil && b.Asked && u.claudeReady():
		return "failed"
	case b != nil && b.Asked:
		return "waiting"
	case b == nil || b.Map == nil:
		return "none"
	case b.Stale:
		return "stale"
	}
	return "fresh"
}

func (u *ui) mapShown() bool { return u.mapOpen && (u.mapPhase() != "none" || u.mapError != "") }

func (u *ui) requestMap(replies []reply) {
	if u.sending != "" || u.doc == nil {
		return
	}
	u.finishTyping()
	board := u.doc.id
	u.sending, u.mapError, u.mapOpen = board, "", true
	if replies == nil {
		replies = []reply{}
	}
	go func() {
		for range 3000 { // Claude may still be finishing its last sentence
			u.mu.Lock()
			busy := u.chat.board == board && u.chat.running && !u.quiet
			u.mu.Unlock()
			if !busy {
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
		err := u.tell(board, "/map", map[string]any{"replies": replies})
		u.loadBrain()
		u.mu.Lock()
		defer u.mu.Unlock()
		if u.sending = ""; err != nil && u.mapBoard == board {
			u.mapError = err.Error()
		}
		u.refresh()
	}()
}

func (u *ui) confirmMap(b *boardBrain) {
	id, mapped := b.ID, b.Map.Mapped
	go func() {
		err := u.waitSaved(id)
		if err == nil {
			err = u.c.post(boardPath(id, "/map/confirm"), map[string]any{"mapped": mapped}, nil)
		}
		u.loadBrain()
		u.mu.Lock()
		defer u.mu.Unlock()
		if err != nil && u.mapBoard == id {
			u.mapError = err.Error()
		}
		u.refresh()
	}()
}

func conflictQuestion(r reading) string {
	return fmt.Sprintf(`Contradiction: new "%s" ↔ earlier "%s"`, r.Text, r.Against)
}

var conflictText = regexp.MustCompile(`^Contradiction: new "(.*)" ↔ earlier "(.*)"$`)

// shownReply is a question or an answer as the user reads it: the words that go to the server are English in every language.
func shownReply(s string) string {
	if m := conflictText.FindStringSubmatch(s); m != nil {
		return fmt.Sprintf(tr(`Contradiction: new "%s" ↔ earlier "%s"`), m[1], m[2])
	}
	side, why, found := strings.Cut(s, "; reason: ")
	if side = tr(side); found {
		return side + tr("; reason: ") + why
	}
	for _, start := range []string{"Recall question: ", "not so any more: ", orderAsk} {
		if rest, ok := strings.CutPrefix(side, start); ok {
			return tr(start) + rest
		}
	}
	return side
}

// conflicts are the readings that contradict an old decision and are not settled; rest are the others.
func (m *boardMap) conflicts() (open, rest []reading) {
	for _, r := range m.Reading {
		q := conflictQuestion(r)
		if r.Fit == "conflicts" && !slices.ContainsFunc(m.Replies, func(a reply) bool { return a.Question == q }) {
			open = append(open, r)
		} else {
			rest = append(rest, r)
		}
	}
	return
}

// collect is what the user wrote and chose on the card.
func (u *ui) collect(m *boardMap) (out []reply) {
	typed := func(q string) string {
		if e := u.editors["map:"+q]; e != nil {
			return strings.TrimSpace(e.Text())
		}
		return ""
	}
	open, _ := m.conflicts()
	for _, r := range open {
		q := conflictQuestion(r)
		if side := u.picks[q]; side != "" {
			if why := typed(q); why != "" {
				side += "; reason: " + why
			}
			out = append(out, reply{q, side})
		}
	}
	for _, q := range m.Order {
		if a := u.orderAnswer(q); a != "" && !m.Confirmed {
			out = append(out, reply{q.question(), a})
		}
	}
	for _, q := range append(slices.Clone(m.Unsure), "") {
		if a := typed(q); a != "" && (q == "" || !m.Confirmed) {
			out = append(out, reply{q, a})
		}
	}
	return
}

// topButtons are Map and, while the panel is closed, the chat.
func (u *ui) topButtons(gtx layout.Context) {
	phase := u.mapPhase()
	text := map[string]string{"reading": tr("Reading…"), "waiting": tr("Waiting…"), "fresh": tr("How I read it")}[phase]
	p := pill{id: "map:button", text: or(text, tr("Map")), hint: tr("Let Claude read the board and show what it understood"), back: purple}
	if phase == "fresh" {
		p.back, p.ink, p.hint = hex("#ffffff"), pencilInk, tr("What Claude understood from this board")
	}
	if len(u.doc.els) == 0 {
		p.back, p.ink, p.off, p.hint = hex("#ffffff"), "#ced4da", true, tr("First write or draw something")
	}
	ps := []pill{p}
	if t := u.doc.tour; t != nil && len(t.Steps) > 0 {
		p := pill{id: "tour:play", text: tr("▶ Walkthrough"), hint: tr("Let Claude explain this board step by step"), ink: "#862e9c"}
		if u.tourNew {
			p.back = hex("#f3d9fa")
		}
		ps = append(ps, p)
	}
	ps = append(ps, pill{id: "talk:open", text: tr("Say"), hint: tr("Write what you are drawing while you draw; the words are tied to the drawing"), on: u.talk != nil, plain: true})
	if !u.chatOpen && u.area == nil {
		ps = append(ps, pill{id: "chat:open", text: "Claude", hint: tr("Chat with Claude"), ink: pencilInk, plain: true})
	}
	r := u.island(gtx, &u.tags[8], func(s image.Point) image.Point {
		x := u.size.X - int(u.right()) - s.X - gtx.Dp(12)
		y := u.ceiling() + gtx.Dp(12)
		if x < u.toolsEnd+gtx.Dp(8) {
			y = u.bars + gtx.Dp(8)
		}
		return image.Pt(x, y)
	}, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Constraints{Max: image.Pt(gtx.Dp(420), gtx.Dp(28))}
		hit, d := u.pills(gtx, ps)
		switch {
		case hit > 0:
			switch ps[hit].id {
			case "chat:open":
				u.openChat(true)
			case "talk:open":
				u.openTalk()
			case "tour:play":
				u.playTour()
			}
		case hit == 0 && (phase == "none" || phase == "stale" && !u.mapOpen):
			u.requestMap(nil)
		case hit == 0 && phase == "stale":
			u.requestMap(u.collect(u.info().Map))
		case hit == 0:
			u.mapOpen = !u.mapOpen
		}
		return d
	})
	u.topEnd, u.stripTop = r.Max.Y, 0
	if r.Min.Y > u.bars || u.toolsEnd == 0 { // the strip stays below the actions when drawing tools are at the bottom
		u.stripTop = r.Max.Y + gtx.Dp(8)
	}
	if u.strip.Max.X > u.size.X-int(u.right())-gtx.Dp(372) { // it reaches the cards on the right
		u.topEnd = max(u.topEnd, u.strip.Max.Y)
	}
}

var fits = map[string][3]string{"new": {"new", "#d0ebff", "#1864ab"}, "fits": {"fits", "#d3f9d8", "#2b8a3e"}, "conflicts": {"contradicts", "#ffe3e3", "#c92a2a"},
	"ok": {"confirmed", "#d3f9d8", "#2b8a3e"}, "guess": {"not confirmed", "#e9ecef", "#495057"}}

func (u *ui) readingRow(c *column, id string, r reading, back string) {
	k := u.clickable(id)
	if k.Clicked(c.gtx) && len(r.Elements) > 0 {
		u.reveal(r.Elements)
	}
	if k.Hovered() && len(r.Elements) > 0 {
		u.light(r.Elements...)
		back = "#eebefa"
	}
	c.item(func(gtx layout.Context) layout.Dimensions {
		px, py := gtx.Dp(8), gtx.Dp(5)
		tag, wide := fits[r.Fit], 0
		tag[0] = tr(tag[0])
		m := op.Record(gtx.Ops)
		if tag[0] != "" {
			t := gtx
			d := u.write(t, tag[0], 11, font.Font{Typeface: "Segoe UI"}, tag[2], 1)
			wide = d.Size.X + gtx.Dp(14)
		}
		badge := m.Stop()
		m = op.Record(gtx.Ops)
		in := gtx
		in.Constraints.Max.X = c.w - 2*px - wide - gtx.Dp(6)
		d := u.para(in, r.Text, 13, font.Normal, "#1e1e1e")
		body := m.Stop()
		size := image.Pt(c.w, max(gtx.Dp(28), d.Size.Y+2*py))
		gtx.Constraints = layout.Exact(size)
		return k.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			semantic.LabelOp(id).Add(gtx.Ops)
			fill(gtx, image.Rectangle{Max: size}, 6, hex(back))
			if len(r.Elements) > 0 {
				pointer.CursorPointer.Add(gtx.Ops)
			}
			at(gtx, px, (size.Y-d.Size.Y)/2, func() { body.Add(gtx.Ops) })
			if wide > 0 {
				at(gtx, c.w-px-wide, py, func() {
					fill(gtx, image.Rect(0, 0, wide, gtx.Dp(18)), 9, hex(tag[1]))
					at(gtx, gtx.Dp(7), gtx.Dp(1), func() { badge.Add(gtx.Ops) })
				})
			}
			return layout.Dimensions{Size: size}
		})
	})
	c.gap(3)
}

func (u *ui) mapCard(gtx layout.Context) {
	if !u.mapShown() {
		return
	}
	phase, b := u.mapPhase(), u.info()
	r := u.island(gtx, &u.tags[7], func(s image.Point) image.Point {
		return image.Pt(u.size.X-int(u.right())-s.X-gtx.Dp(12), u.topEnd+gtx.Dp(8))
	}, func(gtx layout.Context) layout.Dimensions {
		w := max(gtx.Dp(160), min(gtx.Dp(348), u.room()))
		gtx.Constraints = layout.Constraints{Min: image.Pt(w, 0), Max: image.Pt(w, max(gtx.Dp(120), u.size.Y-u.topEnd-gtx.Dp(90)))}
		return u.scrolled(gtx, "map", func(c *column) {
			title := tr("How I read it")
			switch {
			case phase == "reading":
				title = tr("Reading…")
			case phase == "waiting":
				title = tr("Waiting to be mapped")
			case phase == "failed" || b == nil || b.Map == nil:
				title = tr("Map")
			}
			if c.head(title, "#862e9c", "map:close") {
				u.mapOpen = false
			}
			if u.mapError != "" {
				c.box(hex("#fff5f5"), "", 7, func(c *column) { c.text(u.mapError, 13, font.Normal, "#c92a2a") })
			}
			switch {
			case phase == "reading":
				c.text(tr("I am looking at what you drew; what I understood will be here in a moment."), 13.5, font.Normal, "#1e1e1e")
			case phase == "waiting":
				c.text(tr("Your request is saved. Write “map” to Claude Code; what I understood will show up here."), 13.5, font.Normal, "#1e1e1e")
				if c.pills(pill{id: "map:key", text: tr("Let it work inside the app: settings"), ink: "#862e9c"}) == 0 {
					u.openChat(true)
					u.chat.gear = true
				}
			case phase == "failed":
				c.text(tr("The mapping did not finish."), 13.5, font.Normal, "#1e1e1e")
				if c.pills(pill{id: "map:again", text: tr("Try again"), back: purple}) == 0 {
					u.requestMap(nil)
				}
			case b != nil && b.Map != nil:
				if phase == "stale" {
					c.text(tr("The board changed after this map."), 12.5, font.Normal, "#e8590c")
				}
				u.mapBody(c, b, phase)
			case u.mapError != "":
				if c.pills(pill{id: "map:again", text: tr("Try again"), back: purple}) == 0 {
					u.requestMap(nil)
				}
			}
		})
	})
	u.cardsLeft = r.Min.X
}

var months = []string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"}

func (u *ui) mapBody(c *column, b *boardBrain, phase string) {
	m, sent := b.Map, false
	ink := "#1e1e1e"
	list := func(title, mark, color string, items []string) {
		if len(items) == 0 {
			return
		}
		c.title(title, muted)
		for _, s := range items {
			c.text(mark+s, 13.5, font.Normal, color)
		}
	}
	c.text(m.Summary, 14, font.Normal, ink)
	open, rest := m.conflicts()
	if len(open) > 0 {
		c.title(tr("This contradicts an earlier decision: which one holds?"), "#c92a2a")
	}
	for i, r := range open {
		q := conflictQuestion(r)
		c.box(hex("#ffffff"), "#ffc9c9", 6, func(c *column) {
			u.readingRow(c, fmt.Sprint("map:clash", i), r, "#fff5f5")
			c.text(tr("Earlier decision: “")+r.Against+"”", 13, font.Normal, ink)
			sides := []string{"the new one holds", "keep the old one"}
			hit := c.pills(pill{id: fmt.Sprint("map:new", i), text: tr("The new one holds"), on: u.picks[q] == sides[0]}, pill{id: fmt.Sprint("map:old", i), text: tr("Keep the old one"), on: u.picks[q] == sides[1]})
			if hit >= 0 {
				if u.picks[q] == sides[hit] {
					delete(u.picks, q)
				} else {
					u.picks[q] = sides[hit]
				}
			}
			if u.picks[q] != "" {
				sent = c.field("map:"+q, tr("Why? (if you like)"), 1) || sent
			}
		})
	}
	if len(rest) > 0 {
		c.title(tr("This is how I read your drawing"), muted)
		for i, r := range rest {
			u.readingRow(c, fmt.Sprint("map:read", i), r, "#f8f0fc")
		}
	}
	if len(m.Links) > 0 {
		c.title(tr("Links in the map"), muted)
		for i, l := range m.Links {
			r := reading{Text: l.From + " → " + l.Verb + " → " + l.To, Elements: l.Elements, Fit: "guess"}
			if l.Confirmed != nil {
				r.Fit = "ok"
			}
			u.readingRow(c, fmt.Sprint("map:link", i), r, "#f8f0fc")
		}
	}
	var same []string
	for _, a := range m.Same {
		same = append(same, a.Also+" = "+a.Name)
	}
	list(tr("Names I take for the same thing"), "", ink, same)
	if !m.Confirmed {
		for i, q := range m.Order {
			u.orderRow(c, i, q)
		}
	}
	if len(m.Unsure) > 0 && !m.Confirmed {
		c.title(tr("I am not sure about"), "#e8590c")
		for _, q := range m.Unsure {
			c.text(q, 13.5, font.Normal, "#e8590c")
			sent = c.field("map:"+q, tr("Your answer…"), 1) || sent
		}
	}
	list(tr("My thoughts"), "", ink, m.Ideas)
	list(tr("Decisions"), "✓ ", ink, m.Decisions)
	changes := slices.Concat(m.Changes, b.Changed)
	slices.SortStableFunc(changes, func(a, b newDecision) int { return b.Time.Compare(a.Time) })
	if len(changes) > 0 {
		c.title(tr("Changed decisions"), muted)
		for _, d := range changes[:min(5, len(changes))] {
			c.text(d.Old+" → "+or(d.New, tr("dropped")), 13.5, font.Normal, ink)
			when := d.Time.Local()
			note := fmt.Sprint(when.Day(), " ", monthName(when.Month()))
			if d.Why != "" {
				note += " · " + d.Why
			}
			c.text(note, 11.5, font.Normal, muted)
		}
	}
	list(tr("Open questions"), "", ink, m.Open)
	if len(m.Replies) > 0 {
		c.title(tr("Your corrections (waiting to be worked in)"), muted)
		for _, r := range m.Replies {
			s := r.Answer
			if r.Question != "" {
				s = shownReply(r.Question) + " → " + shownReply(s)
			}
			c.box(hex("#fff9db"), "", 7, func(c *column) { c.text(s, 13, font.Normal, ink) })
		}
	}
	c.gap(4)
	sent = c.field("map:", tr("Is something wrong or missing? Write…"), 1) || sent

	written := u.collect(m)
	hit := -1
	switch {
	case phase == "stale":
		if hit = c.pills(pill{id: "map:redo", text: tr("Map again"), back: purple}); hit == 0 || sent && len(written) > 0 {
			u.requestMap(written)
		}
		return
	case len(written) > 0:
		hit = c.pills(pill{id: "map:send", text: tr("Send"), back: purple})
	case len(m.Replies) > 0:
		if c.pills(pill{id: "map:apply", text: tr("Work in my answers"), back: purple}) == 0 {
			u.requestMap(nil)
		}
	case m.Confirmed:
		c.text(tr("✓ You confirmed it"), 13, font.SemiBold, "#2b8a3e")
	case len(open) > 0:
		c.text(tr("First pick one above"), 12.5, font.Normal, "#c92a2a")
	default:
		if c.pills(pill{id: "map:ok", text: tr("✓ Correct"), back: green}) == 0 {
			u.confirmMap(b)
		}
	}
	if len(written) > 0 && (sent || hit == 0) {
		u.requestMap(written)
	}
}
