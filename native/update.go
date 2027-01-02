package main

// update.go: a newer Sketchback on GitHub (update.go of the server) shows as a row under Settings. Nothing is fetched before the user
// presses Update on its card.

import (
	"fmt"
	"image"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
)

type updateInfo struct {
	Version string `json:"version"` // empty: built by hand
	Latest  string `json:"latest"`  // empty: nothing newer
	Page    string `json:"page"`
	State   string `json:"state"` // loading | failed
	Note    string `json:"note"`
}

func (v *updateInfo) news() bool { return v != nil && v.Latest != "" }

func bareVersion(tag string) string { return strings.TrimPrefix(tag, "v") }

// line is what Settings says about the version.
func (v *updateInfo) line() string {
	if v.Version == "" {
		return tr("Built by hand: it does not look for new versions")
	}
	return fmt.Sprintf(tr("Version %s"), bareVersion(v.Version))
}

func (u *ui) loadUpdate() {
	var v updateInfo
	if u.c.get("/api/update", &v) == nil {
		u.mu.Lock()
		u.update = &v
		u.mu.Unlock()
		u.refresh()
	}
}

func (u *ui) updateCard(gtx layout.Context) {
	v := u.update
	if !u.updateOpen || !v.news() {
		return
	}
	u.island(gtx, &u.tags[29], func(image.Point) image.Point { return u.leftCard(gtx) }, func(gtx layout.Context) layout.Dimensions {
		w := max(gtx.Dp(160), min(gtx.Dp(276), u.room()))
		gtx.Constraints = layout.Constraints{Min: image.Pt(w, 0), Max: image.Pt(w, max(gtx.Dp(120), u.size.Y-u.rise-u.bars-gtx.Dp(90)))}
		return u.scrolled(gtx, "update", func(c *column) {
			if c.head(fmt.Sprintf(tr("Sketchback %s is out"), bareVersion(v.Latest)), "#862e9c", "update:close") {
				u.updateOpen = false
			}
			if v.State == "loading" {
				c.text(tr("Downloading and checking it. Sketchback will close and open again by itself."), 13.5, font.Normal, "#1e1e1e")
				return
			}
			c.text(fmt.Sprintf(tr("You have %s. Your boards and the brain stay as they are."), bareVersion(v.Version)), 13.5, font.Normal, "#1e1e1e")
			run := pill{id: "update:run", text: tr("Update"), back: purple, hint: tr("Sketchback closes and opens again")}
			if v.State == "failed" {
				c.text(v.Note, 13, font.Normal, "#c92a2a")
				run.text = tr("Try again")
			}
			switch c.pills(run, pill{id: "update:page", text: tr("What is new"), plain: true, hint: v.Page}) {
			case 0:
				v.State = "loading"
				go func() {
					if err := u.c.post("/api/update", nil, nil); err != nil {
						u.loadUpdate()
					}
				}()
			case 1:
				go openLink(v.Page)
			}
		})
	})
}
