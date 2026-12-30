package main

// Running a project with a command, the user's own or one runCommand chose.
//
// A build tool stays in the foreground for as long as the app runs. A start
// script may do the same, or put the app in the background and end at once.
// So after a user's command ends well, the app is followed by, in this order:
//
//  1. its process group: background processes of a script stay in it;
//  2. its port, for an app that left the group (a service, a container);
//  3. the stop command: the app counts as running until that is used.
//
// With none of them there is nothing to follow, and the page says so.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	wbAppPoll     = 500 * time.Millisecond
	wbAppSettle   = 15 * time.Second // alive this long without a known port counts as up
	wbAppPortWait = 3 * time.Minute  // for the port, once the start command has ended
	wbAppStopWait = 30 * time.Second // for the stop command
)

// wbRun is how the user wants a project run. Every part is optional.
type wbRun struct {
	Command string `json:"command,omitempty"`
	Stop    string `json:"stop,omitempty"`
	Port    int    `json:"port,omitempty"`
}

func (r *wbRun) command() string {
	if r == nil {
		return ""
	}
	return r.Command
}

// launch starts app.cmd and follows it. The caller holds the lock.
func (a *wbApps) launch(app *wbApp) error {
	cmd := app.cmd
	shown := strings.Join(cmd.Args, " ")
	if app.custom {
		shown = app.set.Command
	}
	app.add("$ " + shown)
	// A pipe of our own: with one from os/exec, Wait would close it on an app
	// that a script left in the background, and its next write would kill it.
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	cmd.Stdout, cmd.Stderr = w, w
	if app.custom || app.slow {
		// Kept open and silent: Play, for one, stops when its input ends.
		if _, err := cmd.StdinPipe(); err != nil {
			r.Close()
			w.Close()
			return err
		}
	}
	ownGroup(cmd)
	err = cmd.Start()
	w.Close()
	if err != nil {
		r.Close()
		return err
	}
	read := make(chan struct{})
	go func() {
		defer close(read)
		defer r.Close()
		out := &lineWriter{fn: a.adder(app)}
		buf := make([]byte, 32<<10)
		for {
			n, err := r.Read(buf)
			out.Write(buf[:n])
			if err != nil {
				out.Flush()
				return
			}
		}
	}()
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	go a.follow(app, exited, read)
	return nil
}

func (a *wbApps) adder(app *wbApp) func(string) {
	return func(line string) {
		a.mu.Lock()
		defer a.mu.Unlock()
		app.add(line)
	}
}

// follow keeps app's state true until the app is gone.
func (a *wbApps) follow(app *wbApp, exited <-chan error, read <-chan struct{}) {
	finish := func(state, msg string) {
		select { // the last lines often say why
		case <-read:
		case <-time.After(time.Second):
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		if state == "failed" && msg == "" {
			msg = app.failure()
		}
		app.state, app.err, app.port = state, msg, 0
		close(app.done)
	}
	up := func(port int) {
		a.mu.Lock()
		defer a.mu.Unlock()
		app.state = "running"
		if port != 0 {
			app.port = port
		}
	}

	var ended time.Time // when the command itself ended
	own := false        // the app was seen in the command's group after that
	missed, polls := 0, 0
	want := app.set.Port
	tick := time.NewTicker(wbAppPoll)
	defer tick.Stop()
	for {
		var err error
		select {
		case err = <-exited:
			exited, ended = nil, time.Now()
		case <-tick.C:
		}
		polls++
		a.mu.Lock()
		app.exited = !ended.IsZero()
		state, port, debug, halted, stopping := app.state, app.port, app.debugPort, app.halted, app.stopping
		a.mu.Unlock()

		alive := groupAlive(app.cmd)
		if app.exited && (!app.custom || err != nil) && !halted {
			if alive {
				killGroup(app.cmd) // whatever outlived the build tool
			}
			if err != nil {
				finish("failed", "")
			} else {
				finish("stopped", "")
			}
			return
		}
		open := want != 0 && portOpen(want)

		if !app.exited || alive {
			switch {
			case open:
				own = own || app.exited
				up(want)
			case want != 0:
				// Not up yet, or busy.
			case port == 0 && (app.custom || app.slow) && (polls < 120 || polls%10 == 0):
				if p := groupPort(app.cmd, debug); p != 0 {
					own = own || app.exited
					up(p)
				} else if state == "starting" && !app.slow && time.Since(app.started) > wbAppSettle {
					up(0)
				}
			}
			if app.exited && time.Since(ended) > wbAppSettle {
				own = true
			}
			continue
		}

		// Nothing is left in the group.
		switch {
		case stopping:
		case halted && !open:
			finish("stopped", "")
			return
		case open:
			missed = 0
			up(want)
		case want != 0 && state == "running":
			if missed++; missed >= 4 {
				finish("stopped", fmt.Sprintf("It stopped answering on port %d. See the log.", want))
				return
			}
		case want != 0:
			if time.Since(ended) > wbAppPortWait {
				finish("failed", fmt.Sprintf("Nothing answered on port %d after the command ended. See the log.", want))
				return
			}
		case own:
			finish("stopped", "It stopped by itself. See the log.")
			return
		case app.set.Stop != "":
			up(0)
		default:
			finish("stopped", "The command ended. If the app is still running in the background, add its port or a stop command in Run settings.")
			return
		}
	}
}

// stop ends an app: with the user's stop command if there is one, then by
// ending whatever of it is still in its process group.
func (a *wbApps) stop(id string) error {
	a.mu.Lock()
	app := a.byID[id]
	if app == nil || !app.active() || app.stopping {
		a.mu.Unlock()
		return nil
	}
	app.halted, app.stopping = true, app.set.Stop != ""
	a.mu.Unlock()
	gone := func(d time.Duration) bool {
		select {
		case <-app.done:
			return true
		case <-time.After(d):
			return false
		}
	}

	var stopErr error
	if app.set.Stop != "" {
		stopErr = a.runStop(app)
		a.mu.Lock()
		unsure := app.exited && app.set.Port == 0 && !groupAlive(app.cmd)
		app.stopping = false
		a.mu.Unlock()
		if gone(wbAppStopGrace) {
			if unsure && stopErr != nil { // nothing else tells whether it worked
				return stopErr
			}
			return nil
		}
	}
	if groupAlive(app.cmd) {
		stopGroup(app.cmd)
		if gone(wbAppStopGrace) {
			return nil
		}
		if groupAlive(app.cmd) {
			killGroup(app.cmd)
		}
	}
	if gone(3 * time.Second) {
		return nil
	}
	a.mu.Lock()
	app.halted = false
	a.mu.Unlock()
	if stopErr != nil {
		return stopErr
	}
	if app.set.Stop != "" {
		return fmt.Errorf("the stop command ran, but the app still answers on port %d", app.set.Port)
	}
	return errors.New("it runs in the background, out of Javelin's reach; add a stop command in Run settings")
}

func (a *wbApps) runStop(app *wbApp) error {
	add := a.adder(app)
	add("$ " + app.set.Stop)
	ctx, cancel := context.WithTimeout(context.Background(), wbAppStopWait)
	defer cancel()
	cmd := shellCommand(app.set.Stop)
	cmd.Dir, cmd.Env = app.cmd.Dir, app.cmd.Env
	out := &lineWriter{fn: add}
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = 2 * time.Second
	ownGroup(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var err error
	select {
	case err = <-done:
	case <-ctx.Done():
		killGroup(cmd)
		<-done
		err = ctx.Err()
	}
	out.Flush()
	if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		return fmt.Errorf("the stop command failed (%v); see the log", err)
	}
	return nil
}

func portOpen(port int) bool {
	c, err := net.DialTimeout("tcp", net.JoinHostPort("localhost", strconv.Itoa(port)), 300*time.Millisecond)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// groupPort finds the port that a command's processes listen on. Of several it
// takes the lowest, leaving out the debugger's and the temporary ones JMX uses.
func groupPort(cmd *exec.Cmd, debug int) int {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, "lsof", "-nP", "-a", "-g", strconv.Itoa(cmd.Process.Pid), "-iTCP", "-sTCP:LISTEN", "-Fn").Output()
	return lowestPort(string(out), debug)
}

func lowestPort(lsof string, debug int) int {
	best := 0
	for line := range strings.Lines(lsof) {
		line = strings.TrimSpace(line)
		i := strings.LastIndexByte(line, ':')
		if !strings.HasPrefix(line, "n") || i < 0 {
			continue
		}
		p, _ := strconv.Atoi(line[i+1:])
		if p > 0 && p < 49152 && p != debug && (best == 0 || p < best) {
			best = p
		}
	}
	return best
}

/* ---------- settings ---------- */

var (
	scriptStart = regexp.MustCompile(`(?m)^\s*\(?["']?(?:[\w-]+["']?\s*\|\s*["']?)*start["']?(?:\s*\|\s*["']?[\w-]+["']?)*\s*\)`)
	scriptStop  = regexp.MustCompile(`(?m)^\s*\(?["']?(?:[\w-]+["']?\s*\|\s*["']?)*stop["']?(?:\s*\|\s*["']?[\w-]+["']?)*\s*\)`)
	makeRun     = regexp.MustCompile(`(?m)^(run|start)\s*:([^=]|$)`)
	// Scripts that are not for running the app.
	otherScript = regexp.MustCompile(`(?i)(^|[-_.])(install|setup|test|build|deploy|release|clean|lint|format|entrypoint|stop|shutdown)([-_.]|$)`)
)

// suggestRuns lists commands that may start the project in root. They are only
// offered: a script can do anything, so the user has to choose it.
func suggestRuns(root string) []wbRun {
	out := []wbRun{}
	if exists(root, "build.sbt") {
		tool := "sbt"
		if st, err := os.Stat(filepath.Join(root, "sbt")); err == nil && !st.IsDir() {
			tool = "./sbt"
		}
		out = append(out, wbRun{Command: tool + " run"})
	}
	scripts, _ := filepath.Glob(filepath.Join(root, "*.sh"))
	inBin, _ := filepath.Glob(filepath.Join(root, "bin", "*.sh"))
	for _, p := range append(scripts, inBin...) {
		name := filepath.Base(p)
		st, err := os.Stat(p)
		if err != nil || st.IsDir() || st.Size() > 1<<20 || otherScript.MatchString(strings.TrimSuffix(name, ".sh")) || len(out) >= 6 {
			continue
		}
		rel, _ := filepath.Rel(root, p)
		call := "./" + filepath.ToSlash(rel)
		if strings.ContainsAny(call, " '\"$`\\&;|<>()*?") {
			call = "'" + strings.ReplaceAll(call, "'", `'\''`) + "'"
		}
		if st.Mode()&0o111 == 0 {
			call = "sh " + call
		}
		b, _ := os.ReadFile(p)
		run := wbRun{Command: call}
		if scriptStart.Match(b) {
			run.Command += " start"
			if scriptStop.Match(b) {
				run.Stop = call + " stop"
			}
		}
		out = append(out, run)
	}
	if b, err := os.ReadFile(filepath.Join(root, "Makefile")); err == nil {
		if m := makeRun.FindSubmatch(b); m != nil {
			out = append(out, wbRun{Command: "make " + string(m[1])})
		}
	}
	return out
}

// handleAppSettings reads or saves how a project is run.
func (wb *workbench) handleAppSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		if !trustedGet(w, r) || !localRunner(w, r) {
			return
		}
		it, ok := wb.store.Get(r.URL.Query().Get("id"))
		if !ok || it.Kind != "dir" {
			fail(w, http.StatusNotFound, "unknown project")
			return
		}
		set := wbRun{}
		if it.Run != nil {
			set = *it.Run
		}
		auto := ""
		if cmd, err := runCommand(it.Path, os.Environ()); err == nil {
			auto = strings.ReplaceAll(strings.Join(cmd.Args, " "), it.Path+string(filepath.Separator), "./")
		}
		writeJSON(w, map[string]any{"title": it.Title, "path": tildePath(it.Path), "run": set, "auto": auto, "suggestions": suggestRuns(it.Path)})
		return
	}
	if !localPost(w, r) || !localRunner(w, r) {
		return
	}
	var body struct {
		ID string `json:"id"`
		wbRun
	}
	if readJSONBody(r, &body) != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	set := wbRun{Command: strings.TrimSpace(body.Command), Stop: strings.TrimSpace(body.Stop), Port: body.Port}
	if set.Port < 0 || set.Port > 65535 {
		fail(w, http.StatusBadRequest, "the port must be between 1 and 65535")
		return
	}
	found := false
	err := wb.store.Update(func(f *wbFile) {
		for i := range f.Items {
			if f.Items[i].ID == body.ID && f.Items[i].Kind == "dir" {
				found = true
				f.Items[i].Run = nil
				if set != (wbRun{}) {
					f.Items[i].Run = &set
				}
			}
		}
	})
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !found {
		fail(w, http.StatusNotFound, "unknown project")
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}
