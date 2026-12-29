# Language Server Protocol (LSP) & Code Intelligence

Javelin includes an integrated Language Server Protocol (LSP) client that brings IDE-grade semantic code intelligence to your browser. It provides instant Go to Definition (`F12`), Find References (`Shift+F12`), interactive Call Trails (`Alt+Shift+H`), and rich Hover documentation cards.

---

## Overview & Core Purpose

Navigating unfamiliar codebases often requires tracing types, following abstraction layers, and exploring how classes and functions interconnect. Pure text searching or regex heuristics can struggle when symbols share common names across different modules or packages.

Javelin connects to official language servers already installed on your system (such as `gopls`, `jdtls`, `rust-analyzer`, `typescript-language-server`, `pyright`, and `clangd`). It operates without background indexing drag: language servers are spawned lazily on-demand upon your first semantic action. If no language server is installed, Javelin automatically falls back to high-speed regex-based outlines and text searches without breaking your flow.

---

## Key Capabilities

- **Go to Definition (`F12`, `Cmd/Ctrl+Click`)**: Jump directly to where any function, struct, interface, type, or variable is defined. If the definition lives in a different file or an external standard library module, Javelin opens the file seamlessly and positions the cursor at the declaration line.
- **Find All References (`Shift+F12`, `Alt+U`)**: Discover every location across the workspace where a symbol is referenced, called, or implemented. Results are organized by file in the right-hand Inspector pane, complete with line numbers and preview snippets.
- **Interactive Call Trails (`Alt+Shift+H`)**: Explore bidirectional call hierarchies for any function or method:
  - **Incoming Calls (Callers)**: See every function that calls the selected routine, expandable level-by-level into an interactive call tree.
  - **Outgoing Calls (Callees)**: See all functions invoked by the routine.
- **Hover Documentation Cards**: Hovering your pointer over any identifier displays its type signature, return types, package path, and rendered docstring comments.
- **External Standard Library Navigation**: When jumping to definitions in standard libraries (such as Go's `net/http` or Rust's `std::sync`), Javelin opens external read-only tabs so you can inspect standard library internals without cloning their sources.
- **Inline Diagnostics & Error Badges**: Receives published language server diagnostics (`publishDiagnostics`) in real time. Errors and warnings are marked directly on the relevant lines in both code and diff views using non-destructive gutter badges.
- **Zero-Config Discovery & In-App Setup**: Automatically detects language servers in your `PATH`. If a server is missing, clicking **LSP: set up** in the status bar reveals one-click installation recipes tailored to your operating system.

---

## Supported Language Servers

Javelin natively detects and communicates with standard language servers across major programming languages:

| Language | Detected Binary | Installation Command |
| :--- | :--- | :--- |
| **Go** | `gopls` | `go install golang.org/x/tools/gopls@latest` |
| **Rust** | `rust-analyzer` | `rustup component add rust-analyzer` |
| **TypeScript / JavaScript** | `typescript-language-server` | `npm install -g typescript-language-server typescript` |
| **Python** | `pyright` / `pylsp` / `ruff` | `npm install -g pyright` or `pipx install python-lsp-server` |
| **C / C++** | `clangd` | `sudo apt install clangd` or `brew install llvm` |
| **Zig** | `zls` | `brew install zls` or download from [zigtools/zls](https://github.com/zigtools/zls) |
| **Lua** | `lua-language-server` | `brew install lua-language-server` |
| **Ruby** | `solargraph` | `gem install solargraph` |
| **Java** | `jdtls` | `brew install jdtls` |
| **C#** | `omnisharp` | Install OmniSharp on `PATH` |
| **LaTeX** | `texlab` | `brew install texlab` |

---

## Java

Java navigation uses [jdtls](https://github.com/eclipse-jdtls/eclipse.jdt.ls), the engine behind Eclipse's Java support. Install it with `brew install jdtls`. It needs Java 25 to run, which Homebrew installs with it. Your project can use an older version.

| Action | Shortcut |
| :--- | :--- |
| Go to implementation | `Cmd/Ctrl+Alt+B`, `Cmd/Ctrl+F12` |
| Go to super method or parent type | `Cmd/Ctrl+U` |
| Type hierarchy (subtypes and parents) | `Ctrl+H` |
| Go to class, libraries included | `Cmd/Ctrl+O`, or `#` in the palette |
| Any of the above for the name under the pointer | Right-click |

**Gutter icons.** ↑ goes to the method that a declaration overrides or implements. ↓ goes to what overrides or implements it. They appear once jdtls has loaded the project.

### When the build is broken

jdtls normally learns about a project by importing its Maven or Gradle build. If that fails, Javelin switches to **source-only navigation**:

- **Works:** everything declared in the project's own source, such as going from a controller to its service, repository and internal methods.
- **Does not work:** library classes, and names that only a library or code generator provides.

This happens when the import fails for any reason, such as a missing JDK, a private repository you are not signed in to, or a mistake in a build file. It also happens when the import takes longer than 90 seconds. Click **LSP** in the status bar to see the reason.

Javelin remembers the failure, so the project opens straight in source-only mode next time. To try the build again, do either of these:

- Change a build file, then refresh the workspace with `Cmd/Ctrl+Shift+R`.
- Click **LSP**, stop jdtls and start it again. This attempt gets 15 minutes instead of 90 seconds.

### JDK, Lombok and files

- **JDK:** Gradle runs on the newest installed JDK that the project's Gradle version supports. Javelin looks in `JAVA_HOME`, SDKMAN, Gradle's own JDKs, Homebrew and the system's usual folders.
- **Lombok:** Javelin uses the newest Lombok in your Maven or Gradle cache. To choose the version yourself, save it as `~/.javelin/java/lombok.jar`.
- **While it loads:** the first time you open a project, reading its build can take a minute or two. Go to Definition works meanwhile for your own code, repositories and Lombok getters included. Implementations, super methods, hierarchies and library code need the load to finish.
- **Open the project, not the folder above it.** A folder that holds many projects is loaded as one, which is slower and less exact.
- **Files:** indexes, library sources and project descriptions are kept in `~/.javelin/java/`, never in your repository.

--- | :--- |
| Go to implementation | `Cmd+Alt+B`, `Cmd+F12` |
| Go to super method or parent type | `Cmd+U` |
| Type hierarchy (subtypes and parents) | `Ctrl+H` |
| Go to class, libraries included | `Cmd+O`, or `#` in the palette |
| All of these at the pointer | Right-click a name |

- **When the build does not import** (missing JDK, private repository, syntax error, or more than 90 seconds), Javelin switches to source-only navigation: everything declared in your own source still resolves, library classes do not. Click **LSP** for the reason. Editing a build file and refreshing the workspace tries the build again; so does Stop and Start in that menu, which waits up to 15 minutes.
- **JDK for Gradle**: Javelin picks the newest installed JDK that the project's Gradle version supports.
- **Gutter icons**: ↑ goes to the method a declaration overrides or implements, ↓ to what implements or overrides it.
- **Lombok**: put `lombok.jar` in `~/.javelin/java/`, or Javelin uses the newest one in the Maven or Gradle cache.
- Indexes, library sources and project descriptions live in `~/.javelin/java/`, never in your repository.

---

## Developer Workflows & Practical Value

### Semantic Auditing & Refactoring Verification
When verifying changes made by a coding agent, you often need to confirm that function argument changes propagate correctly. Using `Shift+F12` on the function signature lists every call site across the repository so you can verify each caller at a glance.

### Deep Architectural Exploration via Call Trails
To understand how an unfamiliar subsystem processes requests:
1. Place your caret inside the core request handling function.
2. Press **`Alt+Shift+H`** to open the Call Trail in the right Inspector.
3. Expand incoming callers level-by-level to trace the entry point from CLI arguments or HTTP routes down to low-level storage engines.

### Instant Context via Hover Cards
Instead of navigating away from your current code to check parameter types or struct fields, simply hover your mouse over the identifier to read its full type signature and documentation comments.

---

## Keyboard Shortcuts & Controls

| Shortcut | Context | Action |
| :--- | :--- | :--- |
| `F12` / `Cmd+Click` | Identifier | Go to Definition |
| `Shift+F12` | Identifier | Find All References (opens Inspector) |
| `Alt+Shift+H` | Function/Method | Open Call Trail (Call Hierarchy) |
| `Hover` | Identifier | Show Type Signature & Documentation Card |
| `Cmd/Ctrl+Alt+B`, `Cmd/Ctrl+F12` | Java | Go to Implementation |
| `Cmd/Ctrl+U` | Java | Go to Super Method or Type |
| `Ctrl+H` | Java | Type Hierarchy |
| `Cmd/Ctrl+O` | Java | Go to Class |
| `Alt+U` | Selected Code | Find usages of selected symbol |
| `Alt+Left` / `Alt+Right` | Global | Return back to origin / step forward in navigation history |

---

## Configuration & Options

LSP features can be toggled in Settings (`Cmd/Ctrl+,`):

- **LSP: Enabled** (`lsp.enabled`): Master toggle for language server discovery and background communication (defaults to `true`).
- **LSP: Hover Enabled** (`lsp.hover.enabled`): Enable or disable hover documentation cards (defaults to `true`).
- **CLI Flag `-no-lsp`**: Run Javelin with LSP completely disabled (`javelin -no-lsp`), relying exclusively on fast regex extraction.

---

## Technical Architecture Deep Dive

For details regarding JSON-RPC 2.0 framing, lazy on-demand server lifecycle management, memory sandboxing, and fallback pipelines, see [Language Server Protocol Architecture Internals](../internals/lsp-and-intelligence.md).
