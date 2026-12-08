//go:build unix

package ui

import (
	"os/exec"
	"syscall"
)

// detach runs cmd in its own session so it survives the terminal closing.
func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
