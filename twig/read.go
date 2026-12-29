package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

type FileChange struct {
	Path   string `json:"path"`
	Orig   string `json:"orig,omitempty"`
	Status string `json:"status"` // M A D R C T U ?
	Add    int    `json:"add"`
	Del    int    `json:"del"`
	Binary bool   `json:"binary,omitempty"`
	Sha    string `json:"sha,omitempty"` // set when the file lives in another commit (stashed untracked files)
	Kind   string `json:"conflict,omitempty"`
}

type Ref struct {
	Name     string `json:"name"`
	Sha      string `json:"sha"`
	Upstream string `json:"upstream,omitempty"`
	Remote   string `json:"remote,omitempty"`
	Ahead    int    `json:"ahead,omitempty"`
	Behind   int    `json:"behind,omitempty"`
	Gone     bool   `json:"gone,omitempty"`
	Time     int64  `json:"time"`
	Worktree string `json:"worktree,omitempty"`
}

type Stash struct {
	Ref     string `json:"ref"`
	Sha     string `json:"sha"`
	Message string `json:"message"`
	Time    int64  `json:"time"`
}

type Op struct {
	Kind   string `json:"kind"` // merge rebase cherry-pick revert conflicts
	Ours   string `json:"ours"`
	Theirs string `json:"theirs"`
	Step   int    `json:"step,omitempty"`
	Total  int    `json:"total,omitempty"`
}

type State struct {
	Root       string       `json:"root"`
	Name       string       `json:"name"`
	Head       string       `json:"head"`
	Branch     string       `json:"branch"`
	Detached   bool         `json:"detached"`
	Upstream   string       `json:"upstream"`
	Ahead      int          `json:"ahead"`
	Behind     int          `json:"behind"`
	Staged     []FileChange `json:"staged"`
	Unstaged   []FileChange `json:"unstaged"`
	Conflicts  []FileChange `json:"conflicts"`
	Branches   []Ref        `json:"branches"`
	Remotes    []Ref        `json:"remotes"`
	Tags       []Ref        `json:"tags"`
	Stashes    []Stash      `json:"stashes"`
	RemoteList []string     `json:"remoteList"`
	Op         *Op          `json:"op"`
	Undo       string       `json:"undo"`
	UndoID     int          `json:"undoId"`
	PrepMsg    string       `json:"prepMsg"`
	User       string       `json:"user"`
}

func (r *Repo) state() (*State, error) {
	s := &State{Root: r.Root, Name: filepath.Base(r.Root), Staged: []FileChange{}, Unstaged: []FileChange{}, Conflicts: []FileChange{},
		Branches: []Ref{}, Remotes: []Ref{}, Tags: []Ref{}, Stashes: []Stash{}, RemoteList: []string{}}
	out, err := r.read("status", "--porcelain=v2", "-z", "-uall", "--branch")
	if err != nil {
		return nil, err
	}
	parseStatus(out, s)
	if len(s.Unstaged) > 0 {
		r.addStats(s.Unstaged)
	}
	if len(s.Staged) > 0 {
		r.addStats(s.Staged, "--cached")
	}

	const f = "%(refname)%00%(objectname)%00%(*objectname)%00%(upstream:short)%00%(upstream:track,nobracket)%00%(upstream:remotename)%00%(creatordate:unix)%00%(worktreepath)%00%(symref)"
	out, err = r.read("for-each-ref", "--sort=-creatordate", "--format="+f, "refs/heads", "refs/remotes", "refs/tags")
	if err != nil {
		return nil, err
	}
	for _, line := range strings.Split(string(out), "\n") {
		p := strings.Split(line, "\x00")
		if len(p) < 9 || p[8] != "" { // skip symbolic refs such as origin/HEAD
			continue
		}
		ref := Ref{Sha: p[1], Upstream: p[3], Remote: p[5]}
		if p[2] != "" {
			ref.Sha = p[2]
		}
		ref.Time, _ = strconv.ParseInt(p[6], 10, 64)
		if p[4] == "gone" {
			ref.Gone = true
		}
		for _, t := range strings.Split(p[4], ", ") {
			fmt.Sscanf(t, "ahead %d", &ref.Ahead)
			fmt.Sscanf(t, "behind %d", &ref.Behind)
		}
		switch {
		case strings.HasPrefix(p[0], "refs/heads/"):
			ref.Name = p[0][11:]
			if ref.Name != s.Branch && p[7] != "" {
				ref.Worktree = p[7]
			}
			s.Branches = append(s.Branches, ref)
		case strings.HasPrefix(p[0], "refs/remotes/"):
			ref.Name = p[0][13:]
			s.Remotes = append(s.Remotes, ref)
		default:
			ref.Name = p[0][10:]
			s.Tags = append(s.Tags, ref)
		}
	}
	if out, err := r.read("stash", "list", "-z", "--format=%gd%x1f%H%x1f%gs%x1f%ct"); err == nil {
		for _, l := range strings.Split(string(out), "\x00") {
			p := strings.Split(l, "\x1f")
			if len(p) == 4 {
				t, _ := strconv.ParseInt(p[3], 10, 64)
				s.Stashes = append(s.Stashes, Stash{fmt.Sprintf("stash@{%d}", len(s.Stashes)), p[1], p[2], t})
			}
		}
	}
	if l := r.readStr("remote"); l != "" {
		s.RemoteList = strings.Split(l, "\n")
	}
	s.Op = r.currentOp(s)
	if s.Op == nil {
		s.PrepMsg = r.gitFile("SQUASH_MSG")
	} else if s.Op.Kind == "merge" {
		s.PrepMsg = r.gitFile("MERGE_MSG")
	}
	s.User = r.readStr("config", "user.name")
	if s.User == "" || r.readStr("config", "user.email") == "" {
		s.User = ""
	}
	r.mu.Lock()
	if n := len(r.undo); n > 0 && s.Op == nil && r.undo[n-1].valid(s.Head, s.Branch) {
		s.Undo = r.undo[n-1].Label
		s.UndoID = r.undoID
	}
	r.mu.Unlock()
	return s, nil
}

func parseStatus(out []byte, s *State) {
	rec := strings.Split(string(out), "\x00")
	for i := 0; i < len(rec); i++ {
		l := rec[i]
		if len(l) < 2 {
			continue
		}
		switch l[0] {
		case '#':
			k, v, _ := strings.Cut(l[2:], " ")
			switch k {
			case "branch.oid":
				if v != "(initial)" {
					s.Head = v
				}
			case "branch.head":
				if v == "(detached)" {
					s.Detached = true
				} else {
					s.Branch = v
				}
			case "branch.upstream":
				s.Upstream = v
			case "branch.ab":
				fmt.Sscanf(v, "+%d -%d", &s.Ahead, &s.Behind)
			}
		case '?':
			s.Unstaged = append(s.Unstaged, FileChange{Path: l[2:], Status: "?"})
		case 'u':
			if p := strings.SplitN(l, " ", 11); len(p) == 11 {
				s.Conflicts = append(s.Conflicts, FileChange{Path: p[10], Status: "U", Kind: p[1]})
			}
		case '1', '2':
			n := 9
			if l[0] == '2' {
				n = 10
			}
			p := strings.SplitN(l, " ", n)
			if len(p) != n {
				continue
			}
			orig := ""
			if l[0] == '2' && i+1 < len(rec) {
				i++
				orig = rec[i]
			}
			for j, dst := range []*[]FileChange{&s.Staged, &s.Unstaged} {
				if c := p[1][j : j+1]; c != "." {
					f := FileChange{Path: p[n-1], Status: c}
					if c == "R" || c == "C" {
						f.Orig = orig
					}
					*dst = append(*dst, f)
				}
			}
		}
	}
}

func (r *Repo) currentOp(s *State) *Op {
	cur := s.Branch
	if cur == "" && len(s.Head) > 8 {
		cur = s.Head[:8]
	}
	named := func(sha string) string { return r.describe(sha) }
	for _, d := range []string{"rebase-merge", "rebase-apply"} {
		if !r.hasFile(d) {
			continue
		}
		o := &Op{Kind: "rebase", Ours: named(r.gitFile(d + "/onto")), Theirs: strings.TrimPrefix(r.gitFile(d+"/head-name"), "refs/heads/")}
		step, end := "msgnum", "end"
		if d == "rebase-apply" {
			step, end = "next", "last"
		}
		o.Step, _ = strconv.Atoi(r.gitFile(d + "/" + step))
		o.Total, _ = strconv.Atoi(r.gitFile(d + "/" + end))
		return o
	}
	if h := r.gitFile("MERGE_HEAD"); h != "" {
		return &Op{Kind: "merge", Ours: cur, Theirs: named(strings.Fields(h)[0])}
	}
	if h := r.gitFile("CHERRY_PICK_HEAD"); h != "" {
		return &Op{Kind: "cherry-pick", Ours: cur, Theirs: named(h)}
	}
	if h := r.gitFile("REVERT_HEAD"); h != "" {
		return &Op{Kind: "revert", Ours: cur, Theirs: "undoing " + named(h)}
	}
	if len(s.Conflicts) > 0 { // squash merge or stash that did not apply cleanly
		return &Op{Kind: "conflicts", Ours: cur, Theirs: "incoming changes"}
	}
	return nil
}

func (r *Repo) describe(sha string) string {
	if len(sha) < 8 {
		return sha
	}
	if n := r.readStr("for-each-ref", "--count=1", "--points-at="+sha, "--format=%(refname:short)", "refs/heads", "refs/remotes"); n != "" {
		return n
	}
	return sha[:8]
}

// addStats fills in the +/- counts for a list of files.
func (r *Repo) addStats(files []FileChange, args ...string) {
	out, err := r.read(append([]string{"diff", "--numstat", "-z", "-M", "--no-ext-diff"}, args...)...)
	if err == nil {
		applyNumstat(files, out)
	}
}

func applyNumstat(files []FileChange, out []byte) {
	idx := map[string]int{}
	for i, f := range files {
		idx[f.Path] = i
	}
	rec := strings.Split(string(out), "\x00")
	for i := 0; i < len(rec); i++ {
		p := strings.SplitN(rec[i], "\t", 3)
		if len(p) != 3 {
			continue
		}
		path := p[2]
		if path == "" && i+2 < len(rec) { // rename: old and new follow
			path = rec[i+2]
			i += 2
		}
		if j, ok := idx[path]; ok {
			files[j].Binary = p[0] == "-"
			files[j].Add, _ = strconv.Atoi(p[0])
			files[j].Del, _ = strconv.Atoi(p[1])
		}
	}
}

func parseNameStatus(out []byte) []FileChange {
	files := []FileChange{}
	rec := strings.Split(string(out), "\x00")
	for i := 0; i+1 < len(rec) && rec[i] != ""; {
		f := FileChange{Status: rec[i][:1], Path: rec[i+1]}
		i += 2
		if (f.Status == "R" || f.Status == "C") && i < len(rec) {
			f.Orig, f.Path = f.Path, rec[i]
			i++
		}
		files = append(files, f)
	}
	return files
}

type Commit struct {
	Sha     string   `json:"sha"`
	Parents []string `json:"parents"`
	Author  string   `json:"author"`
	Email   string   `json:"email"`
	Time    int64    `json:"time"`
	Subject string   `json:"subject"`
}

func parseLog(out []byte) []Commit {
	p := strings.Split(string(out), "\x00")
	cs := []Commit{}
	for i := 0; i+5 < len(p); i += 6 {
		t, _ := strconv.ParseInt(p[i+4], 10, 64)
		cs = append(cs, Commit{p[i], strings.Fields(p[i+1]), p[i+2], p[i+3], t, p[i+5]})
	}
	return cs
}

const logFormat = "--format=%H%x00%P%x00%an%x00%ae%x00%at%x00%s"

// history returns commits for the graph (every branch) or, with ref/path/query, a filtered list.
func (r *Repo) history(q Req) ([]Commit, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = 400
	}
	n := "-n" + strconv.Itoa(limit)
	hasHead := r.readStr("rev-parse", "-q", "--verify", "HEAD") != ""
	base := []string{"log", "-z", logFormat, n}
	if q.Path != "" {
		if !hasHead {
			return []Commit{}, nil
		}
		ref := q.Ref
		if ref == "" {
			ref = "HEAD"
		}
		if err := checkRef(ref); err != nil {
			return nil, err
		}
		out, err := r.read(append(base, "--follow", ref, "--", q.Path)...)
		return parseLog(out), err
	}
	refs := []string{"--branches", "--remotes", "--tags"}
	if hasHead {
		refs = append(refs, "HEAD")
	}
	if q.Ref != "" {
		if err := checkRef(q.Ref); err != nil {
			return nil, err
		}
		refs = []string{q.Ref}
	}
	if q.Query != "" {
		seen := map[string]bool{}
		all := []Commit{}
		add := func(args ...string) {
			if out, err := r.read(args...); err == nil {
				for _, c := range parseLog(out) {
					if !seen[c.Sha] {
						seen[c.Sha] = true
						all = append(all, c)
					}
				}
			}
		}
		if len(q.Query) >= 4 && strings.Trim(strings.ToLower(q.Query), "0123456789abcdef") == "" {
			add("log", "-z", logFormat, "-n1", q.Query, "--")
		}
		add(append(append(base, "-i", "-F", "--grep="+q.Query), append(refs, "--")...)...)
		add(append(append(base, "-i", "-F", "--author="+q.Query), append(refs, "--")...)...)
		sort.SliceStable(all, func(i, j int) bool { return all[i].Time > all[j].Time })
		return all, nil
	}
	out, err := r.read(append(append(base, "--date-order"), append(refs, "--")...)...)
	return parseLog(out), err
}

type Detail struct {
	Commit
	Body      string       `json:"body"`
	Committer string       `json:"committer"`
	Files     []FileChange `json:"files"`
}

func (r *Repo) detail(sha string, stash bool) (*Detail, error) {
	if err := checkRef(sha); err != nil {
		return nil, err
	}
	out, err := r.read("log", "-n1", "-z", logFormat+"%x00%cn%x00%b", sha, "--")
	if err != nil {
		return nil, err
	}
	p := strings.SplitN(string(out), "\x00", 8)
	if len(p) < 8 {
		return nil, errors.New("That commit could not be read.")
	}
	d := &Detail{Commit: parseLog([]byte(strings.Join(p[:6], "\x00")))[0], Committer: p[6], Body: strings.TrimRight(p[7], "\x00\n ")}
	tree := []string{"--root", d.Sha}
	if len(d.Parents) > 0 {
		tree = []string{d.Parents[0], d.Sha}
	}
	base := []string{"diff-tree", "-r", "-z", "-M", "--no-commit-id"}
	if out, err = r.read(append(append(base, "--name-status"), tree...)...); err != nil {
		return nil, err
	}
	d.Files = parseNameStatus(out)
	if out, err = r.read(append(append(base, "--numstat"), tree...)...); err == nil {
		applyNumstat(d.Files, out)
	}
	if stash && len(d.Parents) == 3 { // git keeps stashed untracked files in a third parent
		if u, err := r.detail(d.Parents[2], false); err == nil {
			for _, f := range u.Files {
				f.Sha = u.Sha
				d.Files = append(d.Files, f)
			}
		}
	}
	return d, nil
}

// compare lists what `ref` has that `base` does not.
func (r *Repo) compare(base, ref string) (any, error) {
	if err := checkRef(base, ref); err != nil {
		return nil, err
	}
	rng := base + "..." + ref
	out, err := r.read("diff", "--name-status", "-z", "-M", "--no-ext-diff", rng, "--")
	if err != nil {
		return nil, err
	}
	files := parseNameStatus(out)
	if out, err := r.read("diff", "--numstat", "-z", "-M", "--no-ext-diff", rng, "--"); err == nil {
		applyNumstat(files, out)
	}
	out, err = r.read("log", "-z", logFormat, "-n300", base+".."+ref, "--")
	return map[string]any{"files": files, "commits": parseLog(out)}, err
}

var diffArgs = []string{"--no-ext-diff", "--no-textconv", "--no-color", "-M", "-U3", "--src-prefix=a/", "--dst-prefix=b/"}

const maxDiff = 3 << 20

// rawDiff returns git's own bytes. Hunk staging re-reads it, so nothing that
// travelled through the browser is ever applied to a file.
func (r *Repo) rawDiff(q Req) ([]byte, error) {
	paths := []string{"--", q.Path}
	if q.Orig != "" {
		paths = append(paths, q.Orig)
	}
	args := append([]string{}, diffArgs...)
	switch q.Kind {
	case "untracked":
		if _, err := r.inside(q.Path); err != nil {
			return nil, err
		}
		out, err := r.read(append(append([]string{"diff", "--no-index"}, args...), "--", os.DevNull, q.Path)...)
		var ge *GitError
		if errors.As(err, &ge) && ge.Code == 1 { // 1 only means "there are differences"
			err = nil
		}
		return out, err
	case "unstaged":
		return r.read(append(append([]string{"diff"}, args...), paths...)...)
	case "staged":
		return r.read(append(append([]string{"diff", "--cached"}, args...), paths...)...)
	case "compare":
		if err := checkRef(q.Base, q.Ref); err != nil {
			return nil, err
		}
		return r.read(append(append(append([]string{"diff"}, args...), q.Base+"..."+q.Ref), paths...)...)
	case "commit":
		if err := checkRef(q.Ref); err != nil {
			return nil, err
		}
		a := append([]string{"diff-tree", "-p", "-r", "--no-commit-id"}, args...)
		if parent := r.readStr("rev-parse", "-q", "--verify", q.Ref+"^1"); parent != "" {
			a = append(a, parent, q.Ref)
		} else {
			a = append(a, "--root", q.Ref)
		}
		return r.read(append(a, paths...)...)
	}
	return nil, errors.New("Unknown kind of diff.")
}

func splitHunks(raw []byte) (header []byte, hunks [][]byte) {
	pos := bytes.Index(raw, []byte("\n@@ "))
	if pos < 0 {
		return raw, nil
	}
	header, rest := raw[:pos+1], raw[pos+1:]
	for len(rest) > 0 {
		// Content lines always start with ' ', '+', '-' or '\', so "\n@@ " is always a new hunk.
		if n := bytes.Index(rest, []byte("\n@@ ")); n >= 0 {
			hunks = append(hunks, rest[:n+1])
			rest = rest[n+1:]
		} else {
			hunks = append(hunks, rest)
			break
		}
	}
	return
}

func hunkID(h []byte) string {
	s := sha256.Sum256(h)
	return hex.EncodeToString(s[:8])
}

func (r *Repo) diff(q Req) (any, error) {
	raw, err := r.rawDiff(q)
	if err != nil {
		return nil, err
	}
	head, hunks := splitHunks(raw)
	res := map[string]any{"header": string(head), "binary": bytes.Contains(head, []byte("\nBinary files ")), "tooLarge": len(raw) > maxDiff}
	type H struct {
		ID   string `json:"id"`
		Text string `json:"text"`
	}
	hs := []H{}
	if len(raw) <= maxDiff {
		for _, h := range hunks {
			hs = append(hs, H{hunkID(h), string(h)})
		}
	}
	res["hunks"] = hs
	return res, nil
}

func (r *Repo) files(ref string) ([]string, error) {
	args := []string{"ls-files", "-z", "-c", "-o", "--exclude-standard", "--deduplicate"}
	if ref != "" {
		if err := checkRef(ref); err != nil {
			return nil, err
		}
		args = []string{"ls-tree", "-r", "-z", "--name-only", "--full-tree", ref}
	}
	out, err := r.read(args...)
	if err != nil {
		return nil, err
	}
	s := strings.TrimRight(string(out), "\x00")
	if s == "" {
		return []string{}, nil
	}
	return strings.Split(s, "\x00"), nil
}

func (r *Repo) file(ref, path string) (any, error) {
	var b []byte
	var err error
	if ref == "" {
		full, e := r.inside(path)
		if e != nil {
			return nil, e
		}
		st, e := os.Lstat(full)
		if e != nil {
			return nil, errors.New("This file is not in your working folder (it may have been deleted).")
		}
		if !st.Mode().IsRegular() {
			return map[string]any{"binary": true}, nil
		}
		if st.Size() > maxDiff {
			return map[string]any{"tooLarge": true}, nil
		}
		b, err = os.ReadFile(full)
	} else {
		if e := checkRef(ref); e != nil {
			return nil, e
		}
		b, err = r.read("cat-file", "blob", ref+":"+path)
	}
	if err != nil {
		return nil, err
	}
	if len(b) > maxDiff {
		return map[string]any{"tooLarge": true}, nil
	}
	if bytes.IndexByte(b, 0) >= 0 || !utf8.Valid(b) {
		return map[string]any{"binary": true}, nil
	}
	return map[string]any{"text": string(b)}, nil
}

func (r *Repo) blame(ref, path string) (any, error) {
	args := []string{"blame", "--porcelain"}
	if ref != "" {
		if err := checkRef(ref); err != nil {
			return nil, err
		}
		args = append(args, ref)
	}
	out, err := r.read(append(args, "--", path)...)
	if err != nil {
		return nil, err
	}
	if len(out) > 4*maxDiff {
		return nil, errors.New("This file is too large to annotate.")
	}
	type line struct {
		Sha  string `json:"sha"`
		Text string `json:"text"`
	}
	lines, commits, cur := []line{}, map[string]*Commit{}, ""
	for _, l := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(l, "\t") {
			lines = append(lines, line{cur, l[1:]})
			continue
		}
		k, v, _ := strings.Cut(l, " ")
		if len(k) >= 40 {
			cur = k
			if commits[cur] == nil {
				commits[cur] = &Commit{Sha: cur}
			}
			continue
		}
		if c := commits[cur]; c != nil {
			switch k {
			case "author":
				c.Author = v
			case "author-time":
				c.Time, _ = strconv.ParseInt(v, 10, 64)
			case "summary":
				c.Subject = v
			}
		}
	}
	return map[string]any{"lines": lines, "commits": commits}, nil
}

type Preview struct {
	Commits   int      `json:"commits"`   // commits that would arrive (merge) or be moved (rebase)
	Behind    int      `json:"behind"`    // commits on the other side
	Conflicts []string `json:"conflicts"` // files that would conflict
	Known     bool     `json:"known"`     // false when this git cannot predict conflicts
	FF        bool     `json:"ff"`
	Pushed    int      `json:"pushed"` // commits a rebase would rewrite that are already on a remote
	Merges    int      `json:"merges"`
}

// preview answers "what will happen?" without touching the working tree.
func (r *Repo) preview(kind, ref string) (*Preview, error) {
	if err := checkRef(ref); err != nil {
		return nil, err
	}
	if _, err := r.read("rev-parse", "-q", "--verify", ref+"^{commit}"); err != nil {
		return nil, fmt.Errorf("%s could not be found.", ref)
	}
	var mine, theirs int
	fmt.Sscan(r.readStr("rev-list", "--left-right", "--count", "HEAD..."+ref, "--"), &mine, &theirs)
	p := &Preview{Commits: theirs, Behind: mine, FF: mine == 0, Conflicts: []string{}}
	if kind == "rebase" {
		p.Commits, p.Behind = mine, theirs
		p.Merges, _ = strconv.Atoi(r.readStr("rev-list", "--count", "--merges", ref+"..HEAD", "--"))
		local, _ := strconv.Atoi(r.readStr("rev-list", "--count", "HEAD", "--not", ref, "--remotes", "--"))
		if p.Pushed = mine - local; p.Behind == 0 {
			p.Pushed = 0
		}
	}
	out, err := r.read("merge-tree", "--write-tree", "--name-only", "--no-messages", "-z", "HEAD", ref)
	var ge *GitError
	if err == nil {
		p.Known = true
	} else if errors.As(err, &ge) && ge.Code == 1 {
		p.Known = true
		for i, f := range strings.Split(strings.TrimRight(string(out), "\x00"), "\x00") {
			if i > 0 && f != "" {
				p.Conflicts = append(p.Conflicts, f)
			}
		}
	}
	return p, nil
}
