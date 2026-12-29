package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestGitProgress(t *testing.T) {
	for line, want := range map[string]string{
		"Receiving objects:  45% (17800/39572), 56.20 MiB | 4.10 MiB/s": "Downloading x: 45%, 56.20 MiB at 4.10 MiB/s",
		"Receiving objects:   3% (2/39)":                                "Downloading x: 3%",
		"Receiving objects: 100% (39/39), 1.10 KiB | 1.10 MiB/s, done.": "Downloading x: 100%, 1.10 KiB at 1.10 MiB/s",
		"Resolving deltas:  12% (1/8)":                                  "Unpacking the download: 12%",
		"Updating files:   7% (3/40)":                                   "Writing files: 7%",
		"remote: Compressing objects:  50% (1/2)":                       "Waiting for the server to prepare the download",
		"fatal: repository not found":                                   "",
		"Cloning into 'x'...":                                           "",
	} {
		if got := gitProgress("Downloading x", line); got != want {
			t.Errorf("%q: got %q, want %q", line, got, want)
		}
	}
	if got := countOf(39572, "file") + countOf(1, "file") + countOf(1234567, "file"); got != "39,572 files1 file1,234,567 files" {
		t.Error(got)
	}
}

func TestRunGitKeepsErrorsAndStops(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell")
	}
	var seen []string
	out, err := runGit(context.Background(), exec.Command("sh", "-c", `printf 'Receiving objects:  10%% (1/10)\rReceiving objects:  20%% (2/10)\r\nfatal: no\n' >&2; exit 3`), "D", func(s string) { seen = append(seen, s) })
	if err == nil || strings.TrimSpace(string(out)) != "fatal: no" || strings.Join(seen, "|") != "D: 10%|D: 20%" {
		t.Fatalf("out %q err %v seen %v", out, err, seen)
	}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	start := time.Now()
	if _, err := runGit(ctx, exec.Command("sleep", "30"), "", nil); err != context.Canceled || time.Since(start) > 5*time.Second {
		t.Fatalf("err %v after %v", err, time.Since(start))
	}
}

// The whole way from no clone to a checked-out PR, with github.com standing
// for a repository on this disk.
func TestCloneAndCheckOutPR(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	newTestStore(t)
	src := gitRepoWithRemotes(t, nil)
	git := func(dir string, args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	os.WriteFile(filepath.Join(src, "A.java"), []byte("class A {}\n"), 0o644)
	git(src, "add", ".")
	git(src, "commit", "-qm", "one")
	git(src, "config", "uploadpack.allowFilter", "true")
	git(src, "config", "uploadpack.allowAnySHA1InWant", "true")
	git(src, "checkout", "-q", "-b", "change")
	os.WriteFile(filepath.Join(src, "B.java"), []byte("class B {}\n"), 0o644)
	git(src, "add", ".")
	git(src, "commit", "-qm", "two")
	git(src, "update-ref", "refs/pull/7/head", "HEAD")
	git(src, "checkout", "-q", "-")
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	os.WriteFile(cfg, []byte("[url \"file://"+filepath.ToSlash(src)+"\"]\n\tinsteadOf = https://github.com/acme/widget.git\n"), 0o644)
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)

	wb := newWorkbench("/", t.TempDir(), "unused", nil)
	defer wb.Close()
	it := wbPRItem(PRTarget{Provider: "github", Owner: "acme", Repo: "widget", Number: 7, URL: "https://github.com/acme/widget/pull/7"})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	clone, err := wb.makeClone(&wbChild{ctx: ctx, cancel: cancel}, it)
	if err != nil {
		t.Fatal(err)
	}
	git(clone, "fetch", "-q", "origin", "+refs/pull/7/head:"+prHeadRef(7))
	dir := filepath.Join(t.TempDir(), "wt")
	var seen []string
	if out, err := addPRWorktree(ctx, gitAuth{}, clone, "origin", dir, prHeadRef(7), func(s string) { seen = append(seen, s) }); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "B.java")); string(b) != "class B {}\n" {
		t.Errorf("B.java is %q", b)
	}
	if s := git(dir, "status", "--porcelain"); s != "" {
		t.Errorf("not clean: %s", s)
	}
	if !strings.HasPrefix(strings.Join(seen, "|"), "Downloading 2 files") {
		t.Errorf("progress: %v", seen)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(clone), ".*")); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
}
