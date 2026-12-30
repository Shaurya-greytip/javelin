package main

// Running apps from the workbench: a project in the list can be started and
// stopped, and its log read, without opening the workspace. The app belongs to
// the workbench: it stops when px0 does. What to run is worked out here for
// Spring Boot and sbt; workbench_command.go runs it, or the user's own command.

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	wbAppLogLines  = 3000             // lines kept per app
	wbAppStopGrace = 10 * time.Second // Spring's shutdown hooks run in this time
	wbMaxProjects  = 40               // projects one "add projects" may add
)

type wbApp struct {
	state   string // "starting", "running", "stopped", "failed"
	err     string
	port    int
	started time.Time
	cmd     *exec.Cmd
	done    chan struct{}
	log     []string
	dropped int // lines already trimmed from the front of log

	// See workbench_command.go.
	set       wbRun // what the user chose for this project, if anything
	custom    bool  // runs the user's own command
	slow      bool  // compiles first, so being alive does not mean being up
	debugPort int   // a debugger's port, which is not the app's
	halted    bool  // stopped on request, so its exit status is no failure
	stopping  bool  // the stop command is still running
	exited    bool  // the command itself ended; the app may live on without it
}

type wbAppView struct {
	State string `json:"state"`
	Error string `json:"error,omitempty"`
	Port  int    `json:"port,omitempty"`
	// Setup is set when Javelin does not know what to run here.
	Setup bool `json:"setup,omitempty"`
}

// wbApps holds the apps by workspace id.
type wbApps struct {
	mu     sync.Mutex
	byID   map[string]*wbApp
	closed bool
}

// view describes a project's app, or nil for a folder with nothing to run.
func (a *wbApps) view(it wbItem) *wbAppView {
	a.mu.Lock()
	defer a.mu.Unlock()
	if app := a.byID[it.ID]; app != nil {
		return &wbAppView{State: app.state, Error: app.err, Port: app.port}
	}
	runs := it.Runs
	if runs == nil && !guarded(it.Path) {
		runs = canRun(it)
	}
	if it.Kind != "dir" {
		return nil
	}
	// Unknown counts as yes: starting it says what is missing.
	return &wbAppView{State: "stopped", Setup: runs != nil && !*runs && it.Run.command() == ""}
}

func canRun(it wbItem) *bool {
	ok := it.Kind == "dir" && (hasBuildFile(it.Path) || exists(it.Path, "build.sbt"))
	return &ok
}

func (app *wbApp) active() bool { return app.state == "starting" || app.state == "running" }

func (a *wbApps) start(it wbItem) error {
	// Before the lock: a shell profile can take seconds to load.
	env, envErr := refreshEnv()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return errors.New("Javelin is shutting down")
	}
	if app := a.byID[it.ID]; app != nil && app.active() {
		return nil
	}
	app := &wbApp{state: "starting", started: time.Now(), done: make(chan struct{})}
	if envErr != nil {
		app.add("Javelin: " + envErr.Error() + ". Tools set up there may not be found.")
	}
	if it.Run != nil {
		app.set = *it.Run
	}
	if p := app.set.Port; p != 0 && portOpen(p) {
		return fmt.Errorf("something is already running on port %d; stop it first", p)
	}
	var err error
	if app.set.Command != "" {
		app.custom = true
		app.slow = sbtCommand.MatchString(app.set.Command)
		if envErr != nil { // loading the startup files again would fail again
			app.cmd = shellCommand(app.set.Command)
			app.cmd.Dir, app.cmd.Env = it.Path, env
		} else {
			app.cmd = userCommand(app.set.Command, it.Path, env)
		}
	} else if app.cmd, err = runCommand(it.Path, env); err != nil {
		return err
	} else {
		app.slow = filepath.Base(app.cmd.Path) == "sbt"
	}
	if err := a.launch(app); err != nil {
		return err
	}
	a.byID[it.ID] = app
	return nil
}

var (
	ansiCodes  = regexp.MustCompile("\x1b\\[[0-9;?]*[A-Za-z]")
	appPort    = regexp.MustCompile(`\b(?:Tomcat|Netty|Jetty|Undertow) started on ports?(?:\(s\))?:? (\d+)`)
	debugPort  = regexp.MustCompile(`Listening for transport dt_socket at address: (?:\S+:)?(\d+)`)
	sbtCommand = regexp.MustCompile(`(?:^|[\s/])sbt\s`)
	sbtRunning = regexp.MustCompile(`^\[info\] running (?:\(fork\) )?\S`)
	appStarted = regexp.MustCompile(`: Started \S+ in [\d.]+ seconds`)
)

// add records a line of output and learns the port and readiness from it.
// The caller holds the lock.
func (app *wbApp) add(line string) {
	line = ansiCodes.ReplaceAllString(line, "")
	app.log = append(app.log, line)
	if n := len(app.log) - wbAppLogLines; n > 0 {
		app.log = append([]string(nil), app.log[n:]...)
		app.dropped += n
	}
	if m := debugPort.FindStringSubmatch(line); m != nil {
		app.debugPort, _ = strconv.Atoi(m[1])
	}
	if m := appPort.FindStringSubmatch(line); m != nil && app.port == 0 && app.set.Port == 0 { // a management port comes later
		app.port, _ = strconv.Atoi(m[1])
	}
	if app.state == "starting" && (appStarted.MatchString(line) || app.slow && sbtRunning.MatchString(line)) {
		app.state = "running"
	}
}

// failure picks the line that best explains why an app exited.
func (app *wbApp) failure() string {
	for _, head := range []string{"Description:", "* What went wrong:"} {
		for i, l := range app.log {
			if strings.TrimSpace(l) != head {
				continue
			}
			for _, next := range app.log[i+1:] {
				if s := strings.TrimSpace(next); s != "" {
					return s
				}
			}
		}
	}
	for _, l := range app.log {
		if strings.Contains(l, "ERROR") || strings.Contains(l, "error:") {
			return strings.TrimSpace(l)
		}
	}
	if app.custom { // a shell says what went wrong last
		for i := len(app.log) - 1; i > 0; i-- {
			if l := strings.TrimSpace(app.log[i]); l != "" {
				return l
			}
		}
	}
	return "it exited; see the log"
}

func (a *wbApps) close() {
	a.mu.Lock()
	a.closed = true
	var ids []string
	for id := range a.byID {
		ids = append(ids, id)
	}
	a.mu.Unlock()
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func() { defer wg.Done(); a.stop(id) }()
	}
	wg.Wait()
}

/* ---------- what to run ---------- */

// errNoCommand means that only the user can say what to run.
type errNoCommand string

func (e errNoCommand) Error() string { return string(e) }

// runCommand works out how to start the Spring Boot app in root, or the sbt
// project there, in the environment env.
func runCommand(root string, env []string) (*exec.Cmd, error) {
	mods := bootModules(root)
	switch {
	case len(mods) == 0 && exists(root, "build.sbt"):
		tool, err := buildTool(root, "sbt", "sbt", "sbt")
		if err != nil {
			return nil, err
		}
		cmd := exec.Command(tool, "run")
		cmd.Dir, cmd.Env = root, env
		return cmd, nil
	case len(mods) == 0:
		return nil, errNoCommand("Javelin does not know how to run this project. Give the command you would type in a terminal.")
	case len(mods) > 1:
		return nil, errNoCommand(fmt.Sprintf("This project has %d applications (%s). Give the command for the one to run, or add its folder as a project.", len(mods), strings.Join(mods, ", ")))
	}
	mod := mods[0]
	dir := filepath.Join(root, mod)
	jdks := findJDKs()
	var cmd *exec.Cmd
	var java string
	if exists(dir, "pom.xml") {
		tool, err := buildTool(root, "mvnw", "mvn", "Maven")
		if err != nil {
			return nil, err
		}
		cmd = exec.Command(tool, "-B", "-f", filepath.Join(dir, "pom.xml"), "spring-boot:run")
		java = mavenJDK(jdks, dir, root)
	} else {
		// A module opened on its own still builds with its parent's wrapper.
		top := gradleRoot(root)
		if why := gradleBlocked(top, jdks); why != "" {
			return nil, errors.New(why)
		}
		tool, err := buildTool(top, "gradlew", "gradle", "Gradle")
		if err != nil {
			return nil, err
		}
		// Without a daemon nothing stays in memory once the app stops.
		cmd = exec.Command(tool, "-p", dir, "--no-daemon", "--console=plain", "bootRun")
		java = gradleJDK(top, jdks)
	}
	cmd.Dir = root
	cmd.Env = slices.Clip(env)
	if java != "" {
		cmd.Env = append(cmd.Env, "JAVA_HOME="+java)
	}
	return cmd, nil
}

func buildTool(root, wrapper, tool, name string) (string, error) {
	if runtime.GOOS == "windows" {
		for _, ext := range []string{".bat", ".cmd"} {
			if exists(root, wrapper+ext) {
				return filepath.Join(root, wrapper+ext), nil
			}
		}
	} else if st, err := os.Stat(filepath.Join(root, wrapper)); err == nil && !st.IsDir() {
		if st.Mode()&0o111 == 0 {
			return "", fmt.Errorf("%s is not executable; run: chmod +x %s", wrapper, wrapper)
		}
		return filepath.Join(root, wrapper), nil
	}
	if p, err := exec.LookPath(tool); err == nil {
		return p, nil
	}
	return "", fmt.Errorf("%s is not installed, and the project has no %s wrapper", name, wrapper)
}

func gradleRoot(dir string) string {
	for d := dir; ; {
		if exists(d, "gradlew") || exists(d, "settings.gradle") || exists(d, "settings.gradle.kts") {
			return d
		}
		up := filepath.Dir(d)
		if up == d {
			return dir
		}
		d = up
	}
}

var pomJava = regexp.MustCompile(`<(?:java\.version|maven\.compiler\.release|maven\.compiler\.source)>\s*(?:1\.)?(\d+)`)

// mavenJDK picks the oldest installed JDK new enough for the project: compiler
// plugins such as Lombok tend to break on the newest ones.
func mavenJDK(jdks []jdk, dirs ...string) string {
	want := 17
	for _, d := range dirs {
		b, _ := os.ReadFile(filepath.Join(d, "pom.xml"))
		if m := pomJava.FindSubmatch(b); m != nil {
			want, _ = strconv.Atoi(string(m[1]))
			break
		}
	}
	best := ""
	for _, k := range jdks { // newest first
		if k.major >= want {
			best = k.home
		}
	}
	return best
}

// bootModules lists the modules, relative to root, that hold a class with
// @SpringBootApplication.
func bootModules(root string) []string {
	var mods []string
	filepath.WalkDir(root, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if e.IsDir() {
			name := e.Name()
			rel, _ := filepath.Rel(root, p)
			if p != root && (strings.HasPrefix(name, ".") || name == "node_modules" || name == "target" || name == "build") ||
				strings.Count(rel, string(filepath.Separator)) > 15 {
				return fs.SkipDir
			}
			return nil
		}
		if ext := filepath.Ext(p); ext != ".java" && ext != ".kt" {
			return nil
		}
		i := strings.Index(p, filepath.FromSlash("/src/main/"))
		if i < len(root) || !isProject(p[:i]) {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil || !bootApp.Match(b) {
			return nil
		}
		mod, _ := filepath.Rel(root, p[:i])
		if len(mods) == 0 || mods[len(mods)-1] != mod {
			mods = append(mods, mod)
		}
		return nil
	})
	return mods
}

var bootApp = regexp.MustCompile(`(?m)^\s*@SpringBootApplication\b`)

/* ---------- HTTP ---------- */

// localRunner lets only this machine start apps or read their logs, even when
// px0 was made reachable from the network.
func localRunner(w http.ResponseWriter, r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsLoopback() {
		fail(w, http.StatusForbidden, "apps can only be run from the computer Javelin is on")
		return false
	}
	return true
}

func (wb *workbench) handleAppStart(w http.ResponseWriter, r *http.Request) {
	it, ok := wb.appPost(w, r)
	if !ok {
		return
	}
	if err := wb.apps.start(it); err != nil {
		var ask errNoCommand
		if errors.As(err, &ask) {
			writeJSON(w, map[string]any{"needCommand": true, "why": err.Error()})
			return
		}
		fail(w, http.StatusBadRequest, it.Title+": "+err.Error())
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (wb *workbench) handleAppStop(w http.ResponseWriter, r *http.Request) {
	it, ok := wb.appPost(w, r)
	if !ok {
		return
	}
	if err := wb.apps.stop(it.ID); err != nil {
		fail(w, http.StatusBadRequest, it.Title+": "+err.Error())
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (wb *workbench) appPost(w http.ResponseWriter, r *http.Request) (wbItem, bool) {
	if !localPost(w, r) || !localRunner(w, r) {
		return wbItem{}, false
	}
	var body struct {
		ID string `json:"id"`
	}
	if readJSONBody(r, &body) != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return wbItem{}, false
	}
	it, ok := wb.store.Get(body.ID)
	if !ok || it.Kind != "dir" {
		fail(w, http.StatusNotFound, "unknown project")
		return wbItem{}, false
	}
	return it, true
}

// handleAppLog returns the log lines after number `from`, and the number to
// ask from next.
func (wb *workbench) handleAppLog(w http.ResponseWriter, r *http.Request) {
	if !trustedGet(w, r) || !localRunner(w, r) {
		return
	}
	q := r.URL.Query()
	from, _ := strconv.Atoi(q.Get("from"))
	lines, next, run := []string{}, 0, int64(0)
	wb.apps.mu.Lock()
	if app := wb.apps.byID[q.Get("id")]; app != nil {
		next, run = app.dropped+len(app.log), app.started.UnixNano()
		if q.Get("run") != strconv.FormatInt(run, 10) { // restarted since: a new log
			from = 0
		}
		lines = append(lines, app.log[min(max(from-app.dropped, 0), len(app.log)):]...)
	}
	wb.apps.mu.Unlock()
	writeJSON(w, map[string]any{"lines": lines, "next": next, "run": strconv.FormatInt(run, 10)})
}

// handleAdd lists a project without opening it: the folder itself, or, when it
// is not a project, the projects directly inside it.
func (wb *workbench) handleAdd(w http.ResponseWriter, r *http.Request) {
	if !localPost(w, r) {
		return
	}
	var body struct {
		Path string `json:"path"`
	}
	if readJSONBody(r, &body) != nil || body.Path == "" {
		fail(w, http.StatusBadRequest, "path is required")
		return
	}
	dir, err := expandPath(body.Path, wb.cwd)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	found := projectsIn(dir)
	if len(found) == 0 {
		fail(w, http.StatusBadRequest, "no Maven, Gradle or sbt projects in "+tildePath(dir))
		return
	}
	added := 0
	err = wb.store.Update(func(f *wbFile) {
		known := map[string]bool{}
		for _, it := range f.Items {
			known[it.ID] = true
		}
		for _, p := range found {
			if it := wbDirItem(p); !known[it.ID] {
				it.LastOpened = time.Now().UnixMilli()
				it.Runs = canRun(it)
				f.Items = append(f.Items, it)
				added++
			}
		}
	})
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]any{"added": added, "found": len(found)})
}

// isProject looks for a build file in dir itself, not below it.
func isProject(dir string) bool { return exists(dir, "pom.xml") || hasGradle(dir) }

func projectsIn(dir string) []string {
	listed := func(d string) bool { return isProject(d) || exists(d, "build.sbt") }
	if listed(dir) {
		return []string{dir}
	}
	ents, _ := os.ReadDir(dir)
	var out []string
	for _, e := range ents {
		p := filepath.Join(dir, e.Name())
		if !strings.HasPrefix(e.Name(), ".") && !askFirst(p) && len(out) < wbMaxProjects && listed(p) {
			out = append(out, p)
		}
	}
	return out
}
