package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	d, _ := os.MkdirTemp("", "twig-test")
	os.Setenv("TWIG_CONFIG", d)
	os.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(d, "gitconfig"))
	os.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	os.WriteFile(filepath.Join(d, "gitconfig"), []byte("[user]\nname=T\nemail=t@example.com\n[init]\ndefaultBranch=main\n"), 0o600)
	code := m.Run()
	os.RemoveAll(d)
	os.Exit(code)
}

type tr struct {
	*testing.T
	s    *Server
	root string
}

func newRepo(t *testing.T) *tr {
	t.Parallel()
	d, _ := filepath.EvalSymlinks(t.TempDir())
	x := &tr{t, &Server{repos: map[string]*Repo{}}, d}
	x.git("init", "-q")
	return x
}

func (x *tr) git(a ...string) string {
	x.Helper()
	c := exec.Command("git", a...)
	c.Dir = x.root
	b, err := c.CombinedOutput()
	if err != nil {
		x.Fatalf("git %v: %v\n%s", a, err, b)
	}
	return strings.TrimSpace(string(b))
}

func (x *tr) put(p, s string) {
	x.Helper()
	f := filepath.Join(x.root, p)
	os.MkdirAll(filepath.Dir(f), 0o755)
	if err := os.WriteFile(f, []byte(s), 0o644); err != nil {
		x.Fatal(err)
	}
}

func (x *tr) get(p string) string {
	b, _ := os.ReadFile(filepath.Join(x.root, p))
	return string(b)
}

func (x *tr) save(p, s, msg string) string {
	x.Helper()
	x.put(p, s)
	x.git("add", "-A")
	x.git("commit", "-qm", msg)
	return x.git("rev-parse", "HEAD")
}

func (x *tr) try(op string, q Req) (any, error) { q.Repo = x.root; return x.s.call(op, q) }

func (x *tr) do(op string, q Req) any {
	x.Helper()
	v, err := x.try(op, q)
	if err != nil {
		x.Fatalf("%s: %v", op, err)
	}
	return v
}

func (x *tr) state() *State { x.Helper(); return x.do("state", Req{}).(*State) }

func (x *tr) eq(got, want any) {
	x.Helper()
	if got != want {
		x.Fatalf("got %q, want %q", got, want)
	}
}

func TestEmptyRepoToFirstCommitAndUndo(t *testing.T) {
	x := newRepo(t)
	if s := x.state(); s.Head != "" || s.Branch != "main" {
		t.Fatalf("%+v", s)
	}
	x.eq(len(x.do("log", Req{}).([]Commit)), 0)
	x.put("a b/ü.txt", "hi\n")
	x.eq(x.state().Unstaged[0].Path, "a b/ü.txt")
	x.do("stage", Req{Paths: []string{"a b/ü.txt"}})
	x.do("unstage", Req{All: true})
	x.eq(len(x.state().Staged), 0)
	x.do("stage", Req{All: true})
	x.do("commit", Req{Message: "first\n\nbody # kept"})
	x.eq(x.state().Undo, "Commit")
	d := x.do("detail", Req{Ref: "HEAD"}).(*Detail)
	x.eq(d.Body, "body # kept")
	x.eq(d.Files[0].Add, 1)
	x.do("undo", Req{})
	if s := x.state(); s.Head != "" || len(s.Staged) != 1 {
		t.Fatalf("%+v", s)
	}
}

func TestHunks(t *testing.T) {
	x := newRepo(t)
	base := strings.Repeat("l\n", 30)
	x.save("f", "a\n"+base+"z\n", "one")
	x.put("f", "A\n"+base+"Z\n")
	diff := func(k string) []string {
		ids := []string{}
		raw, err := (&Repo{Root: x.root}).rawDiff(Req{Kind: k, Path: "f"})
		if err != nil {
			t.Fatal(err)
		}
		_, hs := splitHunks(raw)
		for _, h := range hs {
			ids = append(ids, hunkID(h))
		}
		return ids
	}
	ids := diff("unstaged")
	x.eq(len(ids), 2)
	x.do("hunk", Req{Path: "f", Kind: "unstaged", Mode: "stage", Hunk: ids[0]})
	x.eq(x.git("show", ":f"), "A\n"+base+"z")
	x.do("hunk", Req{Path: "f", Kind: "unstaged", Mode: "discard", Hunk: diff("unstaged")[0]})
	x.eq(x.get("f"), "A\n"+base+"z\n")
	x.do("hunk", Req{Path: "f", Kind: "staged", Mode: "unstage", Hunk: diff("staged")[0]})
	x.eq(len(diff("staged")), 0)
	if _, err := x.try("hunk", Req{Path: "f", Kind: "unstaged", Mode: "stage", Hunk: "stale"}); err == nil {
		t.Fatal("a stale hunk must be refused")
	}
}

func TestDiscardOnlyTouchesChosenFiles(t *testing.T) {
	x := newRepo(t)
	x.save("a", "1\n", "one")
	x.save("*", "1\n", "star")
	x.put("a", "2\n")
	x.put("*", "2\n")
	x.put("new", "n")
	x.put("keep", "k")
	x.do("discard", Req{Paths: []string{"*"}, Untracked: []string{"new"}})
	x.eq(x.get("a"), "2\n") // "*" is a file name here, never a wildcard
	x.eq(x.get("*"), "1\n")
	x.eq(x.get("new"), "")
	x.eq(x.get("keep"), "k")
}

func (x *tr) diverge() {
	x.Helper()
	x.save("f", "base\n", "base")
	x.git("checkout", "-qb", "feature")
	x.save("f", "theirs\n", "theirs")
	x.git("checkout", "-q", "main")
	x.save("f", "ours\n", "ours")
}

func TestMergeConflictResolveContinueUndo(t *testing.T) {
	x := newRepo(t)
	x.diverge()
	before := x.git("rev-parse", "HEAD")
	p := x.do("preview", Req{Kind: "merge", Ref: "feature"}).(*Preview)
	if !p.Known || len(p.Conflicts) != 1 || p.Conflicts[0] != "f" || p.Commits != 1 || p.FF {
		t.Fatalf("%+v", p)
	}
	if !x.do("merge", Req{Ref: "feature"}).(Result).Conflict {
		t.Fatal("expected a conflict")
	}
	s := x.state()
	x.eq(s.Op.Kind, "merge")
	x.eq(s.Op.Theirs, "feature")
	x.eq(s.Conflicts[0].Kind, "UU")
	if _, err := x.try("op", Req{Mode: "continue"}); err == nil {
		t.Fatal("must not continue with conflicts")
	}
	if _, err := x.try("resolve", Req{Path: "../f", Mode: "content"}); err == nil {
		t.Fatal("must stay inside the repository")
	}
	x.do("resolve", Req{Path: "f", Mode: "content", Message: "both\n"})
	x.do("op", Req{Mode: "continue"})
	s = x.state()
	x.eq(s.Op == nil, true)
	x.eq(s.Undo, "Merge feature")
	x.do("undo", Req{})
	x.eq(x.git("rev-parse", "HEAD"), before)
	x.eq(x.get("f"), "ours\n")
}

func TestMergeFinishedWithCommitButtonUndoesWhole(t *testing.T) {
	x := newRepo(t)
	x.diverge()
	before := x.git("rev-parse", "HEAD")
	x.do("merge", Req{Ref: "feature"})
	x.do("resolve", Req{Path: "f", Mode: "theirs"})
	x.eq(x.get("f"), "theirs\n")
	x.do("commit", Req{Message: "merged"})
	x.do("undo", Req{})
	x.eq(x.git("rev-parse", "HEAD"), before)
}

func TestMergeAbortAndDeletedSide(t *testing.T) {
	x := newRepo(t)
	x.save("f", "base\n", "base")
	x.git("checkout", "-qb", "feature")
	x.git("rm", "-q", "f")
	x.git("commit", "-qm", "del")
	x.git("checkout", "-q", "main")
	x.save("f", "ours\n", "ours")
	x.do("merge", Req{Ref: "feature"})
	x.do("op", Req{Mode: "abort"})
	x.eq(x.get("f"), "ours\n")
	x.eq(x.state().Undo, "")
	x.do("merge", Req{Ref: "feature"})
	x.eq(x.state().Conflicts[0].Kind, "UD")
	x.do("resolve", Req{Path: "f", Mode: "theirs"})
	x.eq(x.get("f"), "")
	x.do("op", Req{Mode: "continue"})
}

func TestMergeModes(t *testing.T) {
	x := newRepo(t)
	x.save("a", "1", "one")
	x.git("checkout", "-qb", "feature")
	x.save("b", "1", "two")
	x.save("c", "1", "three")
	x.git("checkout", "-q", "main")
	x.do("merge", Req{Ref: "feature", Mode: "squash", Message: "squashed"})
	x.eq(x.git("log", "--format=%s", "-n1"), "squashed")
	x.eq(x.git("rev-list", "--count", "HEAD"), "2")
	x.do("undo", Req{})
	x.do("merge", Req{Ref: "feature", Mode: "no-ff"})
	x.eq(x.git("rev-list", "--count", "--merges", "HEAD"), "1")
	x.do("undo", Req{})
	x.do("merge", Req{Ref: "feature"})
	x.eq(x.git("rev-parse", "HEAD"), x.git("rev-parse", "feature"))
}

func TestRebaseConflictKeepsLocalChanges(t *testing.T) {
	x := newRepo(t)
	x.save("other", "1\n", "zero")
	x.diverge()
	x.git("checkout", "-q", "feature")
	before := x.git("rev-parse", "HEAD")
	x.put("other", "local\n")
	if !x.do("rebase", Req{Ref: "main", Autostash: true}).(Result).Conflict {
		t.Fatal("expected a conflict")
	}
	op := x.state().Op
	x.eq(op.Kind, "rebase")
	x.eq(op.Ours, "main")
	x.eq(op.Theirs, "feature")
	x.do("resolve", Req{Path: "f", Mode: "content", Message: "x\n"})
	x.do("op", Req{Mode: "continue"})
	x.eq(x.get("other"), "local\n")
	x.eq(x.git("merge-base", "HEAD", "main"), x.git("rev-parse", "main"))
	x.eq(x.state().Branch, "feature")
	x.do("undo", Req{})
	x.eq(x.git("rev-parse", "HEAD"), before)
	x.eq(x.get("other"), "local\n")
}

func TestRebaseResolvedToNothing(t *testing.T) {
	x := newRepo(t)
	x.diverge()
	x.git("checkout", "-q", "feature")
	x.do("rebase", Req{Ref: "main"})
	x.do("resolve", Req{Path: "f", Mode: "ours"})
	x.do("op", Req{Mode: "continue"})
	x.eq(x.state().Op == nil, true)
	x.eq(x.git("rev-parse", "HEAD"), x.git("rev-parse", "main"))
}

func TestInteractiveRebase(t *testing.T) {
	x := newRepo(t)
	base := x.save("a", "1", "a")
	b, c, d, e := x.save("b", "1", "b"), x.save("c", "1", "c"), x.save("d", "1", "d"), x.save("e", "1", "e")
	x.do("rebaseInteractive", Req{Ref: base, Head: e, Steps: []Step{
		{"pick", d, ""}, {"reword", b, "b it's \"new\"\n\n# body"}, {"fixup", c, ""}, {"drop", e, ""}}})
	x.eq(x.git("log", "--format=%s"), "b it's \"new\"\nd\na")
	x.eq(x.get("c"), "1")
	x.eq(x.get("e"), "")
	x.do("undo", Req{})
	x.eq(x.git("rev-parse", "HEAD"), e)
	if _, err := x.try("rebaseInteractive", Req{Ref: base, Head: e, Steps: []Step{{"pick", b, ""}}}); err == nil {
		t.Fatal("a plan that forgets commits must be refused")
	}
	if _, err := x.try("rebaseInteractive", Req{Ref: d, Head: e, Steps: []Step{{"squash", e, ""}}}); err == nil {
		t.Fatal("the first commit cannot be squashed")
	}
	a := base
	x.do("rebaseInteractive", Req{Head: e, Steps: []Step{{"reword", a, "root"}, {"squash", b, ""}, {"pick", c, ""}, {"pick", d, ""}, {"pick", e, ""}}})
	x.eq(x.git("rev-list", "--count", "HEAD"), "4")
}

func TestUndoIDOnlyMovesWhenThereIsSomethingNew(t *testing.T) {
	x := newRepo(t)
	x.diverge()
	x.do("createBranch", Req{Name: "n", Checkout: true})
	id := x.state().UndoID
	x.eq(id, 1)
	x.do("merge", Req{Ref: "feature"})
	x.do("op", Req{Mode: "abort"})
	x.eq(x.state().UndoID, id)
}

func TestBranches(t *testing.T) {
	x := newRepo(t)
	x.save("a", "1", "one")
	x.do("createBranch", Req{Name: "feat/x", Checkout: true})
	x.eq(x.state().Branch, "feat/x")
	x.do("undo", Req{})
	x.eq(x.state().Branch, "main")
	x.eq(len(x.state().Branches), 1)
	for _, bad := range []string{"", "-f", "a b", "x..y", "--force"} {
		if _, err := x.try("createBranch", Req{Name: bad}); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
	x.do("createBranch", Req{Name: "tmp", Checkout: true})
	tip := x.save("b", "1", "two")
	x.do("checkout", Req{Ref: "main"})
	_, err := x.try("deleteBranch", Req{Name: "tmp"})
	if err == nil {
		t.Fatal("unmerged work must need a second yes")
	}
	_, code := explain(err)
	x.eq(code, "unmerged")
	x.do("deleteBranch", Req{Name: "tmp", Force: true})
	x.do("undo", Req{})
	x.eq(x.git("rev-parse", "tmp"), tip)
	x.do("renameBranch", Req{Ref: "tmp", Name: "tmp2"})
	x.put("b", "local")
	_, err = x.try("checkout", Req{Ref: "tmp2"})
	_, code = explain(err)
	x.eq(code, "dirty")
	x.do("checkout", Req{Ref: "tmp2", Stash: true})
	x.eq(len(x.state().Stashes), 1)
	x.do("checkout", Req{Ref: tip, Kind: "commit"})
	x.eq(x.state().Detached, true)
}

func TestResetRevertCherryPick(t *testing.T) {
	x := newRepo(t)
	a := x.save("a", "1", "a")
	b := x.save("b", "1", "b")
	x.do("revert", Req{Ref: b})
	x.eq(x.get("b"), "")
	x.do("reset", Req{Ref: a, Mode: "hard"})
	x.do("cherryPick", Req{Ref: b})
	x.eq(x.get("b"), "1")
	if m := x.do("cherryPick", Req{Ref: b}).(Result).Message; !strings.HasPrefix(m, "Nothing to do") {
		t.Fatal(m)
	}
	x.eq(x.state().Op == nil, true)
	head := x.git("rev-parse", "HEAD")
	x.do("reset", Req{Ref: a, Mode: "mixed"})
	x.eq(x.get("b"), "1")
	x.do("undo", Req{})
	x.eq(x.git("rev-parse", "HEAD"), head)
	x.eq(x.git("status", "--short"), "")
}

func TestStashShowsUntrackedAndConflicts(t *testing.T) {
	x := newRepo(t)
	x.save("a", "1\n", "a")
	x.put("a", "2\n")
	x.put("new", "n\n")
	x.do("stash", Req{Message: "wip"})
	x.eq(x.get("new"), "")
	st := x.state().Stashes[0]
	x.eq(len(x.do("detail", Req{Ref: st.Sha, Stash: true}).(*Detail).Files), 2)
	x.save("a", "3\n", "b")
	if !x.do("stashPop", Req{Ref: st.Sha}).(Result).Conflict {
		t.Fatal("expected a conflict")
	}
	s := x.state()
	x.eq(s.Op.Kind, "conflicts")
	x.eq(len(s.Stashes), 1)
	x.do("op", Req{Mode: "abort"})
	x.eq(x.get("a"), "3\n")
	x.do("stashDrop", Req{Ref: st.Sha})
	x.eq(len(x.state().Stashes), 0)
}

func TestRemotes(t *testing.T) {
	x := newRepo(t)
	bare := filepath.Join(t.TempDir(), "o.git")
	x.git("init", "-q", "--bare", bare)
	x.save("a", "1\n", "a")
	x.do("addRemote", Req{Name: "origin", URL: bare})
	x.do("push", Req{})
	x.eq(x.state().Upstream, "origin/main")
	// a branch that tracks a differently named one must not push onto it
	x.git("checkout", "-qb", "topic", "--track", "origin/main")
	x.save("t", "1", "t")
	x.do("push", Req{})
	x.eq(x.git("rev-parse", "origin/topic"), x.git("rev-parse", "topic"))
	x.do("checkout", Req{Ref: "main"})
	x.eq(x.git("rev-parse", "origin/main"), x.git("rev-parse", "main"))

	d := filepath.Join(t.TempDir(), "c")
	if _, err := x.s.call("clone", Req{URL: bare, Path: filepath.Dir(d), Name: "c"}); err != nil {
		t.Fatal(err)
	}
	y := &tr{t, x.s, d}
	y.save("b", "1", "from colleague")
	y.git("push", "-q")
	x.save("c", "1", "mine")
	_, err := x.try("push", Req{})
	_, code := explain(err)
	x.eq(code, "behind")
	_, err = x.try("push", Req{Force: true})
	_, code = explain(err)
	x.eq(code, "stale")
	x.do("fetch", Req{})
	x.eq(x.state().Behind, 1)
	_, err = x.try("pull", Req{})
	_, code = explain(err)
	x.eq(code, "diverged")
	x.do("pull", Req{Mode: "rebase"})
	x.eq(x.state().Ahead, 1)
	x.do("push", Req{})
	if p := x.do("preview", Req{Kind: "rebase", Ref: "topic"}).(*Preview); p.Commits != 2 || p.Pushed != 2 {
		t.Fatalf("%+v", p)
	}
	x.do("checkout", Req{Ref: "origin/topic", Kind: "remote", Name: "topic2"})
	x.eq(x.state().Upstream, "origin/topic")
}

func TestFilesBlameHistoryCompareTags(t *testing.T) {
	x := newRepo(t)
	x.save("dir/a.txt", "one\ntwo\n", "one")
	x.git("mv", "dir/a.txt", "dir/b.txt")
	x.git("commit", "-qm", "move")
	x.save("dir/b.txt", "one\nTWO\n", "edit")
	x.eq(strings.Join(x.do("files", Req{Ref: "HEAD~2"}).([]string), ","), "dir/a.txt")
	x.eq(len(x.do("log", Req{Path: "dir/b.txt"}).([]Commit)), 3)
	x.eq(len(x.do("log", Req{Query: "EDIT"}).([]Commit)), 1)
	x.do("blame", Req{Path: "dir/b.txt"})
	x.eq(x.do("file", Req{Path: "dir/b.txt", Ref: "HEAD~1"}).(map[string]any)["text"], "one\ntwo\n")
	if _, err := x.try("file", Req{Path: "../../etc/passwd"}); err == nil {
		t.Fatal("must stay inside the repository")
	}
	os.Symlink("/etc", filepath.Join(x.root, "link"))
	if _, err := x.try("file", Req{Path: "link/hosts"}); err == nil {
		t.Fatal("must not follow a link out of the repository")
	}
	x.do("createTag", Req{Name: "v1", Ref: "HEAD", Message: "first"})
	x.eq(x.state().Tags[0].Sha, x.git("rev-parse", "HEAD"))
	x.do("compare", Req{Base: "HEAD~1", Ref: "HEAD"})
	x.do("deleteTag", Req{Name: "v1"})
}

func TestServerRefusesStrangers(t *testing.T) {
	t.Parallel()
	s := &Server{token: "secret", port: "1234", repos: map[string]*Repo{}}
	for _, c := range []struct {
		host, token string
		want        int
	}{{"127.0.0.1:1234", "secret", 200}, {"127.0.0.1:1234", "", 403}, {"127.0.0.1:1234", "nope", 403}, {"evil.example:1234", "secret", 403}} {
		q := httptest.NewRequest(http.MethodPost, "/api/start", strings.NewReader("{}"))
		q.Host = c.host
		q.Header.Set("X-Twig-Token", c.token)
		w := httptest.NewRecorder()
		s.handler().ServeHTTP(w, q)
		if w.Code != c.want {
			t.Fatalf("%+v got %d", c, w.Code)
		}
	}
}
