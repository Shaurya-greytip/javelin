//go:build !windows

package main

import (
	"os/exec"
	"syscall"
)

// ownGroup gives a command its own process group, so that a build tool and the
// app it forks can be stopped together.
func ownGroup(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

func stopGroup(cmd *exec.Cmd) { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }

// groupAlive reports whether anything is left of the group, even after the
// command that started it ended.
func groupAlive(cmd *exec.Cmd) bool { return syscall.Kill(-cmd.Process.Pid, 0) == nil }

func shellCommand(line string) *exec.Cmd { return exec.Command("/bin/sh", "-c", line) }

func killGroup(cmd *exec.Cmd) { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
