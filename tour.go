package main

// Walkthrough: Claude explains the board step by step (tell). Each step is a group of elements + a short text; the window moves the camera to them,
// fades the others, shows the text below and reads it with the computer's own voice if wanted. The walkthrough is in the board
// file (one per board, a new one replaces the old one) and so in git too. All of it is code, no tokens.

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	maxTourSteps = 20
	maxTourText  = 300
)

type TourStep struct {
	Elements []string `json:"elements,omitempty"`
	Text     string   `json:"text"`
}

type Tour struct {
	Title string     `json:"title,omitempty"`
	At    time.Time  `json:"at"`
	Steps []TourStep `json:"steps"`
}

type tellIn struct {
	Board string     `json:"board" jsonschema:"board id"`
	Title string     `json:"title,omitempty" jsonschema:"short name of the walkthrough (e.g. 'How the payment flow works')"`
	Steps []tellStep `json:"steps" jsonschema:"steps in the order of telling (at most 20). An empty list deletes the walkthrough"`
}

type tellStep struct {
	Elements []string `json:"elements,omitempty" jsonschema:"ids of the elements shown in this step; arrows between them come by themselves. Empty: the whole board (overview)"`
	Text     string   `json:"text" jsonschema:"what you say in this step, 1-3 short sentences in the user's language (at most 300 characters); it may be read aloud, so no abbreviations or symbols"`
}

func tell(store *Store, hub *Hub, in tellIn) (toolOut, error) {
	v, err := store.Get(in.Board)
	if err != nil {
		return toolOut{}, err
	}
	if len(in.Steps) == 0 {
		if err := store.SetTour(in.Board, nil); err != nil {
			return toolOut{}, err
		}
		hub.Broadcast(in.Board, Op{"type": "tour", "board": in.Board, "tour": nil})
		return textOut("walkthrough deleted"), nil
	}
	if len(in.Steps) > maxTourSteps {
		return toolOut{}, fmt.Errorf("at most %d steps: split the subject or join steps", maxTourSteps)
	}
	t := &Tour{Title: shorten(strings.TrimSpace(in.Title), 80), At: time.Now()}
	var unknown []string
	for i, s := range in.Steps {
		text := strings.Join(strings.Fields(s.Text), " ")
		if text == "" {
			return toolOut{}, fmt.Errorf("step %d has no text", i+1)
		}
		if runes(text) > maxTourText {
			return toolOut{}, fmt.Errorf("step %d has %d characters: at most %d, shorten it or split it", i+1, runes(text), maxTourText)
		}
		ids := existing(v.Elements, s.Elements)
		for _, id := range s.Elements {
			if !slices.Contains(ids, id) && !slices.Contains(unknown, id) {
				unknown = append(unknown, id)
			}
		}
		t.Steps = append(t.Steps, TourStep{Elements: ids, Text: text})
	}
	if err := store.SetTour(in.Board, t); err != nil {
		return toolOut{}, err
	}
	if !slices.Contains(hub.OpenBoards(), in.Board) {
		hub.Broadcast("", Op{"type": "focus", "board": in.Board})
	}
	hub.Broadcast(in.Board, Op{"type": "tour", "board": in.Board, "tour": t})
	out := fmt.Sprintf("walkthrough ready: %d steps. The user plays it with ▶ Walkthrough on the board (camera, highlight, voice if wanted); do not explain at length in the chat, tell them to press ▶", len(t.Steps))
	if len(unknown) > 0 {
		out += "\nwarning: ids that are not on the board were skipped: " + strings.Join(unknown, ", ")
	}
	return textOut("%s", out), nil
}

// SetTour writes the walkthrough (nil deletes it). It does not change elements: rev and map do not go out of date.
func (s *Store) SetTour(board string, t *Tour) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.boards[board]
	if b == nil {
		return fmt.Errorf("%w: %s", ErrNoBoard, board)
	}
	if b.Tour == nil && t == nil {
		return errors.New(tr("there is no walkthrough on this board"))
	}
	b.Tour = t
	s.scheduleSaveLocked(b)
	return nil
}

// tourLine is for get_board: is there a walkthrough, is there a step whose elements were deleted.
func tourLine(sb *strings.Builder, v BoardView) {
	t := v.Tour
	if t == nil {
		return
	}
	var gone []string
	for i, s := range t.Steps {
		if len(s.Elements) > 0 && len(existing(v.Elements, s.Elements)) < len(s.Elements) {
			gone = append(gone, fmt.Sprint(i+1))
		}
	}
	fmt.Fprintf(sb, "walkthrough: %q, %d steps", t.Title, len(t.Steps))
	if len(gone) > 0 {
		fmt.Fprintf(sb, " (steps whose elements were deleted: %s; if the drawing changed write it again with tell)", strings.Join(gone, ", "))
	}
	sb.WriteByte('\n')
}

// formatTour in the file: the title on one line, every step on one line (readable git diffs).
func formatTour(sb *strings.Builder, t *Tour) {
	sb.WriteString(",\n  \"tour\": {\"title\": ")
	sb.Write(jsonBytes(t.Title))
	sb.WriteString(", \"at\": ")
	sb.Write(jsonBytes(t.At))
	sb.WriteString(", \"steps\": [\n")
	for i, s := range t.Steps {
		sb.WriteString("    ")
		sb.Write(jsonBytes(s))
		if i < len(t.Steps)-1 {
			sb.WriteByte(',')
		}
		sb.WriteByte('\n')
	}
	sb.WriteString("  ]}")
}
