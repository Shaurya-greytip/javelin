package main

import (
	"os/exec"
	"strconv"
	"syscall"
)

func ownGroup(cmd *exec.Cmd) {}

// Windows has no signal to ask nicely with, so both end the process tree.
func stopGroup(cmd *exec.Cmd) { killGroup(cmd) }

// Windows has no process groups to ask about: only the command itself is known.
func groupAlive(cmd *exec.Cmd) bool { return cmd.ProcessState == nil }

func shellCommand(line string) *exec.Cmd {
	cmd := exec.Command("cmd")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd /S /C "` + line + `"`} // quotes stay as typed
	return cmd
}

func killGroup(cmd *exec.Cmd) {
	_ = exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run()
}
