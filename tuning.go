package main

// Adjustable periods: changed on the Settings page of the window (native/developer.go) instead of constants in the code, written to settings.json.

import (
	"errors"
	"slices"
	"sync/atomic"
)

type Tuning struct {
	FadeDays      int   `json:"fade_days"`       // a board not touched for this many days fades: it gets shorter in the digest of the brain
	ArchiveDays   int   `json:"archive_days"`    // after this many days archiving is suggested
	RecallDays    []int `json:"recall_days"`     // the intervals of a recall question
	RecallRound   int   `json:"recall_round"`    // most questions in one sitting
	RecallInvite  bool  `json:"recall_invite"`   // one invitation a day when coming back to a project
	NoSuggest     bool  `json:"no_suggest"`      // no suggestions from the past while drawing
	NoPencil      bool  `json:"no_pencil"`       // Claude draws directly on the user's board too
	NoFlow        bool  `json:"no_flow"`         // Claude's drawing appears at once instead of flowing in
	NoHelpers     bool  `json:"no_helpers"`      // big work is not shared out to helpers (helpers.go)
	NoUpdates     bool  `json:"no_updates"`      // GitHub is not asked for a new version (update.go)
	NoSourceCheck bool  `json:"no_source_check"` // in research with sources the server does not look for the quote on the page (sources.go)
}

func defaultTuning() Tuning {
	return Tuning{FadeDays: 30, ArchiveDays: 90, RecallDays: []int{1, 3, 7, 21, 60, 150}, RecallRound: 3, RecallInvite: true}
}

var currentTuning atomic.Pointer[Tuning]

func tuning() Tuning {
	if t := currentTuning.Load(); t != nil {
		return *t
	}
	return defaultTuning()
}

func (t Tuning) check() error {
	switch {
	case t.FadeDays < 1 || t.FadeDays > 3650:
		return errors.New(tr("the fade period must be 1-3650 days"))
	case t.ArchiveDays <= t.FadeDays || t.ArchiveDays > 3650:
		return errors.New(tr("the archive period must be longer than the fade period (at most 3650 days)"))
	case len(t.RecallDays) < 2 || len(t.RecallDays) > 10:
		return errors.New(tr("give 2-10 recall intervals"))
	case t.RecallDays[0] != 1:
		return errors.New(tr("the first recall interval must be 1: a forgotten question comes back the next day"))
	case t.RecallDays[len(t.RecallDays)-1] > 3650:
		return errors.New(tr("a recall interval can be at most 3650 days"))
	case t.RecallRound < 1 || t.RecallRound > 20:
		return errors.New(tr("one sitting must have 1-20 questions"))
	}
	for i, d := range t.RecallDays[1:] {
		if d <= t.RecallDays[i] {
			return errors.New(tr("the recall intervals must keep growing"))
		}
	}
	return nil
}

func setTuning(t Tuning) {
	t.RecallDays = slices.Clone(t.RecallDays)
	currentTuning.Store(&t)
}
