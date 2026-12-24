package main

// Measuring the harness: how does Claude use the tools, do the instructions reach it? Totals per day, data/harness.json (90 days).
// No content is written, only numbers. Behaviour is counted per session: did it read the brain before drawing, did it map the work,
// did it look again without need. Settings → Harness in the window shows it.

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// claudeCodeLimit: Claude Code gives the model only this many characters of the server instructions and of a tool description.
const claudeCodeLimit = 4096

// warningMark starts the line that says something in a drawing has to be corrected.
const warningMark = "\nwarnings:"

type toolStat struct {
	Calls  int   `json:"calls"`
	Failed int   `json:"failed,omitempty"`
	Warned int   `json:"warned,omitempty"` // the drawing result had a warning
	Ms     int64 `json:"ms"`               // total
	MaxMs  int64 `json:"max_ms"`
	In     int64 `json:"in"` // written by Claude, bytes
	Out    int64 `json:"out"`
	Images int   `json:"images,omitempty"`
}

type harnessDay struct {
	Day        string               `json:"day"`
	Tools      map[string]*toolStat `json:"tools"`
	Sessions   int                  `json:"sessions"`
	Drew       int                  `json:"drew"`        // session that drew
	BrainFirst int                  `json:"brain_first"` // read the brain before drawing
	Mapped     int                  `json:"mapped"`      // mapped after drawing
	Wasted     int                  `json:"wasted"`      // looked at the same board right after a drawing without warnings
}

type harnessSession struct {
	at                  time.Time
	brain, drew, mapped bool
	clean               string // board just drawn on without warnings
}

type harnessBook struct {
	mu        sync.Mutex
	path      string
	days      []*harnessDay // from old to new
	sessions  map[string]*harnessSession
	saveTimer *time.Timer
}

var harness = &harnessBook{sessions: map[string]*harnessSession{}}

func (h *harnessBook) open(dir string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.path, h.days = filepath.Join(dir, "harness.json"), nil
	if data, err := os.ReadFile(h.path); err == nil {
		if err := json.Unmarshal(data, &h.days); err != nil {
			log.Printf("harness.json could not be read: %v", err)
		}
	}
}

func (h *harnessBook) dayLocked(now time.Time) *harnessDay {
	day := now.Format("2006-01-02")
	if n := len(h.days); n > 0 && h.days[n-1].Day == day {
		return h.days[n-1]
	}
	d := &harnessDay{Day: day, Tools: map[string]*toolStat{}}
	h.days = append(h.days, d)
	h.days = slices.Clone(h.days[max(0, len(h.days)-maxUsageDays):])
	return d
}

func (h *harnessBook) sessionLocked(viewer string, d *harnessDay, now time.Time) *harnessSession {
	s := h.sessions[viewer]
	if s == nil {
		for k, o := range h.sessions { // finished sessions should not pile up
			if now.Sub(o.at) > 12*time.Hour {
				delete(h.sessions, k)
			}
		}
		s = &harnessSession{}
		h.sessions[viewer] = s
		d.Sessions++
	}
	s.at = now
	return s
}

// briefed: the brain was given in the request without a tool call (start / map prompt, first message of the chat).
func (h *harnessBook) briefed(viewer string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now()
	h.sessionLocked(viewer, h.dayLocked(now), now).brain = true
}

func (h *harnessBook) add(c toolCall, warned bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	d := h.dayLocked(c.Time)
	t := d.Tools[c.Tool]
	if t == nil {
		t = &toolStat{}
		d.Tools[c.Tool] = t
	}
	if c.Tool == "listen" {
		c.Ms = 0 // its waiting is not slowness
	}
	t.Calls++
	t.Ms += c.Ms
	t.MaxMs = max(t.MaxMs, c.Ms)
	t.In += int64(c.In)
	t.Out += int64(c.Out)
	if c.Failed {
		t.Failed++
	}
	if warned {
		t.Warned++
	}
	if c.Image > 0 {
		t.Images++
	}
	s := h.sessionLocked(c.Viewer, d, c.Time)
	clean := s.clean
	s.clean = ""
	switch c.Tool {
	case "get_brain":
		s.brain = true
	case "apply_ops", "draw_diagram", "draw_sequence", "draw_technical", "draw_wireframe", "draw_chart", "show_work":
		if c.Failed {
			break
		}
		if !warned {
			s.clean = c.Target
		}
		if !s.drew {
			s.drew = true
			d.Drew++
			if s.brain {
				d.BrainFirst++
			}
		}
	case "map_board":
		if s.drew && !s.mapped && !c.Failed {
			s.mapped = true
			d.Mapped++
		}
	case "get_board":
		if clean != "" && clean == c.Target && c.Image == 0 {
			d.Wasted++
		}
	}
	h.saveLocked()
}

func (h *harnessBook) saveLocked() {
	if h.path == "" || h.saveTimer != nil {
		return
	}
	h.saveTimer = time.AfterFunc(2*time.Second, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.saveTimer = nil
		data, err := json.MarshalIndent(h.days, "", " ")
		if err == nil {
			err = os.WriteFile(h.path, data, 0o644)
		}
		if err != nil {
			log.Printf("harness.json could not be written: %v", err)
		}
	})
}

type harnessText struct {
	Name  string `json:"name"`
	Chars int    `json:"chars"`
	Limit int    `json:"limit"`
}

type harnessView struct {
	Days     []*harnessDay `json:"days"`
	Texts    []harnessText `json:"texts"`   // texts with a cut-off limit, longest first
	ToolsOut int           `json:"tools"`   // number of tools
	Schemas  int           `json:"schemas"` // all tool definitions, characters
	Brain    int           `json:"brain"`   // brain digest of the largest project, characters
	BrainMax int           `json:"brain_max"`
	Session  int           `json:"sessions"` // open sessions being followed
}

func (h *harnessBook) view(tools []toolDef, brain *Brain) harnessView {
	v := harnessView{Texts: []harnessText{{"instructions", runes(instructions), claudeCodeLimit}}, ToolsOut: len(tools), BrainMax: briefBudget}
	for _, t := range tools {
		v.Texts = append(v.Texts, harnessText{t.Name, runes(t.Desc), claudeCodeLimit})
		v.Schemas += runes(t.Desc) + runes(string(jsonBytes(t.Schema)))
	}
	slices.SortStableFunc(v.Texts, func(a, b harnessText) int { return b.Chars - a.Chars })
	v.Texts = v.Texts[:min(len(v.Texts), 6)]
	for _, p := range brain.store.Projects() {
		v.Brain = max(v.Brain, runes(brain.Context(p.ID, "")))
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	v.Session = len(h.sessions)
	// a copy: the counters go on changing once the lock is released
	_ = json.Unmarshal(jsonBytes(h.days), &v.Days)
	if v.Days == nil {
		v.Days = []*harnessDay{}
	}
	return v
}

func runes(s string) int { return len([]rune(s)) }
