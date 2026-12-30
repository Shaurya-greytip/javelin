# Workbench Internals

The workbench (`workbench.go`, `web/workbench.{html,css,js}`) is what `javelin` serves when started without a target. It is a supervisor and reverse proxy, not a multi-workspace server: every directory or pull request it opens runs as a separate child Javelin.

## Why child processes

`Server` is built around a single workspace: one `Index`, `lspManager`, `agentManager`, `prSession`, `GitWatcher` and `diffBase`, all fixed in `main()`. Rather than threading a workspace ID through every handler, the workbench re-runs the Javelin binary per workspace. Each child keeps Javelin's single-workspace performance, a crashing or memory-hungry language server only takes down its own child, and stopping a child frees everything it held.

```mermaid
flowchart LR
    Browser -->|"/ , /api/wb/*, /static/*"| WB["workbench (bare javelin)"]
    Browser -->|"/w/&lt;id&gt;/*"| WB
    WB -->|"reverse proxy, Host kept"| C1["child javelin -base-path /w/a1b2…/"]
    WB -->|"reverse proxy, Host kept"| C2["child javelin -base-path /w/c3d4…/ &lt;pr-url&gt;"]
    WB <-->|"read-modify-write"| Store[("workbench.json")]
```

## Children

`workbench.start` runs:

```
javelin [passed-on flags] -workbench-child -host 127.0.0.1 -port 0 -no-open -no-update -no-color -base-path <wb>/w/<id>/ <dir | pr-url>
```

- **Readiness.** With `-workbench-child`, `main` prints `javelin-ready <addr>` once it is listening. The workbench reads child output through `lineWriter`, which also drops spinner frames (`\r`), and keeps the last 20 lines; `wbChild.failure` reports the last `px0: …` line as the error.
- **Lifetime.** The workbench holds the child's stdin. The child treats EOF on stdin as SIGTERM and shuts down the normal way, which removes PR worktrees and stops language servers. This works if the workbench is stopped, crashes or is killed, on every platform. `stop` closes stdin and kills the child after 5 seconds. `cmd.WaitDelay` keeps a grandchild holding the output pipes from blocking `Wait`.
- **States.** `starting` → `running` → `stopped`, or `failed` if the child exits before it is ready or takes longer than `wbStartTimeout` (3 minutes; a PR may clone a large repository). Live state is kept only in memory and never written to `workbench.json`.
- **Idle stop.** The proxy counts requests in flight per child; an open tab always holds an event stream. `reapIdle` stops children with none in flight for `wbIdleAfter` (30 minutes). A child stopped this way is `rested`: the next request from a page that still shows it starts it again and waits (`wake`), while one stopped by the user answers 503.
- **PR clones.** `checkoutPR` makes a worktree when its working directory is a clone of the PR's repository, so the workbench starts every PR child in one (see below). Before the child is launched, `run` resolves the clone, or makes one, while the state is `starting` and `progress` says what it is waiting on. `stop` cancels this through `wbChild.ctx`.

## PR clones ([`workbench.go`](../../workbench.go))

Every PR is a worktree of one local clone per repository; nothing is cloned per PR.

- **Matching.** `findPRRemote(dir, owner, repo)` (pr.go) returns the clone's top level and the name of the remote that points at the repository. It checks `origin` first, then `upstream` (a fork), then any other remote. `remoteMatchesRepo` compares the parsed `owner/repo` of https, ssh and scp-style URLs exactly, ignoring case. The old check, a substring test on `origin`, matched `javelin` against `javelin-docs`. `checkoutPR`, `computeDiffBase` and `Pull` fetch from that remote rather than assuming `origin`. An empty remote name still means `origin`.
- **Finding.** `findClone` tries `knownClone` first: the clone remembered in `workbench.json` (`clones`, keyed by lowercased `owner/repo`), then the recorded directories, then the workbench's cwd. Failing that, `scanForClone` searches the usual code folders under home and the parents of recorded directories, breadth-first, three levels deep. It skips hidden and dependency folders, looks at no more than 20,000 entries and gives up after 1.5 seconds, and it only considers folders named like the repository that hold a `.git`. A clone found this way is remembered.
- **Asking.** `/api/wb/open` checks for a clone before it records a PR. With none, it returns `{needClone, repo, managed}` and the page asks. The next request passes `clone`, either a folder (verified with `cloneOf`, then remembered) or `"managed"`.
- **Javelin's own clone.** `makeClone` clones once into `<state>/repos/<owner>/<repo>`, as a partial clone (`--filter=blob:none`) with no checkout of its own. It clones into a sibling temp folder and renames it into place, so an interrupted clone never looks finished. A per-repository mutex keeps two PRs opened together from cloning twice.
- **Progress.** `runGit` ([`git_progress.go`](../../git_progress.go)) turns the lines git redraws into plain words. A child passes them on as `javelin-progress <text>` lines, and each one restarts the time it has to become ready. `addPRWorktree` downloads the missing file contents first (`fetchMissingFiles`), then checks out, because `git worktree add` alone does both without reporting. `stop` ends the running git and removes the unfinished worktree.
- **Credentials.** `gitLocalThenTokenProgress` runs the head fetch and the checkout with the clone's own git credentials first, and with the GitHub token only if that fails. A partial clone fetches file contents at this point, which a private repository's token covers. A user's clone may have broader access than the token, so its credentials go first.
- **Reopening.** A recent PR reopened from its holding page whose clone has disappeared fails with `errNoClone`. The holding page then offers **Choose a clone**, which links to the workbench with `?open=<url>`.
- **CLI.** `main` passes `knownClone`'s result (memory and recorded directories, no scan) to `checkoutPR` when `javelin <pr-url>` runs outside a matching clone.

## Proxy

`/w/<id>/…` goes to the child's `httputil.ReverseProxy`, which has `FlushInterval: -1` so event streams are not buffered. The proxy keeps the browser's `Host` header (`pr.Out.Host = pr.In.Host`), so the child's `localPost` check, which compares `Host` with `Origin`, still passes. The child serves under its own base path, and its `/api/meta` reports `workbench`, the workbench's base path. The frontend uses it for the back link and to send **Git: Open Pull Request…** to `/api/wb/open` instead of `/api/pr/launch`.

If the child is not running, a GET of the workspace page itself (`/w/<id>/`) starts it and returns a holding page. The page (`web/holding.js`) polls `/api/wb/progress`, which never starts anything, and changes its text in place. It loads the workspace once the child is ready, or shows the error. Other paths return 503. This is why a bookmarked or reloaded workspace reopens, and why the workbench page can use plain links for known items.

## Page

`web/workbench.html` is driven by `web/src/workbench.js`, a second bundle entry in `scripts/build-web.js` (output `web/workbench.js`, gitignored like `app.js`). It imports `state.js`, `theme.js`, `metricsview.js`, `workbenchtabs.js` and `workbenchservices.js`. Every module of a bundle ends up in one scope, so top-level names must be unique across them. `metricsview.js` holds the status bar's metrics chip and menu, moved out of `status.js` so both pages share them. The menu lists `parts` when a payload has them. The workbench's `/api/metrics` sums its own process with each running child's `/api/metrics`, fetched directly rather than through the proxy so the polling does not count against idle stop, and returns the parts for the menu. `/api/settings` on the workbench only accepts `workbench.colorTheme`, which `theme.js`'s `setTheme` posts. `/api/wb/complete?q=` lists folders whose names start with `q`'s last path element (case-insensitive), spelled the way `q` spells its parent (`~/`, relative) so the input does not jump.

### Picking folders

The page lists no folder until the user asks. `pick()` in `workbench.js` posts to the Mac app's `pick` message handler, which shows an `NSOpenPanel` and answers through `window.px0Picked(what, path)`. In a browser it shows the **Browse** panel instead.

macOS asks the user once for each guarded folder an app looks into, and even checking for `~/Music/.git` counts. `askFirst` names those folders: Music, Pictures, Movies, Library, Desktop, Documents and Downloads in the home folder. `/api/wb/browse` and `/api/wb/complete` list them without the `git` check, and `scanForClone` does not enter them unless a recorded project is there. Any new code that walks the home folder must check `askFirst` too.

Two more rules keep a launch quiet. `tooWide` refuses the home folder as a project and drops it from saved lists. Whether a project can be run is saved with it (`runs`), so listing projects in a guarded folder does not look inside them.

macOS remembers permissions by an app's signature. `mac/build.sh` therefore signs with a fixed requirement, the bundle identifier, so that a rebuilt app keeps them. Any local app signed with the same identifier would share them.

## Project tabs ([`workbenchtabs.js`](../../web/src/workbenchtabs.js))

Each tab is a project with a current view, and each view that has been shown is an `<iframe>` that stays loaded while hidden. **Code** frames `/w/<id>/`, whose `frame-ancestors` the proxy relaxes from `'none'` to `'self'`. **App** is not a frame but the page's own log view.

The open tabs are saved under `px0:workbench-tabs`: in `localStorage` in the Mac app, where the single window outlives a launch, and in `sessionStorage` in a browser, where each window has its own. Closing a tab stops its workspace. A framed workspace reaches the page through `px0OpenTab`, and the Mac app through `px0CloseTab` and `px0QuitWarning`.

## Git view ([`workbench_git.go`](../../workbench_git.go))

`/api/wb/git` starts Twig for the project (`twig -app -port 0 <dir>`) and returns a port and an access token. Twig refuses to be framed, so it is served through a second local port. That proxy lets only the workbench's own origin frame it, and checks `Host` itself, because Twig sees a rewritten one. Twig exits when its stdin closes, so it cannot outlive px0.

## Running apps ([`workbench_run.go`](../../workbench_run.go))

- **What to run.** `bootModules` looks for `@SpringBootApplication` under `src/main` of each module. None or several is an error that says so. `runCommand` then builds a `spring-boot:run` or `--no-daemon bootRun` command from the project's wrapper, or the installed tool.
- **Which JDK.** Gradle gets the newest JDK its version supports (`gradleJDK`). Maven gets the oldest one new enough for the `pom.xml` (`mavenJDK`), since compiler plugins such as Lombok tend to break on the newest.
- **State.** The port, readiness and the reason for a failure are read from the output. The last 3,000 lines are kept in memory.
- **Stopping.** An app runs in its own process group (`procgroup_*.go`). Stopping sends SIGTERM to the group, then SIGKILL after 10 seconds. On Windows the process tree is killed.

### Any command ([`workbench_command.go`](../../workbench_command.go))

`wbItem.Run` holds the user's command, stop command and port. A command runs through `/bin/sh -c` (`cmd /C` on Windows) in its own process group.

- **Following.** `follow` checks twice a second. While the command runs, or anything is left in its group, that is the app. If a user's command ended well and its group is empty, the port decides, and without one the stop command does: the app counts as running until it is used. With neither, the app is `stopped` with a message.
- **Port.** `groupPort` asks `lsof` for what the group listens on, and takes the lowest port that is not the debugger's or a temporary one. Without `lsof` the port has to be given.
- **Output** goes through a pipe that Javelin owns. `os/exec` would close its own pipe when the script ends, and kill a background app at its next write.
- **Input** stays open for user commands and sbt, since Play stops when it ends.
- **Stopping.** The stop command first, then SIGTERM to the group, then SIGKILL. Nothing outside the group is ever signalled: whatever holds the port could be Docker itself. `stop` returns an error if the app is still up.
- **Suggestions.** `suggestRuns` reads the project only when the settings are opened. It offers commands; nothing runs until the user picks one.

## Services ([`workbench_services.go`](../../workbench_services.go))

Nothing about services is stored or configured. `/api/wb/services` runs `brew services list --json` and `docker ps --all` side by side. The tools are looked up on every call, first on the `PATH` and then in their usual places, so one installed later is found.

`/api/wb/services/action` accepts only `start`, `stop` and `restart`, and only for services in a list it has just fetched, so no other text reaches a command line. The exception is `start-engine`, which opens the Docker app. An action continues if the page is closed, for up to 90 seconds.

## Mac app ([`mac/`](../../mac/), [`desktop.go`](../../desktop.go))

`Javelin.app` is a Swift window around the system's `WKWebView`. It starts the bundled `javelin -desktop` and loads the address that it prints as `javelin-ready <url>`.

- `-desktop` asks for port 7717 first. Web storage is kept per address, so a fixed port is how the saved tabs are found again.
- Apps opened from Finder get a bare environment, so `refreshEnv` runs your login shell with its startup files and takes its environment. This happens at launch, which waits at most 4 seconds for it, and again on every **Start** of an app. The user's own commands run in the login shell itself (`userCommand`), because its functions and aliases cannot be passed on.
- Javelin exits when its stdin closes, which also covers the app crashing.
- The app's end of its output closes at the same moment. `surviveClosedOutput` keeps the next write from killing it before it has stopped the running apps and workspaces.
- `make app` signs the app for this Mac only. It is not notarized.

## Item IDs

`wbItemID` is the first 6 bytes, as hex, of the SHA-256 of the kind plus a key: the cleaned absolute path for a directory, or the lowercased `provider/owner/repo#n` for a pull request. The ID is stable, so `/w/<id>/` is stable. A PR's review drafts are saved in a session file named after the same ID (`prSessionFilePath`), so they survive a reopen, from the workbench or from `javelin <pr-url>`, even though each opening checks the PR out into a new temporary directory.

## Store

`wbStore` keeps nothing in memory. Each change re-reads `workbench.json`, applies the change, trims the list (pinned entries plus the 50 most recent) and writes it back atomically (temp file + rename). A plain `javelin <dir>` or `javelin <pr-url>` records itself through `recordRecent`, so the workbench must not overwrite entries it never loaded. An unparseable file is renamed to `workbench.json.bad` rather than overwritten.

An item added by `/api/wb/open` that fails before its child is ready is removed again (`forget`), so a mistyped URL does not stay in the list. The holding page still shows the error from the in-memory child.

## Single instance

`workbench.lock`, next to `workbench.json`, records the workbench's PID and loopback URL. A second bare `javelin` pings `/api/wb/ping` there and opens the browser on the existing workbench if it answers. Only the process that wrote the lock removes it.

## Security

`/api/wb/browse` and `/api/wb/complete` list folders anywhere on disk, and `/api/wb/open` can start a workspace on any of them. Requests that change anything go through `localPost`: POST only, with a `Host` that is an IP address or localhost, and an `Origin` that matches it. GET requests for state and folder listings, and requests to start a workspace, go through `trustedGet`, which applies the same `Host` check against DNS rebinding. Children bind only to 127.0.0.1 and can be reached only through the proxy. Requests that run apps or services, or read their logs, also go through `localRunner`, which refuses any client that is not on this computer. When bound to a non-loopback address, the workbench prints a warning that anyone who can reach it can browse the machine.

## Files from px0 ([`migrate.go`](../../migrate.go))

Before the rename, everything was in `~/.px0`. `carryOverPx0` runs first in `main` and, if `~/.javelin` has no settings or project list yet, copies the settings, project list, themes and threads. Downloaded repositories are moved, and their remembered paths corrected. Java indexes and caches are left behind and built again. The same applies to `px0` folders under `$XDG_CONFIG_HOME` and `$XDG_STATE_HOME`.
