package main

import (
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"px0/internal/settings"
)

func fakeProgram(t *testing.T, path, script string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestBundledClaudePicksNewest(t *testing.T) {
	root := t.TempDir()
	if got := bundledClaude(root); got != "" {
		t.Fatalf("empty folder gave %q", got)
	}
	old := filepath.Join(root, "2.0.0", "claude.app", "Contents", "MacOS", "claude")
	cur := filepath.Join(root, "2.1.0", "abc", "claude.app", "Contents", "MacOS", "claude")
	fakeProgram(t, old, "")
	fakeProgram(t, cur, "")
	os.Chtimes(old, time.Now(), time.Now().Add(-time.Hour))
	if runtime.GOOS != "windows" && bundledClaude(root) != filepath.Dir(cur) {
		t.Fatalf("got %q", bundledClaude(root))
	}
}

func TestGrokRunsHeadless(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script")
	}
	bin := t.TempDir()
	fakeProgram(t, filepath.Join(bin, "grok"), "")
	t.Setenv("PATH", bin)
	name, args, model, err := resolveAgentSpec("grok", "m1")
	if err != nil || name != "grok" || model != "m1" {
		t.Fatal(name, model, err)
	}
	if got := strings.Join(args[1:], " "); got != "--always-approve --model m1 -p {prompt}" {
		t.Fatal(got)
	}
}

func TestAgentSetupRows(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell scripts")
	}
	bin := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	fakeProgram(t, filepath.Join(bin, "claude"), "exit 1")
	fakeProgram(t, filepath.Join(bin, "agy"), `[ "$*" = "login --status" ]`)
	fakeProgram(t, filepath.Join(bin, "grok"), "")
	rows := map[string]agentSetupRow{}
	for _, r := range agentSetupRows(t.Context()) {
		rows[r.Name] = r
	}
	if r := rows["claude"]; r.SignedIn == nil || *r.SignedIn {
		t.Error("claude should be signed out", r)
	}
	if r := rows["agy"]; r.SignedIn == nil || !*r.SignedIn {
		t.Error("agy should be signed in", r)
	}
	if r := rows["grok"]; !r.Installed || r.SignedIn != nil {
		t.Error("grok cannot tell whether it is signed in", r)
	}
}

func TestAgentSetupScript(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil || runtime.GOOS == "windows" {
		t.Skip("no bash")
	}
	run := func(s string) string {
		cmd := exec.Command(bash)
		cmd.Stdin = strings.NewReader(s)
		cmd.Env = append(os.Environ(), "HOME="+t.TempDir(), "TERM=dumb")
		out, _ := cmd.CombinedOutput()
		return string(out)
	}
	bin := filepath.Join(t.TempDir(), "it's here", "claude")
	fakeProgram(t, bin, `echo "ran $*"`)
	p := *findAgentProduct("claude")
	if out := run(agentSetupScript(&p, bin)); !strings.Contains(out, "ran auth login") || !strings.Contains(out, "Done.") {
		t.Error(out)
	}
	p.install = "false | cat"
	if out := run(agentSetupScript(&p, "")); !strings.Contains(out, "installation failed") || strings.Contains(out, "Done.") {
		t.Error(out)
	}
}

func TestFromThisComputer(t *testing.T) {
	for _, c := range []struct {
		addr, via string
		want      bool
	}{{"127.0.0.1:5", "", true}, {"[::1]:5", "127.0.0.1", true}, {"127.0.0.1:5", "192.168.1.9", false}, {"192.168.1.9:5", "", false}, {"192.168.1.9:5", "127.0.0.1", false}} {
		r := httptest.NewRequest("POST", "/", nil)
		r.RemoteAddr = c.addr
		if c.via != "" {
			r.Header.Set("X-Forwarded-For", c.via)
		}
		if fromThisComputer(r) != c.want {
			t.Errorf("%+v", c)
		}
	}
}

func TestParseGrokModels(t *testing.T) {
	want := []string{"grok-4.7", "muse-ember-1.1"}
	for _, s := range []string{
		"grok-4.7\nmuse-ember-1.1\n",
		"You are signed in as me@example.com.\n\nDefault model: grok-4.7\n\nAvailable models:\n  * grok-4.7 (default)\n  - muse-ember-1.1\n",
		"\x1b[1mModels\x1b[0m\ngrok-4.7 - The newest\nmuse-ember-1.1 - Fast\nTip: use --model to choose one\n",
		"ID              NAME\ngrok-4.7        Grok 4.7\nmuse-ember-1.1  Muse Ember 1.1\n",
	} {
		if got := parseGrokModels(s); !slices.Equal(got, want) {
			t.Errorf("%q gave %q", s, got)
		}
	}
	if got := parseGrokModels("Error: not signed in. Run grok login.\n"); got != nil {
		t.Errorf("an error gave %q", got)
	}
}

func TestChooseGrokModel(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script")
	}
	bin := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	fakeProgram(t, filepath.Join(bin, "grok"), `[ "$1" = models ] && printf 'Available models:\n  * grok-4.7 (default)\n  * muse-ember-1.1\n'`)
	t.Cleanup(func() { grokModelsList = nil })
	grokModelsList = nil
	m := &agentManager{models: map[string]string{}}
	if err := m.Select("grok"); err != nil {
		t.Fatal(err)
	}
	for _, h := range m.Detect() {
		if h.Name == "grok" && (len(h.Models) != 2 || h.Model != "") {
			t.Fatalf("%+v", h)
		}
	}
	if err := m.Select("grok", "muse-ember-1.1"); err != nil || settings.Read().Models["grok"] != "muse-ember-1.1" {
		t.Fatal(err, settings.Read())
	}
	if _, args, _ := m.current(); !strings.Contains(strings.Join(args, " "), "--model muse-ember-1.1") {
		t.Fatal(args)
	}
	s := agentServer(t, t.TempDir(), "grok")
	s.agent = m
	if code, j := agentPost(t, s, "/api/agent/select?name=grok"); code != 200 || j["model"] != "muse-ember-1.1" {
		t.Fatal("choosing the agent again lost its model", j)
	}
	if code, j := agentPost(t, s, "/api/agent/select?name=grok&defaultModel=1"); code != 200 || j["model"] != "" || settings.Read().Models["grok"] != "" {
		t.Fatal(j, settings.Read())
	}
	if _, args, _ := m.current(); strings.Contains(strings.Join(args, " "), "--model") {
		t.Fatal("still has a model", args)
	}
}
