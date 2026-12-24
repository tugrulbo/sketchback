package main

import "testing"

// On a small screen the strip that says what Claude does, the buttons at the top right and the cards must not lie on each other.
func TestNarrowWindowKeepsButtonsFree(t *testing.T) {
	w := pencilBoard(t)
	w.scale = 1.4
	w.u.update = &updateInfo{Version: "v1.0.0", Latest: "v1.1.0"}
	w.f.Lock()
	w.f.work = []any{obj{"board": "b", "title": "Tahta", "step": "s", "permissions": []any{obj{"id": "p1", "tool": "wants to edit a file", "detail": "a_very_long_name_of_a_file.go"}}}}
	w.f.Unlock()
	w.u.loadWork(true)
	w.u.openChat(true)
	w.settle()
	w.settle()
	for _, id := range []string{"map:button", "talk:open", "strip:yes", "strip:no"} {
		if _, ok := w.where(id); !ok { // where fails when something covers it
			t.Errorf("no %s", id)
		}
	}
	w.push("side:update")
	w.push("update:close")
}

func TestTimelineFollowsTheLanguage(t *testing.T) {
	w := projectWindow(t)
	defer setLanguage(langEnglish)
	day := func() string {
		for _, r := range w.u.area.rows {
			if r.moment == -1 {
				return r.day
			}
		}
		return ""
	}
	w.soon("the days", func() bool { return day() == "Today" })
	w.u.changeLanguage(langTurkish)
	w.soon("the days in Turkish", func() bool { return day() == "Bugün" })
}
