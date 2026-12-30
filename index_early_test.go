package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestIndexListEarly(t *testing.T) {
	root := t.TempDir()
	write := func(p, s string) {
		t.Helper()
		p = filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".gitignore", "target/\n")
	write("src/.gitignore", "*.gen\n")
	write("src/main/A.java", "")
	write("src/main/B.gen", "")
	write("src/target/x/y.class", "")
	outside := t.TempDir()
	link := os.Symlink(outside, filepath.Join(root, "link")) == nil

	early, built := NewIndex(root), NewIndex(root)
	built.Build()
	for _, dir := range []string{"src", "src/main", "src/target", "src/target/x"} {
		want, ok := built.Children(dir)
		got, ok2 := early.ListEarly(dir)
		if !ok || !ok2 || fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s: got %v %v, want %v %v", dir, got, ok2, want, ok)
		}
	}
	bad := []string{"", "..", "src/../..", "nope", "src//main", "src/main/A.java", ".git"}
	if link {
		bad = append(bad, "link")
	}
	for _, dir := range bad {
		if kids, ok := early.ListEarly(dir); ok {
			t.Errorf("%q was listed: %v", dir, kids)
		}
	}
}

func TestWorkbenchKeepsTabsOpenInOtherWindows(t *testing.T) {
	c := &wbChild{lastActive: time.Now().Add(-time.Hour)}
	wb := &workbench{children: map[string]*wbChild{"a": c}}
	wb.keepOpen("w1", []string{"a", "unknown"})
	if time.Since(c.lastActive) > time.Minute {
		t.Error("a workspace in a tab counts as idle")
	}
	if c.openElsewhere("w1") {
		t.Error("its own window kept it")
	}
	if !c.openElsewhere("w2") {
		t.Error("another window's tab was not seen")
	}
	c.openIn["w1"] = time.Now().Add(-time.Minute)
	if c.openElsewhere("w2") {
		t.Error("a closed window still counts")
	}
}
