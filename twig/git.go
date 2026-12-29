package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Repo is one opened working tree. Everything goes through the user's own git.
type Repo struct {
	Root   string
	GitDir string

	mu      sync.Mutex // serialises operations that change the repository
	undo    []undoEntry
	undoID  int        // changes whenever there is something new to undo
	pending *undoEntry // a merge/rebase that paused on conflicts

	logMu sync.Mutex
	log   []logEntry
}

type logEntry struct {
	Time int64  `json:"time"`
	Cmd  string `json:"cmd"`
	Ms   int64  `json:"ms"`
	OK   bool   `json:"ok"`
	Out  string `json:"out"`
}

// GitError keeps what git said, so the UI can show it under a plain explanation.
type GitError struct {
	Args   []string
	Output string
	Code   int
}

func (e *GitError) Error() string {
	if s := strings.TrimSpace(e.Output); s != "" {
		return s
	}
	return fmt.Sprintf("git %s failed (exit %d)", strings.Join(e.Args, " "), e.Code)
}

func gitEnv(readOnly bool) []string {
	env := append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0",
		"GIT_EDITOR=true", // never open an editor behind the UI
		"GIT_LITERAL_PATHSPECS=1",
		"GIT_PAGER=cat",
		"LANGUAGE=en", "LC_MESSAGES=C",
	)
	if readOnly {
		env = append(env, "GIT_OPTIONAL_LOCKS=0")
	}
	return env
}

var baseArgs = []string{"-c", "core.quotepath=false", "-c", "log.showSignature=false", "-c", "color.ui=false"}

func execGit(ctx context.Context, dir string, env []string, stdin []byte, args ...string) (stdout, stderr []byte, err error) {
	c := exec.CommandContext(ctx, "git", append(append([]string{}, baseArgs...), args...)...)
	c.Dir = dir
	c.Env = env
	if stdin != nil {
		c.Stdin = bytes.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	isolate(c)
	c.WaitDelay = 2 * time.Second
	err = c.Run()
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, nil, errors.New("Git is not installed, or not on your PATH.")
		}
		if ctx.Err() == context.DeadlineExceeded {
			return out.Bytes(), errb.Bytes(), &GitError{args, "Git took too long and was stopped.\n" + errb.String(), -1}
		}
		code := -1
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		}
		msg := strings.TrimSpace(errb.String() + "\n" + tail(out.Bytes(), 4000))
		err = &GitError{args, msg, code}
	}
	return out.Bytes(), errb.Bytes(), err
}

func tail(b []byte, n int) string {
	if len(b) > n {
		b = b[len(b)-n:]
	}
	return string(b)
}

// read runs a query. It never takes optional locks, so polling cannot get in
// the way of a git command running in the user's terminal.
func (r *Repo) read(args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	out, _, err := execGit(ctx, r.Root, gitEnv(true), nil, args...)
	return out, err
}

func (r *Repo) readStr(args ...string) string {
	out, err := r.read(args...)
	if err != nil {
		return ""
	}
	return strings.TrimRight(string(out), "\r\n")
}

// write runs a command that changes something and records it in the activity log.
func (r *Repo) write(args ...string) (string, error) { return r.writeIn(nil, nil, args...) }

func (r *Repo) writeIn(stdin []byte, extraEnv []string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	if args[0] == "stash" {
		// stash cleans up untracked files with a ":/" pathspec of its own, which
		// literal mode silently turns into "match nothing".
		extraEnv = append(extraEnv, "GIT_LITERAL_PATHSPECS=0")
	}
	t := time.Now()
	out, errb, err := execGit(ctx, r.Root, append(gitEnv(false), extraEnv...), stdin, args...)
	text := strings.TrimSpace(string(errb) + "\n" + tail(out, 4000))
	r.logMu.Lock()
	r.log = append(r.log, logEntry{t.Unix(), "git " + shellJoin(args), time.Since(t).Milliseconds(), err == nil, tail([]byte(text), 2000)})
	if len(r.log) > 200 {
		r.log = r.log[len(r.log)-200:]
	}
	r.logMu.Unlock()
	return text, err
}

func shellJoin(args []string) string {
	q := make([]string, len(args))
	for i, a := range args {
		if a == "" || strings.ContainsAny(a, " \t\n'\"$&|;<>*?(){}[]~`\\!#") {
			a = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
		q[i] = a
	}
	return strings.Join(q, " ")
}

func openRepo(path string) (*Repo, error) {
	if st, err := os.Stat(path); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("The folder %s does not exist.", path)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, _, err := execGit(ctx, path, gitEnv(true), nil, "rev-parse", "--show-toplevel", "--absolute-git-dir")
	if err != nil {
		return nil, err
	}
	l := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(l) != 2 {
		return nil, errors.New("Could not read this repository.")
	}
	return &Repo{Root: filepath.FromSlash(strings.TrimSpace(l[0])), GitDir: filepath.FromSlash(strings.TrimSpace(l[1]))}, nil
}

func (r *Repo) hasFile(name string) bool {
	_, err := os.Stat(filepath.Join(r.GitDir, name))
	return err == nil
}

func (r *Repo) gitFile(name string) string {
	b, err := os.ReadFile(filepath.Join(r.GitDir, name))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// inside maps a repository path to disk and refuses anything that leaves the
// working tree, including through a symlinked folder.
func (r *Repo) inside(p string) (string, error) {
	if !filepath.IsLocal(filepath.FromSlash(p)) {
		return "", errors.New("That path is outside the repository.")
	}
	full := filepath.Join(r.Root, filepath.FromSlash(p))
	root, err := filepath.EvalSymlinks(r.Root)
	if err != nil {
		return "", err
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(full))
	if err != nil {
		return "", err
	}
	if rel, err := filepath.Rel(root, dir); err != nil || !filepath.IsLocal(rel) {
		return "", errors.New("That path is outside the repository.")
	}
	return full, nil
}

// checkRef stops a name from being read as a command-line option.
func checkRef(refs ...string) error {
	for _, s := range refs {
		if s == "" {
			return errors.New("Choose a branch or commit first.")
		}
		if s[0] == '-' || strings.ContainsAny(s, "\x00\n\r") {
			return fmt.Errorf("%q is not a valid name.", s)
		}
	}
	return nil
}
