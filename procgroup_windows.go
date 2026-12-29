package main

import (
	"os/exec"
	"strconv"
)

func ownGroup(cmd *exec.Cmd) {}

// Windows has no signal to ask nicely with, so both end the process tree.
func stopGroup(cmd *exec.Cmd) { killGroup(cmd) }
func killGroup(cmd *exec.Cmd) {
	_ = exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run()
}
