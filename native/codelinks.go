package main

// codelinks.go: the code a box is linked to: whether it is still there (GET /code), and, on boards without the project
// area, the code itself in a card.

import (
	"fmt"
	"image"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
)

// codeState tells whether the linked lines are where they were.
type codeState struct {
	State string `json:"state"` // ok | moved | changed | missing
	Lines [2]int `json:"lines"`
}

// tail is what the mark below the box says about it, and its colour.
func (s codeState) tail() (string, string) {
	switch s.State {
	case "changed":
		return tr(" · changed"), "#e8590c"
	case "missing":
		return tr(" · gone"), "#e03131"
	}
	return "", "#2f9e44"
}

func linked(els []*element) bool {
	return slices.ContainsFunc(els, func(e *element) bool { return e.Code != nil && e.Code.File != "" })
}

// loadStates asks for the states of the boxes on the open board.
func (u *ui) loadStates() {
	if u.doc == nil || !linked(u.doc.els) {
		return
	}
	d := u.doc
	go func() {
		var v struct{ Code map[string]codeState }
		if u.c.get(boardPath(d.id, "/code"), &v) != nil {
			return
		}
		u.mu.Lock()
		defer u.mu.Unlock()
		if u.doc != d || maps.Equal(v.Code, u.p.states) {
			return
		}
		for _, e := range d.els {
			if e.Code != nil && u.p.states[e.ID] != v.Code[e.ID] {
				e.prims = nil
			}
		}
		u.p.states = v.Code
		u.touch()
		u.refresh()
	}()
}

type linkedCode struct {
	File    string       `json:"file"`
	State   string       `json:"state"`
	Link    [2]int       `json:"link"`
	Base    string       `json:"base"`
	Changed []int        `json:"changed"`
	Removed []*goneLines `json:"removed"`
	Cut     bool         `json:"cut"`
	Parts   []struct {
		Start int      `json:"start"`
		Lines []string `json:"lines"`
	} `json:"parts"`
}

// codeMarkAt finds the element whose mark (the file below it) lies here; only a project with a code folder can open it.
func (u *ui) codeMarkAt(p pt) *element {
	if u.doc == nil || u.doc.root == "" || u.top(p) != nil {
		return nil
	}
	hidden := folded(u.doc.els, u.measure)
	for i := len(u.doc.els) - 1; i >= 0; i-- {
		e := u.doc.els[i]
		if t, _ := u.p.codeMark(e); t != "" && !hidden[e.ID] {
			_, width := u.p.text.line(t, true)
			if p[0] >= e.X && p[0] <= e.X+width*12 && p[1] >= e.Y+e.H+5 && p[1] <= e.Y+e.H+25 {
				return e
			}
		}
	}
	return nil
}

// openMark shows the code of this element in the Develop mode.
func (u *ui) openMark(e *element) {
	u.choose(e.ID)
	u.lastPress = -time.Hour // the board moves below the mouse: a second click is not a double click on it
	if u.area == nil {
		u.switchWorkspace("develop")
	}
	if u.area != nil {
		u.area.last = "" // it opens again, even if it was the last one
	}
}

func (u *ui) openLinked(id string) {
	u.closeCard()
	u.card, u.linkOpen = "code", nil
	board := u.doc.id
	v := new(linkedCode)
	go func() {
		err := u.c.get(boardPath(board, "/code/"+url.PathEscape(id)), v)
		u.mu.Lock()
		defer u.mu.Unlock()
		if u.card != "code" {
			return
		}
		if err != nil {
			u.cardError = tr("The code could not be opened: ") + err.Error()
		} else {
			u.linkOpen = v
		}
		u.refresh()
	}()
}

func (u *ui) codeCard(c *column) {
	v := u.linkOpen
	title := tr("Code")
	if v != nil {
		title = fmt.Sprintf("%s:%d", v.File, v.Link[0])
		if v.Link[1] > v.Link[0] {
			title += fmt.Sprint("-", v.Link[1])
		}
	}
	if c.head(title, codeInk, "card:close") {
		u.closeCard()
		return
	}
	c.trouble()
	if v == nil {
		if u.cardError == "" {
			c.text(tr("Loading…"), 13, font.Normal, muted)
		}
		return
	}
	note, ink := map[string]string{"moved": tr("same code, its lines moved"), "changed": tr("the code changed after it was linked"), "missing": tr("the file was not found")}[v.State], "#e8590c"
	if note == "" {
		note, ink = tr("no changes in these lines"), muted
		if len(v.Changed)+len(v.Removed) > 0 {
			since := fmt.Sprintf(tr("since %s"), v.Base)
			if v.Base == "HEAD" {
				since = tr("not committed")
			}
			note = since + tr(" · changes: green added, red deleted")
		}
	}
	if v.Cut {
		note += tr(" · not all of it fits")
	}
	c.text(note, 11.5, font.Normal, ink)
	row := func(number, s, back, ink string, link bool) {
		c.item(func(gtx layout.Context) layout.Dimensions {
			h := gtx.Dp(18)
			if back != "" {
				bar(gtx, 0, 0, c.w, h, hex(back))
			}
			if link {
				bar(gtx, 0, 0, gtx.Dp(3), h, hex("#1971c2"))
			}
			in := gtx
			in.Constraints = layout.Constraints{Max: image.Pt(gtx.Dp(40), h)}
			at(gtx, gtx.Dp(8), gtx.Dp(1), func() { u.write(in, number, 11, codeFont, paleInk, 1) })
			in.Constraints.Max.X = c.w - gtx.Dp(50)
			at(gtx, gtx.Dp(48), gtx.Dp(1), func() { u.write(in, or(s, " "), 11.5, codeFont, ink, 1) })
			return layout.Dimensions{Size: image.Pt(c.w, h)}
		})
	}
	gone := func(line int) {
		for _, g := range v.Removed {
			if g.Before != line {
				continue
			}
			for _, s := range g.Lines {
				row("−", strings.ReplaceAll(s, "\t", "  "), "#ffebe9", "#82071e", false)
			}
			if g.More > 0 {
				row("", fmt.Sprintf(tr("… %d more lines deleted"), g.More), "#ffebe9", "#82071e", false)
			}
		}
	}
	for i, p := range v.Parts {
		if i > 0 {
			row("⋯", "", "", muted, false)
		}
		for k, s := range p.Lines {
			n := p.Start + k
			gone(n)
			back := ""
			if slices.Contains(v.Changed, n) {
				back = "#dafbe1"
			}
			row(fmt.Sprint(n), strings.ReplaceAll(s, "\t", "  "), back, codeInk, n >= v.Link[0] && n <= v.Link[1])
		}
		gone(p.Start + len(p.Lines))
	}
}
