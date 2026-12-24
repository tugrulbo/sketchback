package main

// helpers.go: the helpers Claude shares big work out to (helpers.go of the server), as the user sees them: one row each in the chat,
// who it is, its part and what it does now. Pressing a row shows the box of the part on the board.

import (
	"fmt"
	"image"
	"slices"

	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
)

type helper struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"` // reader | builder | drawer
	Model string `json:"model"`
	Task  string `json:"task"`
	Box   string `json:"box"`   // the box of its part on the board
	State string `json:"state"` // run | ok | fail | stop
	Step  string `json:"step"`
	Steps int    `json:"steps"`
}

func (h *helper) name() string {
	switch h.Kind {
	case "reader":
		return tr("Reader")
	case "builder":
		return tr("Builder")
	case "drawer":
		return tr("Drawer")
	}
	return tr("Helper")
}

// follow brings the row of the helper up to date, or adds it.
func (c *chat) follow(h *helper) {
	for i := range c.entries {
		if e := &c.entries[i]; e.Helper != nil && e.Helper.ID == h.ID {
			e.Helper = h
			return
		}
	}
	c.entries = append(c.entries, entry{Role: "helper", Helper: h})
}

func (u *ui) helperRow(k *column, h *helper) {
	mark, ink := "●", "#1971c2"
	now := h.Step
	switch h.State {
	case "ok":
		mark, ink, now = "✓", "#2b8a3e", tr("done")
	case "fail":
		mark, ink, now = "✕", "#c92a2a", tr("could not finish")
	case "stop":
		mark, ink, now = "■", muted, tr("stopped")
	}
	who := h.name()
	if h.Model != "" {
		who += " · " + modelName(h.Model)
	}
	if h.Steps > 0 {
		now = fmt.Sprintf(tr("%s · %d steps"), or(now, tr("started")), h.Steps)
	}
	c := u.clickable("helper:" + h.ID)
	if c.Clicked(k.gtx) && h.Box != "" {
		u.reveal([]string{h.Box})
	}
	k.item(func(gtx layout.Context) layout.Dimensions {
		return c.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			if h.Box != "" {
				pointer.CursorPointer.Add(gtx.Ops)
			}
			semantic.LabelOp("helper:" + h.ID).Add(gtx.Ops)
			in := &column{u: u, gtx: gtx, w: k.w}
			in.box(hex("#f8f9fa"), "#e9ecef", 8, func(k *column) {
				k.text(mark+" "+who, 12, font.SemiBold, ink)
				k.text(h.Task, 13, font.Normal, "#1e1e1e")
				if now != "" {
					k.text(now, 12, font.Normal, muted)
				}
			})
			return layout.Dimensions{Size: image.Pt(k.w, in.y-gtx.Dp(6))} // the gap below a box: the chat has its own
		})
	})
}

// helperPart is the selected box if a helper did its part.
func (u *ui) helperPart(a *workspace) string {
	ids := u.selectedIDs()
	if len(ids) == 1 && slices.ContainsFunc(a.events, func(m moment) bool { return m.Helper == ids[0] }) {
		return ids[0]
	}
	return ""
}
