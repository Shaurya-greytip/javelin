package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type snap struct{ head, branch string }

type undoEntry struct {
	Label  string
	Kind   string // soft mixed keep switch newbranch delbranch
	Before snap
	After  snap
	Name   string // branch that was created or deleted
	Sha    string
	Remote string // upstream of a deleted branch
	Merge  string
}

// valid: undo is offered only while the repository is exactly where that action left it.
func (u undoEntry) valid(head, branch string) bool {
	return u.After.head == head && u.After.branch == branch
}

func (r *Repo) snap() snap {
	return snap{r.readStr("rev-parse", "-q", "--verify", "HEAD"), r.readStr("symbolic-ref", "-q", "--short", "HEAD")}
}

func (r *Repo) busy() bool {
	for _, f := range []string{"rebase-merge", "rebase-apply", "MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD"} {
		if r.hasFile(f) {
			return true
		}
	}
	return false
}

func (r *Repo) hasConflicts() bool { return r.readStr("ls-files", "-u") != "" }

type Result struct {
	Message  string `json:"message"`
	Conflict bool   `json:"conflict,omitempty"`
}

// record runs fn and remembers how to take it back. The caller holds r.mu.
func (r *Repo) record(u undoEntry, fn func() error) error {
	u.Before = r.snap()
	err := fn()
	u.After = r.snap()
	if r.busy() {
		if r.pending == nil {
			r.pending = &u
		}
		return err
	}
	if u.Before != u.After || (err == nil && u.Kind == "delbranch") {
		r.push(u)
	}
	return err
}

func (r *Repo) push(u undoEntry) {
	r.undo = append(r.undo, u)
	r.undoID++
	if len(r.undo) > 30 {
		r.undo = r.undo[1:]
	}
}

// settle turns "git stopped on conflicts" into a normal result, because for the
// user that is a next step and not a failure.
func (r *Repo) settle(err error, msg string) (any, error) {
	if err == nil {
		if r.hasConflicts() { // an autostash that did not re-apply cleanly
			return Result{Message: msg + " Your own changes now conflict with it.", Conflict: true}, nil
		}
		return Result{Message: msg}, nil
	}
	if r.hasConflicts() {
		return Result{Message: "Some files changed on both sides. Choose what to keep.", Conflict: true}, nil
	}
	return nil, err
}

func nulList(paths []string) []byte { return []byte(strings.Join(paths, "\x00") + "\x00") }

var pathArgs = []string{"--pathspec-from-file=-", "--pathspec-file-nul"}

func short(s string) string {
	if len(s) == 40 && strings.Trim(s, "0123456789abcdef") == "" {
		return s[:8]
	}
	return s
}

func plural(n int, w string) string {
	if n == 1 {
		return "1 " + w
	}
	return strconv.Itoa(n) + " " + w + "s"
}

var writeOps = map[string]func(*Repo, Req) (any, error){
	"stage": func(r *Repo, q Req) (any, error) {
		if q.All {
			_, err := r.write("add", "-A", "--", ".")
			return Result{}, err
		}
		if len(q.Paths) == 0 {
			return Result{}, nil
		}
		_, err := r.writeIn(nulList(q.Paths), nil, append([]string{"add", "-A"}, pathArgs...)...)
		return Result{}, err
	},
	"unstage": func(r *Repo, q Req) (any, error) {
		if q.All {
			_, err := r.write("reset", "-q", "--", ".")
			return Result{}, err
		}
		if len(q.Paths) == 0 {
			return Result{}, nil
		}
		_, err := r.writeIn(nulList(q.Paths), nil, append([]string{"reset", "-q"}, pathArgs...)...)
		return Result{}, err
	},
	"discard": func(r *Repo, q Req) (any, error) {
		if len(q.Paths) > 0 {
			if _, err := r.writeIn(nulList(q.Paths), nil, append([]string{"checkout", "-q"}, pathArgs...)...); err != nil {
				return nil, err
			}
		}
		for i := 0; i < len(q.Untracked); i += 300 {
			end := min(i+300, len(q.Untracked))
			if _, err := r.write(append([]string{"clean", "-f", "-q", "--"}, q.Untracked[i:end]...)...); err != nil {
				return nil, err
			}
		}
		return Result{Message: "Discarded " + plural(len(q.Paths)+len(q.Untracked), "file") + "."}, nil
	},
	"hunk": hunkOp,
	"commit": func(r *Repo, q Req) (any, error) {
		if strings.TrimSpace(q.Message) == "" {
			return nil, errors.New("Write a short message describing this commit.")
		}
		label, args := "Commit", []string{"commit", "-F", "-"}
		if q.Amend {
			label, args = "Amend commit", append(args, "--amend")
		}
		err := r.record(undoEntry{Label: label, Kind: "soft"}, func() error {
			_, err := r.writeIn([]byte(q.Message), nil, args...)
			return err
		})
		if err != nil {
			return nil, err
		}
		if r.pending != nil && !r.busy() { // this commit finished a paused merge
			p := *r.pending
			r.pending = nil
			r.undo = r.undo[:max(0, len(r.undo)-1)]
			p.After = r.snap()
			r.push(p)
		}
		return Result{Message: label + " done."}, nil
	},
	"createBranch": func(r *Repo, q Req) (any, error) {
		if err := r.checkNewName(q.Name); err != nil {
			return nil, err
		}
		from := q.Ref
		if from == "" {
			from = "HEAD"
		}
		if err := checkRef(from); err != nil {
			return nil, err
		}
		if !q.Checkout {
			_, err := r.write("branch", "--no-track", q.Name, from)
			return Result{Message: "Created " + q.Name + "."}, err
		}
		args := []string{"checkout", "--no-track", "-b", q.Name}
		if from != "HEAD" { // an empty repository has no HEAD commit to name
			args = append(args, from)
		}
		err := r.record(undoEntry{Label: "Create " + q.Name, Kind: "newbranch", Name: q.Name}, func() error {
			_, err := r.write(args...)
			return err
		})
		return Result{Message: "Created " + q.Name + " and switched to it."}, err
	},
	"renameBranch": func(r *Repo, q Req) (any, error) {
		if err := checkRef(q.Ref); err != nil {
			return nil, err
		}
		if err := r.checkNewName(q.Name); err != nil {
			return nil, err
		}
		_, err := r.write("branch", "-m", q.Ref, q.Name)
		return Result{Message: "Renamed to " + q.Name + "."}, err
	},
	"deleteBranch": func(r *Repo, q Req) (any, error) {
		if err := checkRef(q.Name); err != nil {
			return nil, err
		}
		u := undoEntry{Label: "Delete " + q.Name, Kind: "delbranch", Name: q.Name,
			Sha:    r.readStr("rev-parse", "-q", "--verify", "refs/heads/"+q.Name),
			Remote: r.readStr("config", "branch."+q.Name+".remote"), Merge: r.readStr("config", "branch."+q.Name+".merge")}
		flag := "-d"
		if q.Force {
			flag = "-D"
		}
		err := r.record(u, func() error { _, err := r.write("branch", flag, "--", q.Name); return err })
		return Result{Message: "Deleted " + q.Name + "."}, err
	},
	"deleteRemoteBranch": func(r *Repo, q Req) (any, error) {
		if err := checkRef(q.Remote, q.Name); err != nil {
			return nil, err
		}
		_, err := r.write("push", q.Remote, "--delete", "refs/heads/"+q.Name)
		return Result{Message: "Deleted " + q.Name + " from " + q.Remote + "."}, err
	},
	"checkout": func(r *Repo, q Req) (any, error) {
		if err := checkRef(q.Ref); err != nil {
			return nil, err
		}
		args, msg := []string{"checkout", q.Ref, "--"}, "Now on "+q.Ref+"."
		switch q.Kind {
		case "remote": // make a local branch that follows the remote one
			if err := r.checkNewName(q.Name); err != nil {
				return nil, err
			}
			args, msg = []string{"checkout", "--track", "-b", q.Name, "refs/remotes/" + q.Ref}, "Now on "+q.Name+"."
		case "commit":
			args, msg = []string{"checkout", "--detach", q.Ref, "--"}, "Viewing "+short(q.Ref)+". Create a branch to keep any new commits."
		}
		if q.Stash {
			if _, err := r.write("stash", "push", "-u", "-m", "Before switching to "+short(q.Ref)); err != nil {
				return nil, err
			}
			msg += " Your changes are in Stashes."
		}
		err := r.record(undoEntry{Label: "Switch branch", Kind: "switch"}, func() error { _, err := r.write(args...); return err })
		return Result{Message: msg}, err
	},
	"merge": func(r *Repo, q Req) (any, error) {
		if err := checkRef(q.Ref); err != nil {
			return nil, err
		}
		args := []string{"merge", "--no-edit"}
		switch q.Mode {
		case "no-ff":
			args = append(args, "--no-ff")
		case "squash":
			args = append(args, "--squash")
		}
		if q.Autostash && q.Mode != "squash" {
			args = append(args, "--autostash")
		}
		err := r.record(undoEntry{Label: "Merge " + short(q.Ref), Kind: "keep"}, func() error {
			_, err := r.write(append(args, q.Ref)...)
			if err == nil && q.Mode == "squash" && r.readStr("diff", "--cached", "--name-only") != "" {
				msg := strings.TrimSpace(q.Message)
				if msg == "" {
					msg = "Merge " + short(q.Ref) + " (squashed)"
				}
				_, err = r.writeIn([]byte(msg), nil, "commit", "-F", "-")
			}
			return err
		})
		return r.settle(err, "Merged "+short(q.Ref)+".")
	},
	"rebase": func(r *Repo, q Req) (any, error) {
		if err := checkRef(q.Ref); err != nil {
			return nil, err
		}
		args := []string{"rebase"}
		if q.Autostash {
			args = append(args, "--autostash")
		}
		err := r.record(undoEntry{Label: "Rebase onto " + short(q.Ref), Kind: "keep"}, func() error { _, err := r.write(append(args, q.Ref)...); return err })
		return r.settle(err, "Rebased onto "+short(q.Ref)+".")
	},
	"rebaseInteractive": rebaseInteractive,
	"cherryPick": func(r *Repo, q Req) (any, error) {
		return r.replay("cherry-pick", "Cherry-pick", "Copied "+short(q.Ref)+" onto this branch.", q.Ref)
	},
	"revert": func(r *Repo, q Req) (any, error) {
		return r.replay("revert", "Revert", "Added a commit that undoes "+short(q.Ref)+".", q.Ref)
	},
	"reset": func(r *Repo, q Req) (any, error) {
		if err := checkRef(q.Ref); err != nil {
			return nil, err
		}
		kind := map[string]string{"soft": "soft", "mixed": "mixed", "hard": "keep"}[q.Mode]
		if kind == "" {
			return nil, errors.New("Choose how to reset.")
		}
		err := r.record(undoEntry{Label: "Reset to " + short(q.Ref), Kind: kind}, func() error { _, err := r.write("reset", "-q", "--"+q.Mode, q.Ref, "--"); return err })
		return Result{Message: "Branch moved to " + short(q.Ref) + "."}, err
	},
	"op":   opAction,
	"undo": func(r *Repo, q Req) (any, error) { return r.undoLast() },
	"resolve": func(r *Repo, q Req) (any, error) {
		kind := ""
		var cur State
		out, err := r.read("status", "--porcelain=v2", "-z", "--untracked-files=no")
		if err != nil {
			return nil, err
		}
		parseStatus(out, &cur)
		for _, c := range cur.Conflicts {
			if c.Path == q.Path {
				kind = c.Kind
			}
		}
		if kind == "" {
			return nil, errors.New("This file no longer has a conflict.")
		}
		full, err := r.inside(q.Path)
		if err != nil {
			return nil, err
		}
		switch q.Mode {
		case "content":
			st, err := os.Lstat(full)
			if err != nil || !st.Mode().IsRegular() {
				return nil, errors.New("This file cannot be edited here.")
			}
			if err := os.WriteFile(full, []byte(q.Message), st.Mode().Perm()); err != nil {
				return nil, err
			}
			_, err = r.write("add", "--", q.Path)
			return Result{Message: "Marked as resolved."}, err
		case "ours", "theirs":
			// In XY, U/A means that side still has the file and D means it deleted it.
			side := kind[0]
			if q.Mode == "theirs" {
				side = kind[1]
			}
			gone := side == 'D' || kind == "AU" && q.Mode == "theirs" || kind == "UA" && q.Mode == "ours"
			if gone {
				_, err = r.write("rm", "-q", "-f", "--", q.Path)
				return Result{Message: "File removed."}, err
			}
			if _, err = r.write("checkout", "-q", "--"+q.Mode, "--", q.Path); err != nil {
				return nil, err
			}
			_, err = r.write("add", "--", q.Path)
			return Result{Message: "Marked as resolved."}, err
		}
		return nil, errors.New("Choose which version to keep.")
	},
	"fetch": func(r *Repo, q Req) (any, error) {
		_, err := r.write("fetch", "--all", "--prune")
		return Result{Message: "Up to date with your remotes."}, err
	},
	"pull": func(r *Repo, q Req) (any, error) {
		args := []string{"pull", "--no-edit"}
		switch q.Mode {
		case "merge":
			args = append(args, "--no-rebase", "--ff", "--autostash")
		case "rebase":
			args = append(args, "--rebase", "--autostash")
		}
		before := r.snap()
		err := r.record(undoEntry{Label: "Pull", Kind: "keep"}, func() error { _, err := r.write(args...); return err })
		msg := "Pulled the latest commits."
		if err == nil && r.snap() == before {
			msg = "Already up to date."
		}
		return r.settle(err, msg)
	},
	"push": pushOp,
	"createTag": func(r *Repo, q Req) (any, error) {
		if err := checkRef(q.Name, q.Ref); err != nil {
			return nil, err
		}
		args := []string{"tag", q.Name, q.Ref}
		if strings.TrimSpace(q.Message) != "" {
			args = []string{"tag", "-a", "-m", q.Message, q.Name, q.Ref}
		}
		_, err := r.write(args...)
		return Result{Message: "Tagged " + short(q.Ref) + " as " + q.Name + "."}, err
	},
	"deleteTag": func(r *Repo, q Req) (any, error) {
		_, err := r.write("tag", "-d", "--", q.Name)
		return Result{Message: "Deleted tag " + q.Name + "."}, err
	},
	"pushTag": func(r *Repo, q Req) (any, error) {
		if err := checkRef(q.Remote, q.Name); err != nil {
			return nil, err
		}
		_, err := r.write("push", q.Remote, "refs/tags/"+q.Name)
		return Result{Message: "Pushed tag " + q.Name + "."}, err
	},
	"stash": func(r *Repo, q Req) (any, error) {
		args := []string{"stash", "push", "-u"}
		if m := strings.TrimSpace(q.Message); m != "" {
			args = append(args, "-m", m)
		}
		_, err := r.write(args...)
		return Result{Message: "Your changes are stashed."}, err
	},
	"stashApply": func(r *Repo, q Req) (any, error) {
		return r.stashOp("apply", "Stash applied. A copy is still in Stashes.", q)
	},
	"stashPop":  func(r *Repo, q Req) (any, error) { return r.stashOp("pop", "Stash restored.", q) },
	"stashDrop": func(r *Repo, q Req) (any, error) { return r.stashOp("drop", "Stash deleted.", q) },
	"addRemote": func(r *Repo, q Req) (any, error) {
		if err := checkRef(q.Name, q.URL); err != nil {
			return nil, err
		}
		_, err := r.write("remote", "add", "--", q.Name, q.URL)
		return Result{Message: "Added remote " + q.Name + "."}, err
	},
	"removeRemote": func(r *Repo, q Req) (any, error) {
		if err := checkRef(q.Name); err != nil {
			return nil, err
		}
		_, err := r.write("remote", "remove", q.Name)
		return Result{Message: "Removed remote " + q.Name + "."}, err
	},
	"setUser": func(r *Repo, q Req) (any, error) {
		if strings.TrimSpace(q.Name) == "" || strings.TrimSpace(q.Email) == "" {
			return nil, errors.New("Enter both a name and an email.")
		}
		if _, err := r.write("config", "user.name", q.Name); err != nil {
			return nil, err
		}
		_, err := r.write("config", "user.email", q.Email)
		return Result{Message: "Saved for this repository."}, err
	},
}

func (r *Repo) checkNewName(name string) error {
	if checkRef(name) != nil {
		return errors.New("Enter a branch name.")
	}
	if _, err := r.read("check-ref-format", "--branch", name); err != nil {
		return fmt.Errorf("%q cannot be a branch name. Use letters, numbers, - and /, without spaces.", name)
	}
	return nil
}

func hunkOp(r *Repo, q Req) (any, error) {
	raw, err := r.rawDiff(q)
	if err != nil {
		return nil, err
	}
	head, hunks := splitHunks(raw)
	for _, h := range hunks {
		if hunkID(h) != q.Hunk {
			continue
		}
		args := []string{"apply", "--whitespace=nowarn"}
		switch {
		case q.Mode == "stage" && q.Kind == "unstaged":
			args = append(args, "--cached")
		case q.Mode == "unstage" && q.Kind == "staged":
			args = append(args, "--cached", "--reverse")
		case q.Mode == "discard" && q.Kind == "unstaged":
			args = append(args, "--reverse")
		default:
			return nil, errors.New("That is not possible for this change.")
		}
		_, err := r.writeIn(append(bytes.Clone(head), h...), nil, append(args, "-")...)
		return Result{}, err
	}
	return nil, errors.New("The file changed since this was shown. It has been refreshed, so please try again.")
}

func (r *Repo) replay(cmd, label, msg, ref string) (any, error) {
	if err := checkRef(ref); err != nil {
		return nil, err
	}
	args := []string{cmd}
	if cmd == "revert" {
		args = append(args, "--no-edit")
	}
	if r.readStr("rev-parse", "-q", "--verify", ref+"^2") != "" {
		args = append(args, "-m", "1") // a merge: replay it relative to the branch it was merged into
	}
	err := r.record(undoEntry{Label: label + " " + short(ref), Kind: "keep"}, func() error { _, err := r.write(append(args, ref)...); return err })
	if err != nil && r.busy() && !r.hasConflicts() {
		// Nothing left to apply: the change is already here. Do not leave a half-open operation.
		_, _ = r.write(cmd, "--abort")
		r.pending = nil
		return Result{Message: "Nothing to do. This branch already has that change."}, nil
	}
	return r.settle(err, msg)
}

func (r *Repo) stashOp(cmd, msg string, q Req) (any, error) {
	// Positions shift when a stash is added elsewhere, so find it by its id.
	for i, sha := range strings.Fields(r.readStr("stash", "list", "--format=%H")) {
		if sha != q.Ref {
			continue
		}
		_, err := r.write("stash", cmd, fmt.Sprintf("stash@{%d}", i))
		if cmd == "pop" && err != nil && r.hasConflicts() {
			return Result{Message: "The stash conflicts with your files. Choose what to keep. The stash is still saved.", Conflict: true}, nil
		}
		return r.settle(err, msg)
	}
	return nil, errors.New("That stash no longer exists.")
}

func pushOp(r *Repo, q Req) (any, error) {
	b := r.snap().branch
	if b == "" {
		return nil, errors.New("You are not on a branch. Create one first, then push it.")
	}
	remote, merge := r.readStr("config", "branch."+b+".remote"), r.readStr("config", "branch."+b+".merge")
	args := []string{"push"}
	if q.Force { // refuses if someone else pushed work you have not seen
		args = append(args, "--force-with-lease", "--force-if-includes")
	}
	// Never push to a branch with a different name just because it was the starting point.
	if remote == "" || remote == "." || merge != "refs/heads/"+b {
		if remote == "" || remote == "." {
			remote = q.Remote
		}
		if remote == "" {
			rs := strings.Fields(r.readStr("remote"))
			if len(rs) == 0 {
				return nil, errors.New("This repository has no remote yet. Add one in the sidebar under Remotes.")
			}
			remote = rs[0]
			for _, n := range rs {
				if n == "origin" {
					remote = n
				}
			}
		}
		args = append(args, "-u")
	}
	if err := checkRef(remote); err != nil {
		return nil, err
	}
	_, err := r.write(append(args, remote, "refs/heads/"+b+":refs/heads/"+b)...)
	return Result{Message: "Pushed " + b + " to " + remote + "."}, err
}

func opAction(r *Repo, q Req) (any, error) {
	var kind string
	switch {
	case r.hasFile("rebase-merge") || r.hasFile("rebase-apply"):
		kind = "rebase"
	case r.hasFile("MERGE_HEAD"):
		kind = "merge"
	case r.hasFile("CHERRY_PICK_HEAD"):
		kind = "cherry-pick"
	case r.hasFile("REVERT_HEAD"):
		kind = "revert"
	case q.Mode == "abort" && r.hasConflicts():
		_, err := r.write("reset", "--merge")
		return Result{Message: "Cancelled."}, err
	default:
		return nil, errors.New("Nothing is in progress.")
	}
	switch q.Mode {
	case "abort":
		_, err := r.write(kind, "--abort")
		if err == nil {
			r.pending = nil
		}
		return Result{Message: "Cancelled. Everything is back as it was."}, err
	case "continue":
		if r.hasConflicts() {
			return nil, errors.New("Some files still have conflicts. Resolve them first.")
		}
	case "skip":
		if kind == "merge" {
			return nil, errors.New("A merge cannot be skipped. Cancel it instead.")
		}
	default:
		return nil, errors.New("Unknown action.")
	}
	_, err := r.write(kind, "--"+q.Mode)
	if err != nil && q.Mode == "continue" && kind != "merge" && r.busy() && !r.hasConflicts() && r.readStr("status", "--porcelain", "-uno") == "" {
		_, err = r.write(kind, "--skip") // the resolution left nothing to commit
	}
	if !r.busy() {
		if p := r.pending; p != nil {
			p.After = r.snap()
			if p.After != p.Before {
				r.push(*p)
			}
			r.pending = nil
		}
	}
	return r.settle(err, map[string]string{"merge": "Merge finished.", "rebase": "Rebase finished.", "cherry-pick": "Cherry-pick finished.", "revert": "Revert finished."}[kind])
}

type Step struct {
	Action  string `json:"action"`
	Sha     string `json:"sha"`
	Message string `json:"message"`
}

func rebaseInteractive(r *Repo, q Req) (any, error) {
	if err := checkRef(q.Head); err != nil {
		return nil, err
	}
	if r.snap().head != q.Head {
		return nil, errors.New("The branch changed since you opened this. Please reopen it.")
	}
	rng, base := "HEAD", "--root"
	if q.Ref != "" {
		if err := checkRef(q.Ref); err != nil {
			return nil, err
		}
		rng, base = q.Ref+"..HEAD", q.Ref
	}
	if n := r.readStr("rev-list", "--count", "--merges", rng, "--"); n != "0" {
		return nil, errors.New("These commits include a merge, and editing them would flatten it. Start from a commit after the merge.")
	}
	want := map[string]bool{}
	for _, s := range strings.Fields(r.readStr("rev-list", rng, "--")) {
		want[s] = true
	}
	if len(want) != len(q.Steps) {
		return nil, errors.New("The list of commits is out of date. Please reopen it.")
	}
	dir := filepath.Join(r.GitDir, "twig-messages")
	_ = os.RemoveAll(dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	sq := func(s string) string { return "'" + strings.ReplaceAll(filepath.ToSlash(s), "'", `'\''`) + "'" }
	var todo strings.Builder
	kept := false
	for i, s := range q.Steps {
		if !want[s.Sha] {
			return nil, errors.New("The list of commits is out of date. Please reopen it.")
		}
		delete(want, s.Sha)
		switch s.Action {
		case "pick", "reword", "drop":
		case "squash", "fixup":
			if !kept {
				return nil, errors.New("The oldest commit you keep has nothing before it to combine with.")
			}
		default:
			return nil, errors.New("Unknown action.")
		}
		kept = kept || s.Action != "drop"
		if s.Action != "reword" {
			fmt.Fprintf(&todo, "%s %s\n", s.Action, s.Sha)
			continue
		}
		if strings.TrimSpace(s.Message) == "" {
			return nil, errors.New("A commit message cannot be empty.")
		}
		f := filepath.Join(dir, strconv.Itoa(i))
		if err := os.WriteFile(f, []byte(s.Message), 0o600); err != nil {
			return nil, err
		}
		// Only the message changes, so hooks that check content do not run again.
		fmt.Fprintf(&todo, "pick %s\nexec git commit --amend --no-verify -q -F %s\n", s.Sha, sq(f))
	}
	if !kept {
		return nil, errors.New("This would remove every commit. Keep at least one.")
	}
	plan := filepath.Join(dir, "todo")
	if err := os.WriteFile(plan, []byte(todo.String()), 0o600); err != nil {
		return nil, err
	}
	args := []string{"-c", "rebase.autoSquash=false", "-c", "rebase.updateRefs=false", "rebase", "-i"}
	if q.Autostash {
		args = append(args, "--autostash")
	}
	err := r.record(undoEntry{Label: "Edit commits", Kind: "keep"}, func() error {
		_, err := r.writeIn(nil, []string{"GIT_SEQUENCE_EDITOR=cp " + sq(plan)}, append(args, base)...)
		return err
	})
	return r.settle(err, "Commits updated.")
}

func (r *Repo) undoLast() (any, error) {
	if len(r.undo) == 0 {
		return nil, errors.New("Nothing to undo.")
	}
	u := r.undo[len(r.undo)-1]
	if now := r.snap(); !u.valid(now.head, now.branch) || r.busy() {
		return nil, errors.New("The repository has changed since then, so this can no longer be undone safely.")
	}
	var err error
	back := func() error {
		if u.Before.branch != "" {
			_, e := r.write("checkout", u.Before.branch, "--")
			return e
		}
		_, e := r.write("checkout", "--detach", u.Before.head, "--")
		return e
	}
	switch u.Kind {
	case "soft", "mixed", "keep":
		if u.Before.head == "" { // the very first commit
			_, err = r.write("update-ref", "-d", "HEAD")
		} else {
			_, err = r.write("reset", "-q", "--"+u.Kind, u.Before.head, "--")
		}
	case "switch":
		err = back()
	case "newbranch":
		if u.Before.head == "" {
			_, err = r.write("symbolic-ref", "HEAD", "refs/heads/"+u.Before.branch)
		} else if err = back(); err == nil {
			_, err = r.write("branch", "-D", "--", u.Name)
		}
	case "delbranch":
		if _, err = r.write("branch", "--no-track", u.Name, u.Sha); err == nil && u.Remote != "" {
			_, _ = r.write("config", "branch."+u.Name+".remote", u.Remote)
			_, _ = r.write("config", "branch."+u.Name+".merge", u.Merge)
		}
	}
	if err != nil {
		return nil, err
	}
	r.undo = r.undo[:len(r.undo)-1]
	return Result{Message: "Undone: " + u.Label + "."}, nil
}
