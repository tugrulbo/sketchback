package main

import (
	"os/exec"
	"syscall"
)

// hidden keeps a child process from opening a console window (when the program without a console starts Claude Code).
func hidden(cmd *exec.Cmd) *exec.Cmd {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	return cmd
}
