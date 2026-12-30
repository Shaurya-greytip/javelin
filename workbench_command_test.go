//go:build !windows

package main

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// TestMain lets this test binary stand in for an app: it serves on a port
// until it is told to stop.
func TestMain(m *testing.M) {
	if addr := os.Getenv("JAVELIN_TEST_APP"); addr != "" {
		if os.Getenv("JAVELIN_TEST_DETACH") != "" { // as a real daemon does
			cmd := exec.Command(os.Args[0])
			cmd.Env = append(os.Environ(), "JAVELIN_TEST_DETACH=")
			ownGroup(cmd)
			cmd.Start()
			os.WriteFile("pid", []byte(fmt.Sprint(cmd.Process.Pid)), 0o644)
			os.Exit(0)
		}
		fmt.Println("app is up")
		time.AfterFunc(60*time.Second, func() { os.Exit(9) }) // never outlive a failed test for long
		http.ListenAndServe(addr, nil)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

type appRig struct {
	t    *testing.T
	apps *wbApps
	it   wbItem
}

func (r appRig) get() (state, msg string, port int, log string) {
	r.apps.mu.Lock()
	defer r.apps.mu.Unlock()
	app := r.apps.byID[r.it.ID]
	return app.state, app.err, app.port, strings.Join(app.log, "\n")
}

func (r appRig) wait(want string) {
	r.t.Helper()
	for end := time.Now().Add(12 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if s, _, _, _ := r.get(); s == want {
			return
		}
	}
	s, msg, port, log := r.get()
	r.t.Fatalf("never %s: %s %q port %d\n%s", want, s, msg, port, log)
}

// Every way a start command may behave.
func TestRunAnyCommand(t *testing.T) {
	poll, settle, wait := wbAppPoll, wbAppSettle, wbAppPortWait
	wbAppPoll, wbAppSettle, wbAppPortWait = 50*time.Millisecond, 700*time.Millisecond, time.Second
	t.Cleanup(func() { wbAppPoll, wbAppSettle, wbAppPortWait = poll, settle, wait })
	self, _ := os.Executable()

	// run starts a project whose cougar.sh has this body. $APP serves on port.
	run := func(t *testing.T, body string, set wbRun, port int) (appRig, error) {
		dir := t.TempDir()
		script := fmt.Sprintf("#!/bin/sh\nAPP='env JAVELIN_TEST_APP=127.0.0.1:%d %s'\n%s\n", port, self, body)
		os.WriteFile(filepath.Join(dir, "cougar.sh"), []byte(script), 0o755)
		it := wbDirItem(dir)
		it.Run = &set
		r := appRig{t, &wbApps{byID: map[string]*wbApp{}}, it}
		t.Cleanup(r.apps.close)
		return r, r.apps.start(it)
	}
	start := func(t *testing.T, body string, set wbRun, port int) appRig {
		t.Helper()
		if set.Command == "" {
			set.Command = "./cougar.sh start"
		}
		r, err := run(t, body, set, port)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	stopped := func(t *testing.T, r appRig, port int) {
		t.Helper()
		if err := r.apps.stop(r.it.ID); err != nil {
			t.Error(err)
		}
		if s, msg, _, _ := r.get(); s != "stopped" || msg != "" {
			t.Errorf("after stop: %s %q", s, msg)
		}
		if port != 0 && portOpen(port) {
			t.Error("still answering after stop")
		}
	}
	_, noLsof := exec.LookPath("lsof")

	t.Run("stays open, port given", func(t *testing.T) {
		t.Parallel()
		p := freePort(t)
		r := start(t, "exec $APP", wbRun{Port: p}, p)
		r.wait("running")
		if _, _, got, _ := r.get(); got != p {
			t.Errorf("port %d", got)
		}
		stopped(t, r, p)
	})
	t.Run("stays open, no port at all", func(t *testing.T) {
		t.Parallel()
		r := start(t, "echo working; sleep 40", wbRun{}, 0)
		r.wait("running")
		stopped(t, r, 0)
	})
	t.Run("port found by itself", func(t *testing.T) {
		if noLsof != nil {
			t.Skip("needs lsof")
		}
		t.Parallel()
		p := 23000 + os.Getpid()%20000
		r := start(t, "$APP", wbRun{}, p)
		for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			if _, _, got, _ := r.get(); got == p {
				break
			}
		}
		if _, _, got, _ := r.get(); got != p {
			t.Errorf("port %d, want %d", got, p)
		}
		stopped(t, r, p)
	})
	t.Run("goes to the background", func(t *testing.T) {
		t.Parallel()
		p := freePort(t)
		r := start(t, "$APP &\necho started", wbRun{Port: p}, p)
		r.wait("running")
		time.Sleep(500 * time.Millisecond)
		if s, _, _, log := r.get(); s != "running" || !strings.Contains(log, "app is up") {
			t.Errorf("%s, log:\n%s", s, log)
		}
		stopped(t, r, p)
	})
	t.Run("background, nothing configured", func(t *testing.T) {
		t.Parallel()
		p := freePort(t)
		r := start(t, "nohup $APP >/dev/null 2>&1 &", wbRun{}, p)
		r.wait("running")
		stopped(t, r, p)
	})
	t.Run("detached with a stop command", func(t *testing.T) {
		t.Parallel()
		p := freePort(t)
		r := start(t, "case $1 in\nstart) JAVELIN_TEST_DETACH=1 $APP ;;\nstop) kill $(cat pid) ;;\nesac", wbRun{Stop: "./cougar.sh stop", Port: p}, p)
		r.wait("running")
		stopped(t, r, p)
	})
	t.Run("detached with a stop command but no port", func(t *testing.T) {
		t.Parallel()
		p := freePort(t)
		r := start(t, "case $1 in\nstart) JAVELIN_TEST_DETACH=1 $APP >/dev/null 2>&1 ;;\nstop) kill $(cat pid); sleep .3 ;;\nesac", wbRun{Stop: "./cougar.sh stop"}, p)
		r.wait("running")
		stopped(t, r, p)
	})
	t.Run("detached without a stop command says so", func(t *testing.T) {
		t.Parallel()
		p := freePort(t)
		r := start(t, "JAVELIN_TEST_DETACH=1 $APP >/dev/null 2>&1", wbRun{Port: p}, p)
		r.wait("running")
		if err := r.apps.stop(r.it.ID); err == nil || !strings.Contains(err.Error(), "add a stop command") {
			t.Errorf("err = %v", err)
		}
		if s, _, _, _ := r.get(); s != "running" {
			t.Errorf("state %s although it still runs", s)
		}
		exec.Command("sh", "-c", "kill $(cat '"+filepath.Join(r.it.Path, "pid")+"')").Run()
		r.wait("stopped") // noticed when it goes away by itself
	})
	t.Run("a one-off command", func(t *testing.T) {
		t.Parallel()
		r := start(t, "echo done", wbRun{}, 0)
		r.wait("stopped")
		if _, msg, _, _ := r.get(); !strings.Contains(msg, "stop command in Run settings") {
			t.Errorf("message %q", msg)
		}
	})
	t.Run("fails", func(t *testing.T) {
		t.Parallel()
		r := start(t, "echo 'no database' >&2; exit 3", wbRun{}, 0)
		r.wait("failed")
		if _, msg, _, _ := r.get(); msg != "no database" {
			t.Errorf("message %q", msg)
		}
	})
	t.Run("no such command", func(t *testing.T) {
		t.Parallel()
		r := start(t, "", wbRun{Command: "./nothere.sh start"}, 0)
		r.wait("failed")
		if _, msg, _, _ := r.get(); !strings.Contains(msg, "nothere.sh") {
			t.Errorf("message %q", msg)
		}
	})
	t.Run("the port never answers", func(t *testing.T) {
		t.Parallel()
		r := start(t, "echo ok", wbRun{Port: freePort(t)}, 0)
		r.wait("failed")
	})
	t.Run("the port is taken", func(t *testing.T) {
		t.Parallel()
		l, _ := net.Listen("tcp", "127.0.0.1:0")
		defer l.Close()
		_, err := run(t, "", wbRun{Command: "true", Port: l.Addr().(*net.TCPAddr).Port}, 0)
		if err == nil || !strings.Contains(err.Error(), "already running on port") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("ignores a polite stop and a broken stop command", func(t *testing.T) {
		if testing.Short() {
			t.Skip("waits out the grace periods")
		}
		t.Parallel()
		r := start(t, "trap '' TERM\necho on\nwhile :; do sleep 1; done", wbRun{Stop: "./nothere.sh"}, 0)
		r.wait("running")
		stopped(t, r, 0)
	})
	t.Run("options, variables and quotes", func(t *testing.T) {
		t.Parallel()
		r := start(t, `echo "$PROFILE|$1|$2"`, wbRun{Command: `PROFILE=dev ./cougar.sh "two words" --port=1 && true`}, 0)
		r.wait("stopped")
		if _, _, _, log := r.get(); !strings.Contains(log, "dev|two words|--port=1") {
			t.Error(log)
		}
	})
	t.Run("input stays open", func(t *testing.T) { // Play stops when it ends
		t.Parallel()
		r := start(t, "read x; echo input ended", wbRun{}, 0)
		r.wait("running")
		stopped(t, r, 0)
	})
}

func TestSuggestRuns(t *testing.T) {
	root := writeTree(t, map[string]string{
		"build.sbt":   "",
		"cougar.sh":   "#!/bin/sh\ncase \"$1\" in\n  start)\n  x;;\n  'stop'|quit) y;;\nesac\n",
		"launch.sh":   "echo",
		"build.sh":    "echo",
		"run-test.sh": "echo",
		"Makefile":    "all:\n\ttrue\nrun: all\n\ttrue\n",
	})
	os.Chmod(filepath.Join(root, "cougar.sh"), 0o755)
	want := []wbRun{{Command: "sbt run"}, {Command: "./cougar.sh start", Stop: "./cougar.sh stop"}, {Command: "sh ./launch.sh"}, {Command: "make run"}}
	if got := suggestRuns(root); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
}

func TestSbtProject(t *testing.T) {
	root := writeTree(t, map[string]string{"build.sbt": "", "sbt": "#!/bin/sh\n"})
	os.Chmod(filepath.Join(root, "sbt"), 0o755)
	cmd, err := runCommand(root, os.Environ())
	if err != nil || !reflect.DeepEqual(cmd.Args, []string{filepath.Join(root, "sbt"), "run"}) {
		t.Fatalf("%v %v", cmd, err)
	}
	if got := projectsIn(root); !reflect.DeepEqual(got, []string{root}) || !*canRun(wbDirItem(root)) {
		t.Errorf("not listed: %v", got)
	}
	app := &wbApp{state: "starting", slow: true}
	app.add("[info] compiling 3 Scala sources")
	if app.state != "starting" {
		t.Error("up while compiling")
	}
	app.add("[info] running (fork) com.acme.Main ")
	if app.state != "running" {
		t.Error("not up")
	}
	if p := lowestPort("p12\nn*:9000\nn127.0.0.1:5005\nn[::1]:8080\nn*:51234\n", 5005); p != 8080 {
		t.Errorf("lowestPort = %d", p)
	}
}

func TestRunSettings(t *testing.T) {
	st := newTestStore(t)
	wb := newWorkbench("/", t.TempDir(), "unused", nil)
	defer wb.Close()
	it := wbDirItem(t.TempDir())
	st.Record(it)
	if v := wb.view(mustGet(t, wb, it.ID)); v.App == nil || !v.App.Setup {
		t.Fatalf("app %+v", v.App)
	}
	if w := postLocal(t, wb, "/api/wb/app/start", `{"id":"`+it.ID+`"}`); !strings.Contains(w, "needCommand") {
		t.Errorf("start: %s", w)
	}
	if w := postLocal(t, wb, "/api/wb/app/settings", `{"id":"`+it.ID+`","command":" ./cougar.sh start ","stop":"./cougar.sh stop","port":8080}`); !strings.Contains(w, "ok") {
		t.Errorf("save: %s", w)
	}
	st.Record(it) // opening it again keeps them
	got := mustGet(t, wb, it.ID)
	if got.Run == nil || *got.Run != (wbRun{"./cougar.sh start", "./cougar.sh stop", 8080}) || wb.view(got).App.Setup {
		t.Errorf("saved %+v", got.Run)
	}
	if w := postLocal(t, wb, "/api/wb/app/settings", `{"id":"`+it.ID+`","port":70000}`); !strings.Contains(w, "65535") {
		t.Errorf("bad port: %s", w)
	}
	postLocal(t, wb, "/api/wb/app/settings", `{"id":"`+it.ID+`"}`)
	if got := mustGet(t, wb, it.ID); got.Run != nil {
		t.Errorf("not cleared: %+v", got.Run)
	}
}

func mustGet(t *testing.T, wb *workbench, id string) wbItem {
	t.Helper()
	it, ok := wb.store.Get(id)
	if !ok {
		t.Fatal("project is gone")
	}
	return it
}

func postLocal(t *testing.T, wb *workbench, path, body string) string {
	t.Helper()
	r := httptest.NewRequest("POST", "http://127.0.0.1:7777"+path, strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:5555"
	r.Header.Set("Origin", "http://127.0.0.1:7777")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	wb.ServeHTTP(w, r)
	return w.Body.String()
}
