# Workbench

The workbench is Javelin's main window. It lists your projects, opens them as tabs, runs their apps, and controls Homebrew services and Docker containers. The Mac app opens it, and so does running `javelin` with no arguments.

---

## Open a project

Javelin opens on your project list, with the tabs you had open last time. It looks inside a folder only after you choose it. Your home folder, and Music, Pictures, Movies and Library, cannot be opened as projects.

- **Open…** picks a project folder. The Mac app shows the Mac's folder picker, also in **File > Open…**. In a browser, a **Browse** panel appears instead.
- **Add projects…** picks a folder and adds every Maven and Gradle project directly inside it to the list, without opening them.
- **Type a path or paste a pull request URL** in the box at the top and press Enter. Paths can be absolute, relative to the folder Javelin was started in, or start with `~`. A path to a file opens its repository.
- **Complete a path.** Matching folders are listed as you type, with a `git` tag on repositories. **Tab** completes the highlighted folder, **↑/↓** choose, **Enter** opens and **Esc** closes the list. Type a leading dot to list hidden folders.
- **Open \<folder\>**, at the top of **Projects**, opens the folder you ran `javelin` in. It is hidden when that is your home folder.

## Project list

**Projects** lists the folders and pull requests you have opened or added, most recent first. Click a row to open it as a tab. `Cmd/Ctrl`-click opens it in a separate browser tab.

Hover over a row for more:

| Button | Effect |
| :--- | :--- |
| ☆ / ★ | Pin to the top of the list, or unpin. Pinned projects are never dropped. |
| ■ | Close the workspace and free its memory. Opening it again restarts it. |
| ✕ | Close it and remove it from the list. Nothing is deleted from disk. |

The list keeps 50 unpinned projects. A project that is starting or has failed says so on its row; hover over the label for the error.

## Project tabs

Each open project is a tab with up to three views:

| View | Shows |
| :--- | :--- |
| **Code** | The project's files, search, diffs and navigation. |
| **Git** | Twig, a small Git client in [`twig/`](../../twig/). |
| **App** | Start, stop and the live log of the project's Spring Boot app. |

- `Cmd/Ctrl+Alt+]` and `Cmd/Ctrl+Alt+[` switch tabs.
- Closing a tab stops that workspace. A running app keeps running.
- A view loads the first time you show it.
- Pull requests have only the **Code** view.

Javelin looks for Twig in this order: the `JAVELIN_TWIG` environment variable, your `PATH`, the `twig` folder in the Javelin repository (or beside it), inside `Javelin.app`, then `Twig.app` in Applications. Without Twig, the **Git** view says so and the rest works.

## Run apps

Every project can be run without opening it. Once the app is up, its row shows the port, and **Visit** opens it.

| Project | What **Start** runs |
| :--- | :--- |
| Spring Boot with Maven or Gradle | `spring-boot:run` or `bootRun` |
| sbt (a `build.sbt` file) | `sbt run`, or the project's own `./sbt` |
| Anything else | The command you give. The button is **Set up run** until then |

### Use your own command

Click **⚙** in the project's row, or **Run settings…** in its App view. This works for every project, including ones Javelin can run by itself.

- **Run command:** what you would type in a terminal, from the project's folder. Options and variables work: `./cougar.sh start`, `sbt "api/run 9001"`, `SPRING_PROFILES_ACTIVE=dev ./mvnw spring-boot:run`. If the project has scripts, Javelin lists them to pick from, but it never runs one that you did not choose.
- **Stop command** (optional): for example `./cougar.sh stop`. You need it if the app keeps running after the run command ends.
- **Port** (optional): tells Javelin when the app is up. It usually finds the port by itself. Give it if the app runs in Docker or as a background service, or uses several ports.

The settings are saved in Javelin on your computer, not in the project.

### When the start script ends but the app keeps running

| What the script does | What Javelin needs |
| :--- | :--- |
| Stays open while the app runs | Nothing more |
| Starts the app in the background with `&` or `nohup` | Usually nothing more |
| Hands the app over completely, for example to a service or `docker compose up -d` | A stop command and the port |

If Javelin cannot tell whether the app is still running, it says so.

### Good to know

- Maven and Gradle projects need their own wrapper, or the tool on your `PATH`.
- For Spring Boot, Javelin picks the JDK. Gradle gets the newest installed one its version supports. Maven gets the oldest one that is new enough for the project. Your own commands and sbt use your `JAVA_HOME`.
- In the Mac app, every **Start** loads your shell's startup files first, such as `~/.zshrc`, or `~/.bash_profile` and `~/.bashrc` if your login shell is bash. Apps get the same `PATH` and variables as in a new terminal, including tools from SDKMAN, nvm or conda. Your own commands run in that shell (zsh or bash), so aliases and functions work too, such as `sdk use java 17.0.12-oracle && ./gradlew bootRun`.
- When you start Javelin from a terminal, apps inherit that terminal's environment. For example, `SPRING_PROFILES_ACTIVE=dev javelin` applies to all of them.
- If a project contains several applications, give the command for one, or add its folder as a project.
- If an app fails to start, its row gives the reason and **Log** has the rest.
- Quitting Javelin stops every app it started. The exception is an app that a script handed over completely and that has no stop command.

## Services

**Services** lists your Homebrew services and Docker containers, with **Start**, **Stop**, **Restart** and **Log**. There is nothing to configure: the list is what `brew services list` and `docker ps --all` report, and the buttons run the matching commands.

- **Homebrew:** starting a service also makes it start when you log in, and stopping it ends that. This is how `brew services` works.
- **Docker Compose:** containers of one project are grouped, with **Start all** and **Stop all**. A project appears once `docker compose up` has created its containers.
- **Docker is off:** **Start Docker** opens the Docker app (macOS).
- The list refreshes every 30 seconds. **Refresh** does it now.

Quitting Javelin does not stop services.

## Mac app

`make app` builds `dist/Javelin.app`, which shows the workbench in its own window with the tabs in the title bar. It uses the web view built into macOS, so there is no browser to install or bundle.

- `Cmd+W` closes the project tab, or the window when no project is open.
- Your tabs come back the next time you open the app.
- Links to other sites open in your browser.
- Javelin runs only while the window is open. If quitting would stop an app or lose unsaved changes, it asks first.
- macOS may ask for access to your Desktop, Documents or Downloads folder if a project on your list is there. Javelin has no use for your music, photos or movies, so choose **Don't Allow** if it ever asks for those.

## Pull requests

A pull request opens as a `git worktree` of your local clone: a separate checkout that shares the clone's history. It is checked out again each time you open it, so it is current, and removed when the workspace closes. Your clone's branch and files are not touched. Unsubmitted review drafts are kept.

The first time you open a pull request of a repository, Javelin looks for the clone in this order:

1. A clone you used for that repository before.
2. Your listed folders, and the folder Javelin was started in.
3. A quick scan of the usual code folders in your home directory (`~/workspace`, `~/code`, `~/src`, `~/projects`, `~/dev`, `~/repos`, `~/go/src/github.com` and others) and the folders around your listed ones. It takes at most 1.5 seconds. On a Mac, it enters Desktop, Documents and Downloads only if a listed project is there.

A clone matches when any of its remotes points at the repository. Javelin remembers it for later pull requests, including ones opened with `javelin <pr-url>`.

If there is no clone, the page asks. Give the path of yours and press **Use this clone**, or pick it with **Choose…**. Or press **Let Javelin clone it**, which makes one partial clone in `~/.javelin/repos/<owner>/<repo>` and reuses it.

While a pull request opens, its tab shows what is being downloaded and how far it is. A large repository can take several minutes the first time. You can use other tabs meanwhile. **Cancel**, or closing the tab, stops it.

If a pull request cannot be opened, the page explains why and leaves it off the list.

## Keyboard shortcuts

| Shortcut | Where | Action |
| :--- | :--- | :--- |
| `/` | Project list | Go to the path box |
| `Tab` | Path box | Complete the highlighted folder |
| `↑` / `↓` | Path box | Choose a folder |
| `Enter` | Path box | Open the path, URL or highlighted folder |
| `Esc` | Path box, theme list | Close the list; a previewed theme is undone |
| `Cmd/Ctrl+Click` | Project row | Open in a separate browser tab |
| `Cmd/Ctrl+Alt+]` / `[` | Anywhere | Next or previous tab |
| `Cmd+W` | Mac app | Close the tab |

## Status bar and themes

The bottom bar shows the version, how many workspaces are running, and their combined CPU and memory. Click the CPU and memory figures for a breakdown. The palette button lists the themes: arrow keys preview one, Enter keeps it and Esc undoes it. Workspaces use the same theme.

## Memory

Each workspace is its own javelin process, with its own index and language servers. A workspace nobody has open is stopped after 30 minutes and restarts when you open it again. Quitting the workbench stops them all and removes their pull request checkouts.

If a workbench is already running, a second `javelin` opens that one instead.

## Security

On the default address, `127.0.0.1`, only this computer can reach the workbench. With `-host 0.0.0.0`, anyone who can reach the address can list the computer's folders and open any that javelin can read, for reading and editing. Javelin prints a warning when you do this. Use it only on networks you trust.

Apps and services can be controlled, and their logs read, only from the computer Javelin runs on.

## Where things are kept

The project list and remembered clones are in `workbench.json`, in `$XDG_STATE_HOME/javelin/` if that variable is set and `~/.javelin/` otherwise. Clones Javelin makes are in `repos/` beside it. Inside your repositories, Javelin adds only the temporary worktree entries and `refs/javelin/*` refs that pull requests need.

## Flags

`-no-lsp`, `-no-git`, `-no-agent`, `-no-telemetry` and `-agent` apply to every workspace the workbench opens. `-host`, `-port`, `-base-path` and `-no-open` apply to the workbench itself. To open a folder without the workbench, run `javelin <folder>`.

For how it works inside, see [Workbench Internals](../internals/workbench.md).
