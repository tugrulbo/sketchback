package main

// Answers that do not need Claude: if the user picked a side in a contradiction or updated the decision on the recall
// card it is clear what follows; the server works it into the map itself. The window sends these words (native/mapcard.go, native/sidecards.go)
// in English whatever its language is and shows
// them to the user translated.

import (
	"slices"
	"strings"
	"time"
)

const (
	pickedNew     = "the new one holds"
	pickedOld     = "keep the old one"
	whyPrefix     = "; reason: "
	recallAsk     = "Recall question: "
	notAnymore    = "not so any more: "
	contradiction = "Contradiction: "
)

// oldReply puts answers stored before the code was in English into these words.
func oldReply(r Reply) Reply {
	switch {
	case strings.HasPrefix(r.Question, "Çelişki: "):
		r.Question = strings.NewReplacer("Çelişki: yeni ", contradiction+"new ", "↔ önceki ", "↔ earlier ").Replace(r.Question)
		r.Answer = strings.NewReplacer("yenisi geçerli", pickedNew, "eskisi kalsın", pickedOld, "; neden: ", whyPrefix).Replace(r.Answer)
	case strings.HasPrefix(r.Question, "Hatırlama sorusu: "):
		r.Question = recallAsk + strings.TrimPrefix(r.Question, "Hatırlama sorusu: ")
		r.Answer = strings.Replace(r.Answer, "artık böyle değil: ", notAnymore, 1)
	}
	return r
}

// conflictQuestion is the contradiction question of the card (same text as in native/mapcard.go).
func conflictQuestion(r Reading) string {
	return contradiction + `new "` + r.Text + `" ↔ earlier "` + r.Against + `"`
}

// Settle handles waiting answers whose outcome is clear. rest: those Claude has to read; settled: was any handled?
func (b *Brain) Settle(board string) (rest int, settled bool) {
	v, err := b.store.Get(board)
	if err != nil {
		return 0, false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.data.Boards[board] == nil {
		return 0, false
	}
	var left []Reply
	for _, r := range b.data.Boards[board].Replies {
		if b.settleLocked(v.Project, board, r) {
			settled = true
		} else {
			left = append(left, r)
		}
	}
	if settled {
		b.data.Boards[board].Replies = left
		b.changedLocked()
	}
	return len(left), settled
}

func (b *Brain) settleLocked(project, board string, r Reply) bool {
	old := b.data.Boards[board]
	m := *old
	m.Decisions, m.Reading = slices.Clone(old.Decisions), slices.Clone(old.Reading)
	var change changeIn
	if q, ok := strings.CutPrefix(r.Question, recallAsk); ok {
		i := slices.IndexFunc(old.Recall, func(x Recall) bool { return x.Question == q && x.About != "" })
		text, ok := strings.CutPrefix(r.Answer, notAnymore)
		if i < 0 || !ok {
			return false
		}
		change = changeIn{Old: old.Recall[i].About, New: text}
	} else {
		i := slices.IndexFunc(old.Reading, func(x Reading) bool { return x.Fit == fitConflicts && conflictQuestion(x) == r.Question })
		if i < 0 {
			return false
		}
		side, why, _ := strings.Cut(r.Answer, whyPrefix)
		x := &m.Reading[i]
		switch side {
		case pickedOld:
			x.Text += " (the old decision holds: " + x.Against + ")"
			x.Fit, x.Against, x.AgainstBoard = "", "", ""
			b.data.Boards[board] = &m
			return true
		case pickedNew:
			change = changeIn{Old: x.Against, New: x.Text, Why: why, Board: x.AgainstBoard}
			x.Fit, x.Against, x.AgainstBoard = fitNew, "", ""
		default:
			return false
		}
	}
	changes, commit, err := b.applyChangesLocked(project, board, &m, []changeIn{change})
	if err != nil {
		return false // the earlier information is not a decision (e.g. a note): let Claude work out what it means
	}
	recall, err := nextRecall(old.Recall, nil, m.Decisions, changes, time.Now())
	if err != nil {
		return false
	}
	m.Recall = recall
	commit()
	b.data.Boards[board] = &m
	b.doubtLocked(project, changes)
	return true
}

// Stale: did the board change after its map (or has it no map at all)?
func (b *Brain) Stale(board string) bool {
	v, err := b.store.Get(board)
	if err != nil {
		return true
	}
	m, stale := b.BoardMapFor(board, v.DrawingVersion)
	return m == nil || stale
}
