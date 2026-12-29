package main

import (
	"bytes"
	"context"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// gitProgressRE matches the lines git redraws while it works, such as
// "Receiving objects:  45% (17800/39572), 56.20 MiB | 4.10 MiB/s".
var gitProgressRE = regexp.MustCompile(`^(?:remote: )?([A-Z][a-z]+(?: [a-z]+)*):\s+(\d+%) \(\d+/\d+\)(?:, ([\d.]+ [KMG]?i?B)(?:ytes)?(?: \| ([\d.]+ [KMG]?i?B)(?:ytes)?/s)?)?`)

// gitProgress puts a git progress line in plain words, for work described by
// what. Lines that are not progress give "".
func gitProgress(what, line string) string {
	m := gitProgressRE.FindStringSubmatch(line)
	if m == nil {
		return ""
	}
	switch m[1] {
	case "Receiving objects":
		s := what + ": " + m[2]
		if m[3] != "" {
			s += ", " + m[3]
		}
		if m[4] != "" {
			s += " at " + m[4] + "/s"
		}
		return s
	case "Resolving deltas":
		return "Unpacking the download: " + m[2]
	case "Updating files":
		return "Writing files: " + m[2]
	case "Counting objects", "Compressing objects":
		return "Waiting for the server to prepare the download"
	}
	return ""
}

// runGit runs cmd until it ends or ctx does, and returns what it printed
// without the progress lines. Each of those goes to onProgress, described by
// what.
func runGit(ctx context.Context, cmd *exec.Cmd, what string, onProgress func(string)) ([]byte, error) {
	var kept bytes.Buffer
	last := ""
	out := &gitLines{fn: func(line string) {
		if s := gitProgress(what, line); s != "" {
			if onProgress != nil && s != last {
				last = s
				onProgress(s)
			}
			return
		}
		kept.WriteString(line + "\n")
	}}
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = wbStopGrace // a helper git started may hold the output open
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var err error
	select {
	case err = <-done:
	case <-ctx.Done():
		// Asked first, so that git removes its own unfinished files.
		if cmd.Process.Signal(syscall.SIGTERM) != nil {
			cmd.Process.Kill()
		}
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			cmd.Process.Kill()
			<-done
		}
		err = ctx.Err()
	}
	out.flush()
	return kept.Bytes(), err
}

// gitLines calls fn for every line, counting \r as the end of one: git ends
// each redraw of a progress line with it. os/exec never writes concurrently
// when stdout and stderr are the same writer.
type gitLines struct {
	buf []byte
	fn  func(string)
}

func (g *gitLines) Write(p []byte) (int, error) {
	g.buf = append(g.buf, p...)
	for {
		i := bytes.IndexAny(g.buf, "\r\n")
		if i < 0 {
			return len(p), nil
		}
		if i > 0 {
			g.fn(string(g.buf[:i]))
		}
		g.buf = g.buf[i+1:]
	}
}

func (g *gitLines) flush() {
	if len(g.buf) > 0 {
		g.fn(string(g.buf))
		g.buf = nil
	}
}

// gitLocalThenTokenProgress is gitLocalThenToken for work long enough to show
// progress and to be cancelled. stdin, if any, is sent on both attempts.
func gitLocalThenTokenProgress(ctx context.Context, auth gitAuth, stdin, what string, onProgress func(string), args ...string) ([]byte, error) {
	run := func(a gitAuth) ([]byte, error) {
		cmd := gitAuthCmd(a, args...)
		if stdin != "" {
			cmd.Stdin = strings.NewReader(stdin)
		}
		return runGit(ctx, cmd, what, onProgress)
	}
	out, err := run(gitAuth{})
	if err != nil && auth.Header != "" && ctx.Err() == nil {
		out, err = run(auth)
	}
	return out, err
}

// fetchMissingFiles downloads, in one go, the file contents that a partial
// clone lacks for ref. Checking out would do the same, but without saying how
// far it is. An error is not fatal for that reason: the checkout tries again.
func fetchMissingFiles(ctx context.Context, auth gitAuth, repo, remote, ref string, onProgress func(string)) {
	if v, _ := exec.Command("git", "-C", repo, "config", "--bool", "remote."+remote+".promisor").Output(); strings.TrimSpace(string(v)) != "true" {
		return
	}
	list, err := exec.CommandContext(ctx, "git", "-C", repo, "rev-list", "--objects", "--no-walk", "--missing=print", ref).Output()
	if err != nil {
		return
	}
	var missing strings.Builder
	n := 0
	for line := range strings.Lines(string(list)) {
		if oid, ok := strings.CutPrefix(line, "?"); ok {
			missing.WriteString(oid)
			n++
		}
	}
	if n == 0 {
		return
	}
	what := "Downloading " + countOf(n, "file")
	if onProgress != nil {
		onProgress(what)
	}
	// The options git itself uses to fetch missing objects.
	gitLocalThenTokenProgress(ctx, auth, missing.String(), what, onProgress, "-C", repo, "-c", "fetch.negotiationAlgorithm=noop",
		"fetch", "--progress", "--no-tags", "--no-write-fetch-head", "--recurse-submodules=no", "--filter=blob:none", "--stdin", remote)
}

// countOf writes 39572, "file" as "39,572 files".
func countOf(n int, noun string) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	if n != 1 {
		noun += "s"
	}
	return s + " " + noun
}
