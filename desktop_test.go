//go:build !windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// profileHome sets up a home folder whose shell profile adds a tool, the way
// SDKMAN does, and Javelin as Finder starts it.
func profileHome(t *testing.T, shell, rc, extra string) (home string) {
	t.Helper()
	sh, err := exec.LookPath(shell)
	if err != nil {
		t.Skip(shell + " is not installed")
	}
	home = t.TempDir()
	bin := filepath.Join(home, "tools")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(p, s string, mode os.FileMode) {
		if err := os.WriteFile(p, []byte(s), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(bin, "sbt"), "#!/bin/sh\necho \"fake sbt $* token=$TOKEN\"\n", 0o755)
	write(filepath.Join(home, rc), "echo welcome\nexport PATH=\"$HOME/tools:$PATH\" TOKEN='two\nlines'\n"+extra, 0o644)
	t.Setenv("HOME", home)
	t.Setenv("ZDOTDIR", home)
	t.Setenv("SHELL", sh)
	t.Setenv("PATH", "/usr/bin:/bin:/usr/sbin:/sbin")
	t.Setenv("JAVA_HOME", "")
	launchEnv = os.Environ()
	limit := profileLimit
	t.Cleanup(func() { launchEnv, profileLimit = nil, limit })
	return home
}

func TestStartLoadsShellProfile(t *testing.T) {
	for _, c := range []struct{ name, shell, rc, extra string }{
		{"zshrc", "zsh", ".zshrc", ""},
		{"bashrc", "bash", ".bashrc", ""},
		{"left something running", "zsh", ".zshrc", "sleep 5 &\n"},
		{"ends badly", "zsh", ".zshrc", "false\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			profileHome(t, c.shell, c.rc, c.extra)
			dir := t.TempDir()
			for _, run := range []*wbRun{{Command: "sbt compile run"}, nil} { // the user's command, and Javelin's own
				if err := os.WriteFile(filepath.Join(dir, "build.sbt"), nil, 0o644); err != nil {
					t.Fatal(err)
				}
				r := appRig{t, &wbApps{byID: map[string]*wbApp{}}, wbItem{ID: "p", Kind: "dir", Path: dir, Run: run}}
				os.Setenv("PATH", "/usr/bin:/bin:/usr/sbin:/sbin")
				if err := r.apps.start(r.it); err != nil {
					t.Fatal(err)
				}
				r.wait("stopped")
				if _, _, _, log := r.get(); !strings.Contains(log, "fake sbt") || !strings.Contains(log, "token=two\nlines") {
					t.Fatalf("the profile was not used:\n%s", log)
				}
			}
		})
	}
}

func TestRefreshEnv(t *testing.T) {
	home := profileHome(t, "zsh", ".zshrc", "export JAVA_HOME=/some/jdk\n")
	os.Setenv("PATH", "/usr/bin:/only/javelin")
	env, err := refreshEnv()
	if err != nil {
		t.Fatal(err)
	}
	for _, kv := range env {
		if strings.HasPrefix(kv, "PWD=") || strings.HasPrefix(kv, "SHLVL=") {
			t.Errorf("kept %s", kv)
		}
	}
	path := filepath.SplitList(os.Getenv("PATH"))
	if path[0] != filepath.Join(home, "tools") || !slices.Contains(path, "/only/javelin") || os.Getenv("JAVA_HOME") != "/some/jdk" {
		t.Errorf("PATH %v, JAVA_HOME %s", path, os.Getenv("JAVA_HOME"))
	}

	// A stuck profile must not hang Start, and leaves what was known.
	if err := os.WriteFile(filepath.Join(home, ".zshrc"), []byte("sleep 30\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	profileLimit = 300 * time.Millisecond
	began := time.Now()
	env, err = refreshEnv()
	if err == nil || !strings.Contains(err.Error(), "took longer") || time.Since(began) > 5*time.Second {
		t.Errorf("after %s: %v", time.Since(began), err)
	}
	if !slices.Contains(env, "PATH="+os.Getenv("PATH")) {
		t.Error("lost the last known PATH")
	}

	// Started from a terminal, its environment is used as it is.
	launchEnv = nil
	if _, err := refreshEnv(); err != nil {
		t.Error(err)
	}
}

// Commands that exist only inside the user's shell, as SDKMAN's sdk does.
func TestCommandsUseTheUsersShell(t *testing.T) {
	const rc = "alias hello='echo hi from an alias'\nsdk() { export JAVA_HOME=\"/jdks/$3\"; }\n"
	for _, c := range []struct{ shell, rc string }{{"zsh", ".zshrc"}, {"zsh", ".zprofile"}, {"bash", ".bashrc"}, {"bash", ".bash_profile"}} {
		t.Run(c.shell+c.rc, func(t *testing.T) {
			profileHome(t, c.shell, c.rc, rc)
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "gradlew"), []byte("#!/bin/sh\necho \"java=$JAVA_HOME args=$*\"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			run := func(line string) appRig {
				r := appRig{t, &wbApps{byID: map[string]*wbApp{}}, wbItem{ID: "p", Kind: "dir", Path: dir, Run: &wbRun{Command: line}}}
				if err := r.apps.start(r.it); err != nil {
					t.Fatal(err)
				}
				return r
			}

			r := run("sdk use java 17.0.12-oracle && ./gradlew bootRun --args='--spring.profiles.active=dev'\nhello")
			r.wait("stopped")
			_, _, _, log := r.get()
			for _, want := range []string{"java=/jdks/17.0.12-oracle args=bootRun --args=--spring.profiles.active=dev", "hi from an alias"} {
				if !strings.Contains(log, want) {
					t.Errorf("no %q in:\n%s", want, log)
				}
			}
			if strings.Contains(log, "welcome") {
				t.Errorf("the startup files' output is in the log:\n%s", log)
			}

			r = run("no-such-tool")
			r.wait("failed")
			if _, msg, _, _ := r.get(); !strings.Contains(msg, "no-such-tool") {
				t.Errorf("failed with %q", msg)
			}

			// Stop ends the whole line, not only the program it is at.
			r = run("sleep 20; touch went-on")
			time.Sleep(700 * time.Millisecond)
			if err := r.apps.stop("p"); err != nil {
				t.Fatal(err)
			}
			time.Sleep(200 * time.Millisecond)
			if _, err := os.Stat(filepath.Join(dir, "went-on")); err == nil {
				t.Error("the rest of the line ran after Stop")
			}

			// What a command leaves in the background outlives its shell.
			r = run("(sleep 2; echo background is alive) &")
			time.Sleep(1500 * time.Millisecond)
			if s, msg, _, _ := r.get(); s != "starting" && s != "running" {
				t.Errorf("%s: %s", s, msg)
			}
			r.wait("stopped")
			if _, _, _, log := r.get(); !strings.Contains(log, "background is alive") {
				t.Errorf("the background job was ended:\n%s", log)
			}
		})
	}
}
