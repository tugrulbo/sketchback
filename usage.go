package main

// Token use of the in-app Claude: totals per day and model (data/usage.json), with a rough cost.
// The use of Claude Code does not show here: it goes to its own account, the server only knows the text it gave it.

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// price in dollars per 1 million tokens (Anthropic prices of 2026-11). Writing to the cache costs 1.25 times the input.
type price struct{ in, out, cacheRead float64 }

var prices = map[string]price{
	"claude-opus-5-5":   {4, 20, 0.20},
	"claude-sonnet-5-5": {2, 10, 0.10},
	"claude-haiku-5-5":  {0.10, 0.50, 0.01},
	"claude-fable-5-2":  {8, 40, 0.20},
}

func usageCost(model string, in, cacheRead, cacheWrite, out int64) float64 {
	p := prices[model]
	if model == "claude-haiku-5-5" && in+cacheRead+cacheWrite > 100_000 {
		p = price{0.50, 2.50, 0.05}
	}
	return (float64(in)*p.in + float64(cacheWrite)*p.in*1.25 + float64(cacheRead)*p.cacheRead + float64(out)*p.out) / 1e6
}

type dayUsage struct {
	Day        string  `json:"day"`
	Model      string  `json:"model"`
	Runs       int     `json:"runs"`
	Input      int64   `json:"input"`
	CacheRead  int64   `json:"cache_read"`
	CacheWrite int64   `json:"cache_write"`
	Output     int64   `json:"output"`
	Cost       float64 `json:"cost"`
}

const maxUsageDays = 90

type usageBook struct {
	mu   sync.Mutex
	path string
	days []dayUsage // from old to new
}

var usage = &usageBook{}

func (u *usageBook) open(dir string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.path, u.days = filepath.Join(dir, "usage.json"), nil
	if data, err := os.ReadFile(u.path); err == nil {
		if err := json.Unmarshal(data, &u.days); err != nil {
			log.Printf("usage.json could not be read: %v", err)
		}
	}
}

func (u *usageBook) add(r apiRun) {
	if r.Rounds == 0 {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	day := r.Time.Format("2006-01-02")
	i := slices.IndexFunc(u.days, func(d dayUsage) bool { return d.Day == day && d.Model == r.Model })
	if i < 0 {
		u.days = append(u.days, dayUsage{Day: day, Model: r.Model})
		i = len(u.days) - 1
	}
	d := &u.days[i]
	d.Runs++
	d.Input += r.Input
	d.CacheRead += r.CacheRead
	d.CacheWrite += r.CacheWrite
	d.Output += r.Output
	d.Cost += r.Cost
	oldest := r.Time.Add(-maxUsageDays * 24 * time.Hour).Format("2006-01-02")
	u.days = slices.DeleteFunc(u.days, func(d dayUsage) bool { return strings.Compare(d.Day, oldest) < 0 })
	if u.path == "" {
		return
	}
	data, err := json.MarshalIndent(u.days, "", " ")
	if err == nil {
		err = os.WriteFile(u.path, data, 0o644)
	}
	if err != nil {
		log.Printf("usage.json could not be written: %v", err)
	}
}

func (u *usageBook) list() []dayUsage {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]dayUsage{}, u.days...)
}
