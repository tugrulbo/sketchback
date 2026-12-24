package main

import (
	"runtime"
	"runtime/debug"
	"sync"
	"time"
)

// idleMemory: most bytes the process may hold besides the memory Go uses. Normally ~20 MB (program
// file and Windows libraries).
const idleMemory = 40 << 20

// keepLean gives memory held for nothing back to Windows. Go's crypto library (fips140/drbg) sets aside an empty area of
// 32 MB we never use; after some starts this area takes room in memory (63 MB show).
// The first time without conditions: pages needed only at the start go too. A page given back returns by itself
// when needed. Afterwards memory that is really full is left alone.
func keepLean() {
	time.Sleep(15 * time.Second)
	trimWorkingSet()
	for range time.Tick(time.Minute) {
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		if ws := workingSet(); ws > ramBudget {
			release() // it grew during work (git output, a chat turn): give back what became free, used pages return by themselves
		} else if wasteful(ws, int64(m.HeapInuse+m.StackInuse)) {
			trimWorkingSet()
		}
	}
}

// release gives freed Go memory and untouched pages back to Windows.
func release() {
	debug.FreeOSMemory()
	trimWorkingSet()
}

var relaxMu sync.Mutex
var relaxTimer *time.Timer

// relax is called when large work (blame, git diff, file list) is done: one release 10 s after the last request.
// Measured (2026-12-22): 100 requests in a row to the project area 2.7 → 25.7 MB, Go heap 9 MB.
func relax() {
	relaxMu.Lock()
	defer relaxMu.Unlock()
	if relaxTimer == nil {
		relaxTimer = time.AfterFunc(10*time.Second, release)
		return
	}
	relaxTimer.Reset(10 * time.Second)
}

func wasteful(resident, used int64) bool { return resident-used > idleMemory }
