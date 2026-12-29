# Twig

A small, friendly Git client. See your history as a graph, read diffs, browse files, and branch, merge and rebase with a preview of what will happen.

It drives the `git` you already have, so your config, hooks, SSH keys and credential helpers keep working. There is no account and no telemetry. The app is about 7 MB.

## Run it

```bash
./build.sh
```

Then on a Mac:

```bash
open dist/Twig.app
```

Or on any system, in your browser:

```bash
./twig ~/path/to/repo
```

You need Git (2.38 or newer for conflict previews) and Go 1.24 or newer to build. The Mac app also needs Apple's command line tools.

## What it does

- **History:** commit graph with branches, tags and remotes, plus search by message, author or commit ID.
- **Changes:** stage, unstage or discard whole files or single sections. Commit, or update the last commit.
- **Diffs:** unified or side by side, with changed words highlighted.
- **Files:** the file tree now or at any commit, with contents, history and who last changed each line.
- **Branches:** create, switch, rename, delete and compare. Drag one branch onto another to merge or rebase.
- **Merge and rebase:** shows how many commits move and which files will conflict before you start.
- **Conflicts:** pick a side, keep both, or edit by hand. You can cancel at any point.
- **Edit commits:** reorder, reword, combine or remove (interactive rebase).
- **Also:** cherry-pick, revert, reset, tags, stashes, remotes, fetch, pull, push and force push with lease.
- **Undo** for commits, merges, rebases, resets, pulls, and creating, switching or deleting branches.
- **Activity** lists every Git command it ran to change your repository.

| Shortcut | Action |
|---|---|
| Cmd/Ctrl+K | Do anything |
| Cmd/Ctrl+F | Search commits |
| Cmd/Ctrl+Enter | Commit |
| Cmd/Ctrl+Z | Undo the last Git action |
| Esc | Close the open file |

## Limits

- Undo lasts until you close Twig or change the repository some other way. It never brings back discarded, uncommitted edits.
- You stage sections, not single lines.
- Images and other binary files are listed but not previewed.
- Sign-in prompts are not shown. Set up your SSH key or credential helper in a terminal first.

## Code

| File | Purpose |
|---|---|
| `git.go` | Runs Git, checks paths and names |
| `read.go` | Queries: status, log, diff, blame, previews |
| `ops.go` | Everything that changes a repository, and undo |
| `server.go` | Local server, access checks, plain-language errors |
| `web/` | Interface in plain JavaScript, with no build step |
| `mac/` | Native macOS window |

The server listens on 127.0.0.1 only and refuses requests without a secret created at each start. Run the tests with `go test ./...`.
