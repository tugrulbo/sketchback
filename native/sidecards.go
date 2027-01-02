package main

// sidecards.go: the cards that open from the list of boards: remembering, reviewing (review.js), rules
// and glossary (rules.js). One is open at a time; "? Sor" (ask.go) counts as one of them.

import (
	"fmt"
	"image"
	"net/url"
	"slices"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
)

const softInk = "#6b6b76"

// openCard opens a card or, when it is the open one, closes it.
func (u *ui) openCard(name string) {
	was := u.card
	u.closeCard()
	if was == name {
		return
	}
	u.card = name
	switch name {
	case "recall":
		all := u.questions()
		due := slices.DeleteFunc(slices.Clone(all), func(q *question) bool { return q.Due.After(time.Now()) })
		if len(due) == 0 {
			due = all // to practise: a right answer does not change when it is asked again
		}
		u.startQuiz(due)
	case "review":
		u.reviewed = ""
		if p := u.projectOf(); p != nil {
			u.reviewed = p.ID
		} else {
			for _, p := range u.know.Projects {
				if u.reviewed == "" || p.waiting() > 0 {
					if u.reviewed = p.ID; p.waiting() > 0 {
						break
					}
				}
			}
		}
	}
	u.again = true
}

func (u *ui) closeCard() {
	u.card, u.cardError, u.sure, u.editing, u.quiz, u.ask, u.row = "", "", "", "", nil, nil, approvalRow{}
	for id := range u.editors {
		if strings.HasPrefix(id, "card:") {
			delete(u.editors, id)
		}
	}
	u.again = true
}

// cardSend sends an answer of a card and reads the brain again; one at a time.
func (u *ui) cardSend(f func() error, then func()) {
	if u.cardBusy {
		return
	}
	u.cardBusy, u.cardError, u.sure = true, "", ""
	go func() {
		err := f()
		if err == nil {
			u.loadBrain()
		}
		u.mu.Lock()
		defer u.mu.Unlock()
		if u.cardBusy = false; err != nil {
			u.cardError = err.Error()
		} else if then != nil {
			then()
		}
		u.refresh()
	}()
}

func (u *ui) cardPost(path string, body any, then func()) {
	u.cardSend(func() error { return u.c.post(path, body, nil) }, then)
}

// edit is a text field that starts with a text.
func (c *column) edit(id, start, hint string, lines int) string {
	if c.u.editors[id] == nil {
		c.u.editor(id).SetText(start)
	}
	c.field(id, hint, lines)
	return strings.TrimSpace(c.u.editor(id).Text())
}

func (u *ui) sideCard(gtx layout.Context) {
	if u.card == "" {
		return
	}
	if u.card == "ask" {
		u.askCard(gtx)
		return
	}
	u.island(gtx, &u.tags[20], func(image.Point) image.Point {
		return image.Pt(int(u.side())+gtx.Dp(12), u.bars+gtx.Dp(12))
	}, func(gtx layout.Context) layout.Dimensions {
		wide := gtx.Dp(372)
		if u.card == "code" {
			wide = gtx.Dp(640)
		}
		w := max(gtx.Dp(160), min(wide, u.room()))
		gtx.Constraints = layout.Constraints{Min: image.Pt(w, 0), Max: image.Pt(w, max(gtx.Dp(120), u.size.Y-u.rise-u.bars-gtx.Dp(80)))}
		return u.scrolled(gtx, "card:"+u.card, func(c *column) {
			switch u.card {
			case "recall":
				u.recallCard(c)
			case "review":
				u.reviewCard(c)
			case "rules":
				u.rulesCard(c)
			case "code":
				u.codeCard(c)
			}
		})
	})
}

func (c *column) trouble() {
	if s := c.u.cardError; s != "" {
		c.box(hex("#fff5f5"), "", 7, func(c *column) { c.text(s, 13, font.Normal, "#c92a2a") })
	}
}

// known is a line that can be taken away with ×, after a second look; a click on the line itself is reported too.
func (c *column) known(id, s, question, yes string) (open, gone bool) {
	u := c.u
	if u.sure == id {
		c.box(hex("#fff5f5"), "#ffc9c9", 7, func(c *column) {
			c.text(question, 12.5, font.SemiBold, "#c92a2a")
			c.text(s, 13, font.Normal, "#1e1e1e")
			switch c.pills(pill{id: id + ":yes", text: yes, back: hex("#c92a2a")}, pill{id: id + ":no", text: tr("Cancel")}) {
			case 0:
				gone, u.sure = true, ""
			case 1:
				u.sure = ""
			}
		})
		return
	}
	n := c.gtx.Dp(24)
	c.item(func(gtx layout.Context) layout.Dimensions {
		in := gtx
		in.Constraints.Max.X = c.w - n - gtx.Dp(8)
		m := op.Record(gtx.Ops)
		d := u.para(in, s, 13, font.Normal, "#1e1e1e")
		body := m.Stop()
		size := image.Pt(c.w-n, max(n, d.Size.Y+gtx.Dp(6)))
		open, _ = u.button(gtx, id, "", size, color0, hover, func(gtx layout.Context) layout.Dimensions {
			at(gtx, gtx.Dp(4), gtx.Dp(3), func() { body.Add(gtx.Ops) })
			return layout.Dimensions{Size: size}
		})
		at(gtx, c.w-n, 0, func() {
			if u.symbol(gtx, id+":x", "×", yes, n) {
				u.sure, u.again = id, true
			}
		})
		return layout.Dimensions{Size: image.Pt(c.w, size.Y)}
	})
	c.gap(2)
	return
}

// ---------- remember it yourself first ----------

type question struct {
	recallItem
	board, title, project, projectTitle string
}

type quiz struct {
	list   []*question
	at     int
	shown  bool // the answer
	mine   string
	tally  map[string]int
	invite bool // only asked whether to start
}

// questions are all that can be asked: the open project first, then the oldest.
func (u *ui) questions() (out []*question) {
	open := ""
	if p := u.projectOf(); p != nil {
		open = p.ID
	}
	for _, p := range u.know.Projects {
		for _, b := range p.Boards {
			if b.Archived || b.Map == nil {
				continue
			}
			for _, r := range b.Map.Recall {
				if !r.Off {
					out = append(out, &question{r, b.ID, b.Title, p.ID, p.Title})
				}
			}
		}
	}
	slices.SortStableFunc(out, func(a, b *question) int {
		if (a.project == open) != (b.project == open) {
			if a.project == open {
				return -1
			}
			return 1
		}
		return a.Due.Compare(b.Due)
	})
	return
}

func (u *ui) dueQuestions(project string) []*question {
	return slices.DeleteFunc(u.questions(), func(q *question) bool {
		return q.Due.After(time.Now()) || project != "" && q.project != project
	})
}

func (u *ui) round1() int { return or(u.know.Tuning.RecallRound, 3) }

func (u *ui) startQuiz(list []*question) {
	u.card = "recall"
	u.quiz = &quiz{list: list[:min(len(list), u.round1())], tally: map[string]int{}}
	u.focusField, u.again = "card:mine", true
}

// quizzing: a question is open, so the board must not give the answer away.
func (u *ui) quizzing() bool {
	q := u.quiz
	return u.card == "recall" && q != nil && !q.shown && !q.invite && q.at < len(q.list)
}

// invite asks at most once a day per project, when a board of it opens.
func (u *ui) invite() {
	board := u.inviteOn
	u.inviteOn = ""
	p := u.projectOf()
	if p == nil || u.doc.id != board || !u.know.Tuning.RecallInvite || u.card != "" || u.mapOpen || len(u.doc.els) == 0 {
		return
	}
	day := time.Now().Format("2006-01-02")
	due := u.dueQuestions(p.ID)
	if len(due) == 0 || u.look.Invited[p.ID] == day {
		return
	}
	if u.look.Invited == nil {
		u.look.Invited = map[string]string{}
	}
	u.look.Invited[p.ID] = day
	u.keepLook()
	u.card, u.quiz = "recall", &quiz{list: due[:min(len(due), u.round1())], tally: map[string]int{}, invite: true}
}

func (u *ui) settle(q *question, result string) {
	z := u.quiz
	u.cardPost(boardPath(q.board, "/recall/"+url.PathEscape(q.ID)), map[string]any{"result": result}, func() { z.next(u, result) })
}

func (z *quiz) next(u *ui, result string) {
	z.tally[result]++
	z.at++
	z.shown, z.mine = false, ""
	delete(u.editors, "card:mine")
	delete(u.editors, "card:changed")
	u.focusField = "card:mine"
}

func (u *ui) recallCard(c *column) {
	z := u.quiz
	if z == nil {
		return
	}
	head := fmt.Sprintf(tr("Try to remember first · %d/%d"), z.at+1, len(z.list))
	switch {
	case z.invite:
		head = tr("Try to remember first")
	case z.at >= len(z.list):
		head = tr("That is all")
	}
	if c.head(head, "#862e9c", "card:close") {
		u.closeCard()
		return
	}
	c.trouble()
	if z.invite {
		c.text(fmt.Sprintf(tr("%s has %d short questions. Trying to remember without looking lasts longer than reading again."), z.list[0].projectTitle, len(z.list)), 13.5, font.Normal, "#1e1e1e")
		switch c.pills(pill{id: "recall:start", text: tr("Ask"), back: purple}, pill{id: "recall:later", text: tr("Not today"), ink: softInk, plain: true}) {
		case 0:
			u.startQuiz(z.list)
		case 1:
			u.closeCard()
		}
		return
	}
	if z.at >= len(z.list) {
		u.recallEnd(c, z)
		return
	}
	q := z.list[z.at]
	c.text(q.projectTitle+" › "+q.title, 11.5, font.Normal, muted)
	c.text(q.Question, 16, font.Normal, "#1e1e1e")
	c.gap(4)
	if !z.shown {
		sent := c.field("card:mine", tr("Write what you remember, or just say it to yourself…"), 2)
		hit := c.pills(pill{id: "recall:show", text: tr("Show the answer"), back: purple}, pill{id: "recall:off", text: tr("Do not ask this"), ink: softInk, plain: true})
		if sent || hit == 0 {
			z.shown, z.mine = true, strings.TrimSpace(u.editor("card:mine").Text())
			u.again = true
		} else if hit == 1 {
			u.settle(q, "off")
		}
		return
	}
	if z.mine != "" {
		c.title(tr("You"), muted)
		c.text(z.mine, 13.5, font.Normal, "#495057")
	}
	c.title(tr("What we had said"), muted)
	c.box(hex("#ebfbee"), "", 8, func(c *column) { c.text(q.Answer, 14, font.Normal, "#1e1e1e") })
	if c.pills(pill{id: "recall:board", text: tr("Show on the board: ") + q.title, ink: "#862e9c", plain: true}) == 0 {
		u.showAt(q.board, q.Elements)
	}
	changed := c.edit("card:changed", "", tr("If it is no longer so, write the new one…"), 1)
	if changed != "" {
		if c.pills(pill{id: "recall:fix", text: tr("Update the decision"), back: purple}) == 0 {
			u.cardSend(func() error {
				err := u.tell(q.board, "/map", map[string]any{"replies": []reply{{"Recall question: " + q.Question, "not so any more: " + changed}}})
				if err != nil {
					return err
				}
				return u.c.post(boardPath(q.board, "/recall/"+url.PathEscape(q.ID)), map[string]any{"result": "later"}, nil)
			}, func() { z.next(u, "later") })
		}
		return
	}
	switch c.pills(pill{id: "recall:yes", text: tr("I remembered"), back: green}, pill{id: "recall:no", text: tr("I had forgotten")}) {
	case 0:
		u.settle(q, "remembered")
	case 1:
		u.settle(q, "forgot")
	}
}

func (u *ui) recallEnd(c *column, z *quiz) {
	var lines []string
	if n := z.tally["remembered"]; n > 0 && n == len(z.list) {
		lines = append(lines, tr("You remembered all of them."))
	} else if n > 0 {
		lines = append(lines, fmt.Sprintf(tr("You remembered %d of them."), n))
	}
	if n := z.tally["forgot"]; n > 0 {
		lines = append(lines, fmt.Sprintf(tr("I will ask %d of them again tomorrow."), n))
	}
	if z.tally["later"] > 0 {
		lines = append(lines, tr("I passed on your new decision; it goes into the brain with the next mapping."))
	}
	c.text(or(strings.Join(lines, " "), tr("All right, I will not ask these.")), 13.5, font.Normal, "#1e1e1e")
	more := u.dueQuestions("")
	ps := []pill{{id: "recall:done", text: tr("Done"), back: green}}
	if len(more) > 0 {
		ps = append(ps, pill{id: "recall:more", text: fmt.Sprintf(tr("%d more questions"), len(more)), ink: "#862e9c", plain: true})
	} else if all := u.questions(); len(all) > 0 {
		next := slices.MinFunc(all, func(a, b *question) int { return a.Due.Compare(b.Due) }).Due.Local()
		c.text(fmt.Sprint(tr("Next: "), next.Day(), " ", monthName(next.Month())), 11.5, font.Normal, muted)
	}
	switch c.pills(ps...) {
	case 0:
		u.closeCard()
	case 1:
		u.startQuiz(more)
	}
}

// ---------- review ----------

func (p *projectBrain) pick(want func(*fact) bool) (out []*fact) {
	for _, f := range p.Facts {
		if want(f) {
			out = append(out, f)
		}
	}
	return
}

func (p *projectBrain) idle() (out []*boardBrain) {
	for _, b := range p.Boards {
		if b.Archivable {
			out = append(out, b)
		}
	}
	return
}

func proposed(f *fact) bool { return f.Confirmed == nil }
func doubtful(f *fact) bool { return f.Confirmed != nil && f.Changed != nil }
func settled(f *fact) bool  { return f.Confirmed != nil && f.Changed == nil }

func (p *projectBrain) waiting() int {
	return len(p.pick(proposed)) + len(p.pick(doubtful)) + len(p.approvals()) + len(p.idle())
}

func (u *ui) factBox(c *column, p *projectBrain, f *fact, text, where, yes, no string) {
	c.box(hex("#ffffff"), "#dee2e6", 8, func(c *column) {
		now := c.edit("card:"+f.ID, text, "", 1)
		if where != "" {
			c.text(where, 11.5, font.Normal, muted)
		}
		path := "/api/projects/" + url.PathEscape(p.ID) + "/facts/" + url.PathEscape(f.ID)
		switch c.pills(pill{id: "fact:yes:" + f.ID, text: yes, back: green}, pill{id: "fact:no:" + f.ID, text: no}) {
		case 0:
			u.cardPost(path, map[string]any{"action": "accept", "text": or(now, text)}, nil)
		case 1:
			u.cardPost(path, map[string]any{"action": "dismiss"}, nil)
		}
	})
}

func (u *ui) archive(id string, on bool) {
	u.cardPost(boardPath(id, "/archive"), map[string]any{"archived": on}, nil)
}

func (u *ui) reviewCard(c *column) {
	k := slices.IndexFunc(u.know.Projects, func(p *projectBrain) bool { return p.ID == u.reviewed })
	if k < 0 {
		u.closeCard()
		return
	}
	p := u.know.Projects[k]
	if c.head(tr("Review · ")+p.Title, "#862e9c", "card:close") {
		u.closeCard()
		return
	}
	c.trouble()
	if doubts := p.pick(doubtful); len(doubts) > 0 {
		c.title(tr("The decision it rests on changed"), "#e8590c")
		for _, f := range doubts {
			why := f.Changed.Old + " → " + or(f.Changed.New, tr("dropped"))
			if f.Changed.Why != "" {
				why += " (" + f.Changed.Why + ")"
			}
			c.text(why, 11.5, font.Normal, muted)
			text := f.Text
			if f.Changed.New != "" && strings.EqualFold(strings.TrimSpace(f.Text), strings.TrimSpace(f.Changed.Old)) {
				text = f.Changed.New
			}
			u.factBox(c, p, f, text, "", tr("It holds like this"), tr("Remove"))
		}
	}
	titles := func(f *fact) string {
		var out []string
		for _, id := range f.Boards {
			for _, b := range p.Boards {
				if b.ID == id {
					out = append(out, b.Title)
				}
			}
		}
		if len(out) == 0 {
			return ""
		}
		return tr("On these boards: ") + strings.Join(out, ", ")
	}
	if fs := p.pick(func(f *fact) bool { return proposed(f) && !f.Skill }); len(fs) > 0 {
		c.title(tr("This is on several boards. Does it hold for the whole project?"), muted)
		for _, f := range fs {
			u.factBox(c, p, f, f.Text, titles(f), tr("Yes, it holds"), tr("No"))
		}
	}
	if fs := p.pick(func(f *fact) bool { return proposed(f) && f.Skill }); len(fs) > 0 {
		c.title(tr("I made a skill out of your reactions. Shall I always do it this way?"), muted)
		for _, f := range fs {
			u.factBox(c, p, f, f.Text, titles(f), tr("Yes, learn it"), tr("No"))
		}
	}
	u.approvalPart(c, p)
	if old := p.idle(); len(old) > 0 {
		c.title(tr("Not opened for a long time"), muted)
		for _, b := range old {
			c.box(hex("#ffffff"), "#dee2e6", 8, func(c *column) {
				c.text(b.Title, 13.5, font.SemiBold, "#1e1e1e")
				s := fmt.Sprintf(tr("not looked at for %d days"), b.Idle)
				switch {
				case b.Map != nil:
					s += tr("; its decisions still hold in the archive")
				case b.Count > 0:
					s += tr("; not mapped yet")
				default:
					s += tr("; empty")
				}
				c.text(s, 11.5, font.Normal, muted)
				if hit := c.pills(pill{id: "idle:yes:" + b.ID, text: tr("Archive"), back: green}, pill{id: "idle:no:" + b.ID, text: tr("Keep it")}); hit >= 0 {
					u.archive(b.ID, hit == 0)
				}
			})
		}
	}
	facts := p.pick(settled)
	if p.waiting() == 0 {
		s := tr("Nothing is waiting for your approval right now. When a decision is on two boards I will ask here.")
		if len(facts) > 0 {
			s = tr("Nothing is waiting for your approval.")
		}
		c.text(s, 13.5, font.Normal, "#1e1e1e")
	}
	if len(facts) > 0 {
		c.title(tr("Project facts and skills"), muted)
		for _, f := range facts {
			if _, gone := c.known("known:"+f.ID, f.Text, tr("Take it out?"), tr("Take out")); gone {
				u.cardPost("/api/projects/"+url.PathEscape(p.ID)+"/facts/"+url.PathEscape(f.ID), map[string]any{"action": "dismiss"}, nil)
			}
		}
	}
	u.reviewByClaude(c, p)

	var links []pill
	open := u.info()
	if q := u.projectOf(); open != nil && q != nil && q.ID == p.ID {
		text := tr("Archive this board: ")
		if open.Archived {
			text = tr("Take out of the archive: ")
		}
		links = append(links, pill{id: "review:archive", text: text + open.Title, ink: softInk, plain: true})
	}
	var others []string
	for _, o := range u.know.Projects {
		if n := o.waiting(); o.ID != p.ID && n > 0 {
			others = append(others, o.ID)
			links = append(links, pill{id: "review:" + o.ID, text: fmt.Sprintf(tr("%s: %d waiting"), o.Title, n), ink: softInk, plain: true})
		}
	}
	if len(links) == 0 {
		return
	}
	hit := c.pills(links...)
	if first := len(links) - len(others); hit >= first && hit >= 0 {
		u.reviewed, u.again = others[hit-first], true
	} else if hit == 0 {
		u.archive(open.ID, !open.Archived)
	}
}

func (u *ui) reviewByClaude(c *column, p *projectBrain) {
	mapped, fresh := 0, 0
	for _, b := range p.Boards {
		if b.Map == nil || b.Archived {
			continue
		}
		mapped++
		if at, err := time.Parse(time.RFC3339Nano, b.Map.Mapped); p.Reviewed == nil || err == nil && at.After(*p.Reviewed) {
			fresh++
		}
	}
	switch {
	case p.Reviewing && !u.claudeReady():
		c.text(tr(`The request is waiting for Claude Code: say "review" there.`), 11.5, font.Normal, muted)
		return
	case p.Reviewing && u.chat.running:
		c.text(tr("Claude is reading the maps…"), 11.5, font.Normal, muted)
		return
	case mapped < 2:
		return
	}
	s := tr("No new maps since the last review.")
	switch {
	case p.Reviewing:
		s = tr("No answer came from Claude.")
	case p.Reviewed == nil:
		s = fmt.Sprintf(tr("%d mapped boards have never been reviewed."), fresh)
	case fresh > 0:
		s = fmt.Sprintf(tr("%d boards were mapped since the last review."), fresh)
	}
	c.gap(4)
	c.text(s, 11.5, font.Normal, muted)
	text := tr("Let Claude review")
	if p.Reviewing {
		text = tr("Ask again")
	}
	if c.pills(pill{id: "review:claude", text: text, ink: "#862e9c"}) != 0 {
		return
	}
	board := ""
	if q := u.projectOf(); q != nil && q.ID == p.ID {
		board = u.doc.id
	}
	for _, b := range p.Boards {
		if board == "" && !b.Archived {
			board = b.ID
		}
	}
	u.cardSend(func() error {
		if u.quiet {
			return errQuiet
		}
		if err := u.waitSaved(board); err != nil {
			return err
		}
		return u.c.post("/api/projects/"+url.PathEscape(p.ID)+"/review", map[string]any{"board": board}, nil)
	}, nil)
}

// ---------- rules and glossary ----------

func (r *rule) sign() string {
	if r.Mark == nil {
		return ""
	}
	return or(r.Mark.Symbol, tr(r.Mark.Color)) + " = " + r.Mark.Meaning
}

func (t *term) names() string { return strings.Join(append([]string{t.Term}, t.Forms...), " · ") }

var markColors = []string{"red", "orange", "yellow", "green", "blue", "purple"}

func (u *ui) rulesCard(c *column) {
	if c.head(tr("Rules"), "#862e9c", "card:close") {
		u.closeCard()
		return
	}
	c.text(tr("Claude follows these in all work. None of them holds before you approve it."), 11.5, font.Normal, muted)
	c.trouble()
	answer := func(r *rule, action, text string) {
		body := map[string]any{"action": action}
		if text != "" {
			body["rule"] = map[string]any{"text": text}
		}
		u.cardPost("/api/rules/"+url.PathEscape(r.ID), body, func() {
			delete(u.editors, "card:"+r.ID)
			u.editing = ""
		})
	}
	var waiting, set []*rule
	for _, r := range u.know.Rules {
		if r.Confirmed == nil {
			waiting = append(waiting, r)
		} else {
			set = append(set, r)
		}
	}
	if len(waiting) > 0 {
		c.title(tr("Claude proposed this. Shall it be a rule?"), "#e8590c")
	}
	for _, r := range waiting {
		c.box(hex("#ffffff"), "#dee2e6", 8, func(c *column) {
			text := c.edit("card:"+r.ID, r.Text, "", 1)
			if r.Mark != nil {
				c.text(tr("Mark: ")+r.sign(), 11.5, font.Normal, muted)
			}
			if r.Why != "" {
				c.text(tr("From: ")+r.Why, 11.5, font.Normal, muted)
			}
			switch c.pills(pill{id: "rule:yes:" + r.ID, text: tr("Yes, make it a rule"), back: green}, pill{id: "rule:no:" + r.ID, text: tr("I do not want it")}) {
			case 0:
				answer(r, "accept", or(text, r.Text))
			case 1:
				answer(r, "dismiss", "")
			}
		})
	}
	if len(set) > 0 {
		c.title(tr("Rules that hold"), muted)
	} else {
		c.title(tr("No rules hold yet"), muted)
	}
	for _, r := range set {
		if u.editing == r.ID {
			if text, done := u.editLine(c, r.ID, "", r.Text); done {
				answer(r, "edit", or(text, r.Text))
			}
			continue
		}
		s := r.Text
		if r.Mark != nil && !strings.Contains(s, r.Mark.Meaning) {
			s += " · " + r.sign()
		}
		open, gone := c.known("rule:"+r.ID, s, tr("Delete this rule?"), tr("Delete"))
		if open {
			u.editing, u.focusField, u.again = r.ID, "card:"+r.ID, true
		} else if gone {
			answer(r, "delete", "")
		}
	}
	u.newRule(c)
	u.glossaryPart(c)
}

// editLine is the field for a line that is being corrected.
func (u *ui) editLine(c *column, id, head, was string) (text string, done bool) {
	c.box(hex("#ffffff"), "#dee2e6", 8, func(c *column) {
		if head != "" {
			c.text(head, 13, font.SemiBold, "#1e1e1e")
		}
		text = c.edit("card:"+id, was, "", 1)
		switch c.pills(pill{id: "edit:save", text: tr("Save"), back: green}, pill{id: "edit:cancel", text: tr("Cancel")}) {
		case 0:
			done = true
		case 1:
			delete(u.editors, "card:"+id)
			u.editing, u.again = "", true
		}
	})
	return
}

func (u *ui) newRule(c *column) {
	c.title(tr("New rule"), muted)
	c.box(hex("#ffffff"), "#dee2e6", 8, func(c *column) {
		switch c.pills(pill{id: "newrule:work", text: tr("Way of working"), on: !u.markRule}, pill{id: "newrule:mark", text: tr("Mark"), on: u.markRule}) {
		case 0:
			u.markRule = false
		case 1:
			u.markRule = true
		}
		clear := func(ids ...string) func() {
			return func() {
				for _, id := range ids {
					delete(u.editors, id)
				}
			}
		}
		if !u.markRule {
			sent := c.field("card:rule", tr("E.g. Draw first, then write"), 1)
			if hit := c.pills(pill{id: "newrule:add", text: tr("Add"), back: green}); hit == 0 || sent {
				u.cardPost("/api/rules", map[string]any{"kind": "work", "text": strings.TrimSpace(u.editor("card:rule").Text())}, clear("card:rule"))
			}
			return
		}
		c.text(tr("If I put this mark:"), 12.5, font.Normal, "#1e1e1e")
		ps := []pill{{id: "color:", text: tr("symbol"), on: u.markColor == ""}}
		for _, k := range markColors {
			ps = append(ps, pill{id: "color:" + k, text: tr(k), on: u.markColor == k})
		}
		if hit := c.pills(ps...); hit == 0 {
			u.markColor = ""
		} else if hit > 0 {
			u.markColor = markColors[hit-1]
		}
		symbol := ""
		if u.markColor == "" {
			symbol = c.edit("card:sign", "★", tr("symbol"), 1)
		}
		sent := c.field("card:meaning", tr("its meaning (e.g. important, should go)"), 1)
		if hit := c.pills(pill{id: "newrule:add", text: tr("Add"), back: green}); hit == 0 || sent {
			meaning := strings.TrimSpace(u.editor("card:meaning").Text())
			what := fmt.Sprintf(tr("When you put %s:"), symbol)
			if u.markColor != "" {
				what = fmt.Sprintf(tr("When you draw in %s:"), tr(u.markColor))
			}
			u.cardPost("/api/rules", map[string]any{"kind": "mark", "text": what + " " + meaning,
				"mark": map[string]any{"color": u.markColor, "symbol": symbol, "meaning": meaning}}, clear("card:meaning"))
		}
	})
}

func (u *ui) glossaryPart(c *column) {
	answer := func(t *term, action, means string) {
		u.cardPost("/api/glossary/"+url.PathEscape(t.ID), map[string]any{"action": action, "means": means}, func() {
			delete(u.editors, "card:"+t.ID)
			u.editing = ""
		})
	}
	c.title(tr("Glossary"), muted)
	c.text(tr("Your own terms: Claude reads what you write and say with these."), 11.5, font.Normal, muted)
	first := true
	for _, t := range u.know.Glossary {
		if t.Confirmed != nil {
			continue
		}
		if first {
			c.title(tr("Claude understood it like this. Is it right?"), "#e8590c")
			first = false
		}
		c.box(hex("#ffffff"), "#dee2e6", 8, func(c *column) {
			c.text(fmt.Sprintf(tr("When you say “%s”:"), t.names()), 13, font.SemiBold, "#1e1e1e")
			means := c.edit("card:"+t.ID, t.Means, "", 1)
			if t.Why != "" {
				c.text(tr("From: ")+t.Why, 11.5, font.Normal, muted)
			}
			switch c.pills(pill{id: "term:yes:" + t.ID, text: tr("Yes, like this"), back: green}, pill{id: "term:no:" + t.ID, text: tr("I do not want it")}) {
			case 0:
				answer(t, "accept", or(means, t.Means))
			case 1:
				answer(t, "dismiss", "")
			}
		})
	}
	for _, t := range u.know.Glossary {
		if t.Confirmed == nil {
			continue
		}
		if u.editing == t.ID {
			if means, done := u.editLine(c, t.ID, fmt.Sprintf(tr("When you say “%s”:"), t.names()), t.Means); done {
				answer(t, "edit", or(means, t.Means))
			}
			continue
		}
		open, gone := c.known("term:"+t.ID, t.names()+" = "+t.Means, tr("Delete this term?"), tr("Delete"))
		if open {
			u.editing, u.focusField, u.again = t.ID, "card:"+t.ID, true
		} else if gone {
			answer(t, "delete", "")
		}
	}
	c.box(hex("#ffffff"), "#dee2e6", 8, func(c *column) {
		sent := c.field("card:term", tr("my term (e.g. time stamp)"), 1)
		sent = c.field("card:means", tr("what I mean (e.g. the timeline on the right)"), 1) || sent
		if hit := c.pills(pill{id: "newterm:add", text: tr("Add"), back: green}); hit == 0 || sent {
			u.cardPost("/api/glossary", map[string]any{"term": strings.TrimSpace(u.editor("card:term").Text()), "means": strings.TrimSpace(u.editor("card:means").Text())}, func() {
				delete(u.editors, "card:term")
				delete(u.editors, "card:means")
			})
		}
	})
}
