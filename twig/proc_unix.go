//go:build !windows

package main

import (
	"os/exec"
	"syscall"
)

// isolate detaches git from any terminal, so ssh or a credential helper can
// never block on a hidden prompt, and makes the whole process group killable.
func isolate(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGTERM) }
}
