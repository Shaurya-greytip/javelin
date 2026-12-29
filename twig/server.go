package main

import (
	"context"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

//go:embed web
var webFS embed.FS

// Req carries the arguments of every API call.
type Req struct {
	Repo      string   `json:"repo"`
	Path      string   `json:"path"`
	Orig      string   `json:"orig"`
	Paths     []string `json:"paths"`
	Untracked []string `json:"untracked"`
	All       bool     `json:"all"`
	Ref       string   `json:"ref"`
	Base      string   `json:"base"`
	Head      string   `json:"head"`
	Name      string   `json:"name"`
	Email     string   `json:"email"`
	Remote    string   `json:"remote"`
	URL       string   `json:"url"`
	Kind      string   `json:"kind"`
	Mode      string   `json:"mode"`
	Hunk      string   `json:"hunk"`
	Message   string   `json:"message"`
	Query     string   `json:"query"`
	Limit     int      `json:"limit"`
	Amend     bool     `json:"amend"`
	Force     bool     `json:"force"`
	Checkout  bool     `json:"checkout"`
	Stash     bool     `json:"stash"`
	Autostash bool     `json:"autostash"`
	Steps     []Step   `json:"steps"`
}

type Server struct {
	token string
	port  string
	start string // repository given on the command line

	mu    sync.Mutex
	repos map[string]*Repo
}

func (s *Server) repo(path string) (*Repo, error) {
	if path == "" {
		return nil, errors.New("Open a repository first.")
	}
	s.mu.Lock()
	r := s.repos[path]
	s.mu.Unlock()
	if r != nil {
		if _, err := os.Stat(r.GitDir); err == nil {
			return r, nil
		}
	}
	r, err := openRepo(path)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if old := s.repos[r.Root]; old != nil && old.GitDir == r.GitDir {
		return old, nil
	}
	s.repos[r.Root] = r
	return r, nil
}

func (s *Server) handler() http.Handler {
	web, _ := fs.Sub(webFS, "web")
	files := http.FileServerFS(web)
	return http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		// A page on the internet can reach localhost. The Host check stops DNS
		// rebinding, and the token stops everything else.
		if q.Host != "127.0.0.1:"+s.port && q.Host != "localhost:"+s.port {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		name, isAPI := strings.CutPrefix(q.URL.Path, "/api/")
		if !isAPI {
			files.ServeHTTP(w, q)
			return
		}
		if q.Method != http.MethodPost || subtle.ConstantTimeCompare([]byte(q.Header.Get("X-Twig-Token")), []byte(s.token)) != 1 {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "This window is no longer connected. Reopen Twig.", "code": "auth"})
			return
		}
		var req Req
		if err := json.NewDecoder(http.MaxBytesReader(w, q.Body, 32<<20)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Bad request."})
			return
		}
		res, err := s.call(name, req)
		if err != nil {
			msg, code := explain(err)
			detail := ""
			var ge *GitError
			if errors.As(err, &ge) {
				detail = ge.Error()
			}
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": msg, "code": code, "detail": detail})
			return
		}
		writeJSON(w, http.StatusOK, res)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) call(name string, q Req) (any, error) {
	switch name {
	case "start":
		return map[string]any{"open": s.start, "recent": loadRecent()}, nil
	case "open":
		r, err := s.repo(q.Path)
		if err != nil {
			return nil, err
		}
		addRecent(r.Root)
		return map[string]string{"root": r.Root}, nil
	case "forget":
		dropRecent(q.Path)
		return Result{}, nil
	case "browse":
		return browse(q.Path)
	case "init":
		if st, err := os.Stat(q.Path); err != nil || !st.IsDir() {
			return nil, errors.New("Choose a folder first.")
		}
		if _, _, err := execGit(context.Background(), q.Path, gitEnv(false), nil, "init"); err != nil {
			return nil, err
		}
		return s.call("open", Req{Path: q.Path})
	case "clone":
		return s.clone(q)
	}
	r, err := s.repo(q.Repo)
	if err != nil {
		return nil, err
	}
	if op := writeOps[name]; op != nil {
		r.mu.Lock()
		defer r.mu.Unlock()
		return op(r, q)
	}
	switch name {
	case "state":
		return r.state()
	case "log":
		return r.history(q)
	case "detail":
		return r.detail(q.Ref, q.Stash)
	case "compare":
		return r.compare(q.Base, q.Ref)
	case "diff":
		return r.diff(q)
	case "files":
		return r.files(q.Ref)
	case "file":
		return r.file(q.Ref, q.Path)
	case "blame":
		return r.blame(q.Ref, q.Path)
	case "preview":
		return r.preview(q.Kind, q.Ref)
	case "activity":
		r.logMu.Lock()
		defer r.logMu.Unlock()
		return append([]logEntry{}, r.log...), nil
	}
	return nil, errors.New("Unknown request.")
}

func (s *Server) clone(q Req) (any, error) {
	q.URL = strings.TrimSpace(q.URL)
	if err := checkRef(q.URL); err != nil || strings.Contains(q.URL, "::") {
		return nil, errors.New("Enter the address of a repository.")
	}
	name := q.Name
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(strings.TrimRight(strings.ReplaceAll(q.URL, ":", "/"), "/")), ".git")
	}
	if !filepath.IsLocal(name) || name == "." || name[0] == '-' {
		return nil, errors.New("Enter a folder name.")
	}
	dest := filepath.Join(q.Path, name)
	if _, err := os.Stat(dest); err == nil {
		return nil, errors.New("A folder named " + name + " already exists there.")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	if _, _, err := execGit(ctx, q.Path, gitEnv(false), nil, "clone", "--", q.URL, dest); err != nil {
		return nil, err
	}
	return s.call("open", Req{Path: dest})
}

func browse(path string) (any, error) {
	home, _ := os.UserHomeDir()
	if path == "" {
		path = home
	}
	path = filepath.Clean(path)
	es, err := os.ReadDir(path)
	if err != nil {
		return nil, errors.New("That folder cannot be opened.")
	}
	type dir struct {
		Name string `json:"name"`
		Path string `json:"path"`
		Repo bool   `json:"repo"`
	}
	ds := []dir{}
	for _, e := range es {
		p := filepath.Join(path, e.Name())
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if st, err := os.Stat(p); err != nil || !st.IsDir() {
			continue
		}
		_, err := os.Stat(filepath.Join(p, ".git"))
		ds = append(ds, dir{e.Name(), p, err == nil})
	}
	sort.SliceStable(ds, func(i, j int) bool { return ds[i].Repo && !ds[j].Repo })
	_, err = os.Stat(filepath.Join(path, ".git"))
	return map[string]any{"path": path, "parent": filepath.Dir(path), "home": home, "dirs": ds, "repo": err == nil}, nil
}

// Recent repositories live in the user's config folder, never inside a repository.
var recentMu sync.Mutex

func recentFile() string {
	d := os.Getenv("TWIG_CONFIG")
	if d == "" {
		d, _ = os.UserConfigDir()
		d = filepath.Join(d, "twig")
	}
	return filepath.Join(d, "recent.json")
}

func loadRecent() []string {
	all, out := []string{}, []string{}
	if b, err := os.ReadFile(recentFile()); err == nil {
		_ = json.Unmarshal(b, &all)
	}
	for _, p := range all {
		if _, err := os.Stat(p); err == nil {
			out = append(out, p)
		}
	}
	return out
}

func saveRecent(l []string) {
	_ = os.MkdirAll(filepath.Dir(recentFile()), 0o700)
	b, _ := json.Marshal(l)
	_ = os.WriteFile(recentFile(), b, 0o600)
}

func addRecent(p string) {
	recentMu.Lock()
	defer recentMu.Unlock()
	l := []string{p}
	for _, x := range loadRecent() {
		if x != p && len(l) < 20 {
			l = append(l, x)
		}
	}
	saveRecent(l)
}

func dropRecent(p string) {
	recentMu.Lock()
	defer recentMu.Unlock()
	l := []string{}
	for _, x := range loadRecent() {
		if x != p {
			l = append(l, x)
		}
	}
	saveRecent(l)
}

// explain turns git's wording into something a person can act on. The original
// text is always sent along as the detail.
func explain(err error) (msg, code string) {
	var ge *GitError
	if !errors.As(err, &ge) {
		return err.Error(), ""
	}
	t := strings.ToLower(ge.Output)
	for _, x := range []struct{ has, msg, code string }{
		{"would be overwritten by", "You have uncommitted changes that this would overwrite. Commit or stash them first.", "dirty"},
		{"not uptodate. cannot merge", "You have uncommitted changes that this would overwrite. Commit or stash them first.", "dirty"},
		{"cannot rebase: you have unstaged", "You have uncommitted changes. Commit or stash them first.", "dirty"},
		{"your index contains uncommitted", "You have staged changes. Commit or stash them first.", "dirty"},
		{"divergent branches", "You and the remote both have new commits. Choose how to combine them.", "diverged"},
		{"not possible to fast-forward", "You and the remote both have new commits. Choose how to combine them.", "diverged"},
		{"stale info", "Someone pushed to this branch since you last fetched. Fetch and look at their work before overwriting it.", "stale"},
		{"remote ref updated since checkout", "The remote has commits that you have not included. Pull first.", "stale"},
		{"non-fast-forward", "The remote has commits that you do not have yet. Pull first, then push.", "behind"},
		{"fetch first", "The remote has commits that you do not have yet. Pull first, then push.", "behind"},
		{"protected branch", "This branch is protected on the remote. Push a new branch and open a pull request.", ""},
		{"is not fully merged", "This branch has commits that are not merged anywhere else.", "unmerged"},
		{"already exists", "That name is already taken.", ""},
		{"index.lock", "Another Git command is running in this repository. If you are sure none is, delete the index.lock file in its .git folder.", ""},
		{"there is no tracking information", "This branch is not linked to a remote branch yet. Push it first.", ""},
		{"could not read username", "Sign-in is needed for this remote. Set up a credential helper or an SSH key in your terminal, then try again.", ""},
		{"authentication failed", "The remote refused your sign-in details.", ""},
		{"permission denied (publickey", "The remote did not accept your SSH key.", ""},
		{"host key verification failed", "This SSH host is not trusted yet. Connect to it once in your terminal, then try again.", ""},
		{"could not resolve host", "The remote could not be reached. Check your internet connection.", ""},
		{"repository not found", "That repository was not found, or you do not have access to it.", ""},
		{"nothing to commit", "There is nothing to commit.", ""},
		{"nothing added to commit", "Nothing is staged yet.", ""},
		{"no changes added to commit", "Nothing is staged yet.", ""},
		{"please tell me who you are", "Git needs your name and email before you can commit.", "identity"},
		{"unable to auto-detect email", "Git needs your name and email before you can commit.", "identity"},
		{"dubious ownership", "This folder belongs to another user, so Git will not open it.", ""},
		{"not a git repository", "This folder is not a Git repository.", "norepo"},
		{"must be run in a work tree", "This is a bare repository. Open a normal clone of it instead.", ""},
		{"does not have any commits yet", "This repository has no commits yet.", ""},
		{"patch does not apply", "The file changed since this was shown. Please try again.", ""},
		{"used by worktree", "That branch is open in another worktree.", ""},
		{"already checked out at", "That branch is open in another worktree.", ""},
	} {
		if strings.Contains(t, x.has) {
			return x.msg, x.code
		}
	}
	return "Git could not finish this.", "git"
}

func (s *Server) listen(port string) (net.Listener, error) {
	l, err := net.Listen("tcp", "127.0.0.1:"+port)
	if err == nil {
		_, s.port, _ = net.SplitHostPort(l.Addr().String())
	}
	return l, err
}
