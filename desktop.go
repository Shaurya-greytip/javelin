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
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"
)

// desktopPort is asked for first, so the window's saved tabs, which the
// browser keeps per address, are found again.
const desktopPort = 7717

var (
	profileWait   = 4 * time.Second  // how long opening the window may wait for the shell profile
	profileLimit  = 20 * time.Second // when a profile counts as stuck
	profileMarker = "__JAVELIN_ENV__"
	launchEnv     []string // what the Mac app started Javelin with; nil outside it
)

// useLoginPath: apps opened from Finder get a bare environment, which hides
// jdtls, build tools and coding agents. A slow profile is not waited for, but
// still counts once it has loaded.
func useLoginPath() {
	launchEnv = os.Environ()
	done := make(chan struct{})
	go func() { defer close(done); _, _ = refreshEnv() }()
	select {
	case <-done:
	case <-time.After(profileWait):
	}
}

// refreshEnv returns the environment a new terminal would have, for running an
// app. In the Mac app it reads the shell profile again on every call, so a tool
// installed since is found, and Javelin's own PATH and JAVA_HOME follow it.
// Elsewhere Javelin came from a terminal and has its environment already. With
// an error, the environment is the last known one.
func refreshEnv() ([]string, error) {
	sh := os.Getenv("SHELL")
	if launchEnv == nil || sh == "" || runtime.GOOS == "windows" {
		return os.Environ(), nil
	}
	env, err := profileEnv(sh, launchEnv)
	if err != nil {
		return os.Environ(), err
	}
	var path []string
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			path = filepath.SplitList(v)
		} else if v, ok := strings.CutPrefix(kv, "JAVA_HOME="); ok && v != "" {
			os.Setenv("JAVA_HOME", v)
		}
	}
	// Javelin adds to its own PATH too (useBundledClaude), so keep the rest.
	for _, d := range filepath.SplitList(os.Getenv("PATH")) {
		if !slices.Contains(path, d) {
			path = append(path, d)
		}
	}
	os.Setenv("PATH", strings.Join(path, string(os.PathListSeparator)))
	return env, nil
}

// profileEnv starts sh as a terminal does, from base, and returns the
// environment its startup files leave behind.
func profileEnv(sh string, base []string) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), profileLimit)
	defer cancel()
	script := "printf %s " + profileMarker + "; /usr/bin/env -0; printf %s " + profileMarker
	if filepath.Base(sh) == "bash" { // a login bash skips .bashrc unless told
		script = "[ -f ~/.bashrc ] && . ~/.bashrc; " + script
	}
	cmd := exec.CommandContext(ctx, sh, "-ilc", script)
	cmd.Env = base
	cmd.Dir, _ = os.UserHomeDir()
	ownGroup(cmd) // an interactive shell must not touch our terminal
	cmd.Cancel = func() error { killGroup(cmd); return nil }
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	// The profile may print things of its own, and may leave something running
	// that holds the output open: complete output is good whatever err says.
	_, rest, _ := strings.Cut(string(out), profileMarker)
	found, _, ok := strings.Cut(rest, profileMarker)
	if !ok {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("%s took longer than %s to load its startup files", filepath.Base(sh), profileLimit)
		}
		return nil, fmt.Errorf("%s could not load its startup files: %v", filepath.Base(sh), err)
	}
	var env []string
	for _, kv := range strings.Split(found, "\x00") {
		name, _, ok := strings.Cut(kv, "=")
		switch name {
		case "", "_", "SHLVL", "PWD", "OLDPWD": // about that shell, not the user's
			continue
		}
		if ok {
			env = append(env, kv)
		}
	}
	return env, nil
}

// userCommand prepares a command line of the user's. In the Mac app it runs in
// their own shell with its startup files, as in a new terminal, because some
// commands only exist there: aliases, and functions such as SDKMAN's sdk.
// Elsewhere, or for a shell with another syntax, it runs in /bin/sh with env.
func userCommand(line, dir string, env []string) *exec.Cmd {
	sh := os.Getenv("SHELL")
	var flags, prelude string
	switch filepath.Base(sh) {
	case "zsh": // which ends its background jobs when it exits, if interactive
		flags, prelude = "-ilc", "unsetopt hup check_jobs monitor"
	case "bash": // which closes descriptors 3 and up in a login shell, so it is not one
		flags, prelude = "-ic", `. /etc/profile
for f in ~/.bash_profile ~/.bash_login ~/.profile; do [ -f "$f" ] && { . "$f"; break; }; done
set +m`
	}
	if launchEnv == nil || flags == "" {
		cmd := shellCommand(line)
		cmd.Dir, cmd.Env = dir, env
		return cmd
	}
	// What the startup files print is kept out of the log. Interactive shells
	// ignore SIGTERM, which would let the rest of the line run after Stop.
	script := prelude + "\ntrap 'exit 143' TERM\nexec >&3 2>&4 3>&- 4>&-\n" + line
	cmd := exec.Command("/bin/sh", "-c", `exec 3>&1 4>&2 >/dev/null 2>&1; exec "$0" "$1" "$2"`, sh, flags, script)
	cmd.Dir, cmd.Env = dir, launchEnv
	return cmd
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
