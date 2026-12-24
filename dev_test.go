package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestTuning(t *testing.T) {
	t.Cleanup(func() { currentTuning.Store(nil) })
	store, brain := newTestBrain(t)
	agent := NewAgent(brain.store.dir, store, brain.hub, brain, nil)
	for name, change := range map[string]func(*Tuning){
		"archive before fade": func(x *Tuning) { x.ArchiveDays = x.FadeDays },
		"shrinking intervals": func(x *Tuning) { x.RecallDays = []int{1, 7, 3} },
		"first not tomorrow":  func(x *Tuning) { x.RecallDays = []int{2, 7} },
		"no intervals":        func(x *Tuning) { x.RecallDays = nil },
		"empty round":         func(x *Tuning) { x.RecallRound = 0 },
	} {
		bad := defaultTuning()
		change(&bad)
		if agent.UpdateSettings(settingsIn{Tuning: &bad}) == nil {
			t.Errorf("%s must be rejected", name)
		}
	}
	id := drawnBoard(t, store, "eski")
	agoDays(store, brain, id, 12)
	if boardIn2(t, brain, id).Faded {
		t.Fatal("12 days is fresh by default")
	}
	key, good := "sk-test", defaultTuning()
	good.FadeDays, good.ArchiveDays, good.RecallDays = 10, 20, []int{1, 2}
	if err := agent.UpdateSettings(settingsIn{APIKey: &key, Tuning: &good}); err != nil {
		t.Fatal(err)
	}
	if !boardIn2(t, brain, id).Faded || recallDue(time.Now(), 5).Sub(time.Now()) > 52*time.Hour { // 04:00 two days later: past 49 hours after midnight
		t.Fatal("new durations must apply at once")
	}
	currentTuning.Store(nil)
	again := NewAgent(brain.store.dir, store, brain.hub, brain, nil)
	if tuning().FadeDays != 10 || again.settings.APIKey != key {
		t.Fatal("settings must survive a restart")
	}
	if data, _ := os.ReadFile(again.settingsPath()); !strings.Contains(string(data), "fade_days") {
		t.Fatalf("%s", data)
	}
}

func TestToolLog(t *testing.T) {
	toolLog = &ring[toolCall]{max: 3}
	run := logged("demo", func(_ context.Context, in boardIn) (toolOut, error) {
		if in.Board == "bad" {
			return toolOut{}, errors.New("did not work")
		}
		return textOut("tamam"), nil
	})
	for _, b := range []string{"a", "b", "c", "bad"} {
		_, _ = run(withViewer(context.Background(), "chat:x"), boardIn{Board: b})
	}
	got := toolLog.newest()
	if len(got) != 3 || !got[0].Failed || got[0].Result != "did not work" || got[2].Target != "b" || got[1].Viewer != "chat:x" {
		t.Fatalf("%+v", got)
	}
}
