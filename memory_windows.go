package main

import (
	"syscall"
	"unsafe"
)

var processMemoryInfo = syscall.NewLazyDLL("kernel32.dll").NewProc("K32GetProcessMemoryInfo")

// workingSet is the size of the process in memory (WorkingSet64 of Get-Process), bytes.
func workingSet() int64 {
	var c struct {
		cb, pageFaults                           uint32
		peakWorkingSet, workingSet               uintptr
		peakPaged, paged, peakNonPaged, nonPaged uintptr
		pagefile, peakPagefile                   uintptr
	}
	c.cb = uint32(unsafe.Sizeof(c))
	if processMemoryInfo.Find() != nil {
		return 0
	}
	process, _ := syscall.GetCurrentProcess()
	if ok, _, _ := processMemoryInfo.Call(uintptr(process), uintptr(unsafe.Pointer(&c)), uintptr(c.cb)); ok == 0 {
		return 0
	}
	return int64(c.workingSet)
}

var emptyWorkingSet = syscall.NewLazyDLL("kernel32.dll").NewProc("K32EmptyWorkingSet")

// trimWorkingSet lets go of all pages of the process; used ones come back when touched.
func trimWorkingSet() bool {
	if emptyWorkingSet.Find() != nil {
		return false
	}
	process, _ := syscall.GetCurrentProcess()
	ok, _, _ := emptyWorkingSet.Call(uintptr(process))
	return ok != 0
}
