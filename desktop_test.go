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
