package main

import "testing"

func TestWastefulMemory(t *testing.T) {
	const mb = 1 << 20
	for _, c := range []struct {
		resident, used int64
		want           bool
	}{
		{63 * mb, 5 * mb, true},    // 32 MB in memory, empty
		{23 * mb, 5 * mb, false},   // normal
		{35 * mb, 14 * mb, false},  // a chat turn with pictures
		{120 * mb, 95 * mb, false}, // really full: do not empty it every minute
		{0, 5 * mb, false},         // a system that cannot measure
	} {
		if got := wasteful(c.resident, c.used); got != c.want {
			t.Errorf("wasteful(%d MB, %d MB) = %v", c.resident/mb, c.used/mb, got)
		}
	}
}

func TestTrimWorkingSet(t *testing.T) {
	block := make([]byte, 48<<20)
	for i := 0; i < len(block); i += 4096 {
		block[i] = byte(i >> 12)
	}
	before := workingSet()
	if before == 0 || !trimWorkingSet() {
		t.Skip("not on this system")
	}
	if after := workingSet(); after > before-40<<20 {
		t.Errorf("not given back: %d → %d MB", before>>20, after>>20)
	}
	for i := 0; i < len(block); i += 4096 {
		if block[i] != byte(i>>12) {
			t.Fatal("the data is damaged")
		}
	}
}
