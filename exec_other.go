//go:build !windows

package main

import (
	"os/exec"
	"syscall"
)

// hideConsole keeps a child process from opening a console window, which only
// Windows has.
func hideConsole(*exec.Cmd) {}

// detachProcess starts cmd in a session of its own, so that it outlives this
// process.
func detachProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
