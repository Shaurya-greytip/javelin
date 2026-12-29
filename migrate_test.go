package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCarryOverPx0(t *testing.T) {
	home := t.TempDir()
	from, to := filepath.Join(home, ".px0"), filepath.Join(home, ".javelin")
	carryOver(from, to)
	if _, err := os.Stat(to); err == nil {
		t.Fatal("created a folder with nothing to carry over")
	}
	put := func(p, s string) {
		p = filepath.Join(from, p)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put("settings.json", "{}")
	put("themes/mine.css", "x")
	put("java/lombok.jar", "jar")
	put("java/workspaces/a/index", "old")
	put("workbench.lock", "{}")
	put("repos/o/r/file", "code")
	put("workbench.json", `{"clones":{"o/r":"`+string(jsonText(filepath.Join(from, "repos", "o", "r")))+`"}}`)
	os.MkdirAll(filepath.Join(to, "cache"), 0o755) // a stray folder must not stop it
	carryOver(from, to)
	for p, want := range map[string]bool{"settings.json": true, "themes/mine.css": true, "java/lombok.jar": true,
		"repos/o/r/file": true, "java/workspaces": false, "workbench.lock": false} {
		if _, err := os.Stat(filepath.Join(to, p)); (err == nil) != want {
			t.Errorf("%s: present = %v", p, err == nil)
		}
	}
	f := (&wbStore{path: filepath.Join(to, "workbench.json")}).Load()
	if got := f.Clones["o/r"]; got != filepath.Join(to, "repos", "o", "r") {
		t.Errorf("clone is remembered at %q", got)
	}
	if _, err := os.Stat(filepath.Join(from, "settings.json")); err != nil {
		t.Error("the old settings are gone")
	}
	os.WriteFile(filepath.Join(to, "settings.json"), []byte("new"), 0o600)
	carryOver(from, to)
	if b, _ := os.ReadFile(filepath.Join(to, "settings.json")); string(b) != "new" {
		t.Error("ran twice")
	}
	if left, _ := filepath.Glob(filepath.Join(home, ".javelin-new-*")); len(left) > 0 {
		t.Error("left behind", left)
	}
}
