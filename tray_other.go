//go:build !windows

package main

// The tray icon is for Windows only; on other systems the program opens with its window and closes with Ctrl+C.
func runTray(open, quit func()) {}

func removeTray() {}

func showError(text string) {}
func tellError(text string) {}
