//go:build !windows

package main

import (
	"fmt"
	"os"
)

// workingSet is the size of the process in memory, bytes. 0 on a system without /proc.
func workingSet() int64 {
	data, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		return 0
	}
	var total, resident int64
	if _, err := fmt.Sscan(string(data), &total, &resident); err != nil {
		return 0
	}
	return resident * int64(os.Getpagesize())
}

// trimWorkingSet is needed on Windows only.
func trimWorkingSet() bool { return false }
