package main

// Support for the Mac app (mac/), which runs `px0 -desktop` and shows the
// workbench in its own window.

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// desktopPort is asked for first, so the window's saved tabs, which the
// browser keeps per address, are found again.
const desktopPort = 7717

// useLoginPath: apps opened from Finder get a bare PATH, which hides jdtls,
// build tools and coding agents. JAVA_HOME is set in shell profiles too.
func useLoginPath() {
	sh := os.Getenv("SHELL")
	if sh == "" || runtime.GOOS == "windows" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, sh, "-ilc", `printf '\n__JAVELIN__%s\n%s' "$PATH" "$JAVA_HOME"`)
	ownGroup(cmd) // an interactive shell must not touch our terminal
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	_, found, ok := strings.Cut(string(out), "__JAVELIN__")
	if err != nil || !ok {
		return
	}
	path, java, _ := strings.Cut(found, "\n")
	if path = strings.TrimSpace(path); path != "" {
		os.Setenv("PATH", path)
	}
	if java = strings.TrimSpace(java); java != "" && os.Getenv("JAVA_HOME") == "" {
		os.Setenv("JAVA_HOME", java)
	}
}

// followWindow tells the app where the workbench is, and stops px0 when the
// app goes away, even by crashing: its end of stdin closes.
func followWindow(u string, stop chan<- os.Signal) {
	fmt.Println(wbReadyPrefix + u)
	go func() {
		io.Copy(io.Discard, os.Stdin)
		stop <- syscall.SIGTERM
	}()
}

// surviveClosedOutput keeps a write to stdout or stderr from killing px0 once
// whoever read them is gone: it still has apps and workspaces to stop. The
// signal is caught rather than ignored, because children inherit ignoring it.
func surviveClosedOutput() {
	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
}
