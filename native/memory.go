package main

import (
	"runtime/debug"
	"syscall"
	"time"
)

var setWorkingSet = syscall.NewLazyDLL("kernel32.dll").NewProc("SetProcessWorkingSetSize")

const restAfter = 5 * time.Second

// rest gives unused memory back to Windows once nothing has been drawn for a while (as memory.go does for the server).
// A page that is needed again comes back by itself.
func rest() *time.Timer {
	return time.AfterFunc(restAfter, func() {
		debug.FreeOSMemory()
		self, _ := syscall.GetCurrentProcess()
		setWorkingSet.Call(uintptr(self), ^uintptr(0), ^uintptr(0))
	})
}
