# Language Server Protocol (LSP) Architecture & Intelligence

This document details the architecture, lifecycle management, and security boundaries of Javelin's Language Server Protocol subsystem ([`lsp.go`](../../lsp.go) and [`server.go`](../../server.go)).

## 1. Zero-Cost Lazy Architecture

Traditional IDEs start multiple language server processes during project initialization, consuming hundreds of megabytes of RAM before the developer opens a single file.

Javelin adopts a strictly Zero-Cost Lazy Architecture:

```mermaid
stateDiagram-v2
    [*] --> Idle: Server Boot
    Idle --> Discovery: Background exec.LookPath across $PATH
    Discovery --> Registered: Servers detected (No processes spawned)
    Registered --> Spawning: First file request (e.g. open main.go)
    Spawning --> Ready: JSON-RPC Initialize & Initialized handshake (<=30s)
    Ready --> Serving: Handle textDocument/definition, hover, refs
    Serving --> Serving: Subsequent requests reuse existing process
    Serving --> Stopped: Application Shutdown (Clean exit)
```

### Key Principles

1. Zero Boot Overhead: During startup, Javelin does not launch any language servers. It scans `$PATH` concurrently via `exec.LookPath` to identify which server binaries exist on the host system.
1. On-Demand Spawning: A language server process is launched only when the user opens or queries a file matching its registered file extensions.
1. Graceful Fallback: If a server is missing, crashes, or fails initialization, the system falls back to instant regex-based symbol definitions without displaying error dialogs.

## 2. Server Registry & Extension Precedence

Language server definitions reside in [`lsp.go`](../../lsp.go). Multiple language servers can be registered for a given extension, evaluated in order of precedence:

| Language          | Extensions                   | Primary Server               | Fallback Server | Discovery Search Paths     |
| ----------------- | ---------------------------- | ---------------------------- | --------------- | -------------------------- |
| Go                | `.go`                        | `gopls`                      | -               | `$PATH`, `~/go/bin`        |
| Rust              | `.rs`                        | `rust-analyzer`              | -               | `$PATH`, `~/.cargo/bin`    |
| TypeScript / JS   | `.ts`, `.tsx`, `.js`, `.jsx` | `typescript-language-server` | -               | `$PATH`, npm global prefix |
| Python            | `.py`                        | `pyright`                    | `pylsp`, `ruff` | `$PATH`, `~/.local/bin`    |
| C / C++           | `.c`, `.cpp`, `.h`, `.hpp`   | `clangd`                     | -               | `$PATH`, Homebrew LLVM     |
| Zig               | `.zig`                       | `zls`                        | -               | `$PATH`                    |
| Lua               | `.lua`                       | `lua-language-server`        | -               | `$PATH`                    |
| Ruby              | `.rb`                        | `solargraph`                 | -               | `$PATH`, Gem bin           |
| Java              | `.java`                      | `jdtls`                      | -               | `$PATH`                    |
| C#                | `.cs`                        | `omnisharp`                  | -               | `$PATH`                    |

## 3. Communication & Lifecycle Management

Each active language server is managed by an `lspClient` struct:

### Stdio JSON-RPC Transport

- Communication occurs via standard input/output (`os/exec.Cmd.StdinPipe` and `StdoutPipe`).
- Messages conform to the Language Server Protocol (Content-Length delimited JSON-RPC).
- Responses are correlated using atomic sequence IDs.

### Concurrency & Serialization

- Requests are serialized through thread-safe channels.
- Operations that exceed time budgets (e.g., hanging server queries) are bounded by contexts (`context.WithTimeout`).
- Server initialization enforces a strict 30-second timeout.
- Document synchronization (`ensureOpen`) checks `c.opened[uri]` under a read lock before reading from disk, avoiding redundant `os.ReadFile` calls on subsequent hover, definition, and reference queries.
- Location responses (`locate`) decode single-object or array `Location` / `LocationLink` payloads from `json.RawMessage` in a single RPC call, and UTF-16 column conversion (`utf16ToByte` / `fromLSPLine`) operates directly on the target line (`d.Raw(line)`) without allocating full-file line slices.

## 4. External Path Boundary Sandboxing (`extAllowed`)

When a developer navigates code using Go-to-Definition (`F12`), the target definition often resides outside the workspace directory (e.g., standard library packages in `/usr/lib/go/src` or third-party dependencies in `~/.cargo/registry`).

Allowing arbitrary filesystem reads would introduce path traversal vulnerabilities. Javelin solves this with an In-Memory Target Allowlist:

```mermaid
sequenceDiagram
    autonumber
    participant UI as Browser Client
    participant Server as javelin /api/lsp/def
    participant LSP as Language Server (gopls)
    participant FS as Host Filesystem

    UI->>Server: GET /api/lsp/def?path=main.go&line=10&col=15
    Server->>LSP: textDocument/definition
    LSP-->>Server: file:///usr/lib/go/src/fmt/print.go:200
    Note over Server: Canonicalize path & verify it exists on disk
    Server->>Server: extAllowed["/usr/lib/go/src/fmt/print.go"] = true
    Server-->>UI: Return external target path
    UI->>Server: GET /api/file?path=/usr/lib/go/src/fmt/print.go
    Server->>Server: Check if path in extAllowed
    alt Allowed
        Server->>FS: Read file & serve highlighted lines
    else Not in Allowlist
        Server-->>UI: 403 Forbidden (Path outside workspace)
    end
```

- Target paths returned by the server are normalized and admitted into `extAllowed`.
- External files can be opened and inspected, but cannot be enumerated, searched, listed in the sidebar explorer tree, or edited with an agent.

## 5. Stateless Call Hierarchy Trails ([`lsp.go`](../../lsp.go))

Javelin provides full incoming and outgoing call hierarchy navigation (`Calls` tab in the right inspector) without holding complex graph state in server memory.

### Opaque Item Round-Tripping

- The LSP specification identifies call hierarchy items with an implementation-specific `CallHierarchyItem` object.
- When expanding a function, the server sends this JSON object to the client browser.
- When the user clicks to expand a caller or callee, the browser sends the exact `CallHierarchyItem` back to `/api/lsp/calls`.
- Zero Server State: Javelin maintains no in-memory graph trees; cost scales strictly with the nodes the user expands.
- Client-Side Cycle Detection: Recursive call loops are detected in JavaScript by checking ancestor node identifiers in the tree path.

## 6. In-App Setup & One-Click Installers

When reading a codebase without an installed language server, the status bar displays `LSP: set up`. Clicking it opens the interactive setup panel (`web/src/lspsetup.js`).

### Security Validation (DNS-Rebinding Defense)

Executing installation commands (e.g., `go install` or `npm install`) requires robust security precautions:

1. `/api/lsp/install` accepts only `POST` requests.
1. The `Origin` header must exactly match the `Host` header.
1. The `Host` header must resolve strictly to `127.0.0.1`, `[::1]`, or `localhost`.
1. Commands are pulled strictly from the internal `lspRegistry`, and the client request cannot provide or modify the command string.

## 7. Diagnostics (`textDocument/publishDiagnostics`) & Idle Server Reaping

- **Diagnostics**: `lspClient` advertises `publishDiagnostics: {}` during `initialize` and parses incoming `textDocument/publishDiagnostics` notifications into per-file `LSPDiagnostic` slices (errors and warnings). `/api/file` and `/api/lsp/diagnostics` expose these diagnostics so both the virtualized code viewer (`renderer.js`) and diff viewer (`diff.js`) render inline diagnostic badges via CSS `data-diag` attributes without polluting DOM text nodes.
- **Idle Reaping (`ReapIdle`)**: Each `lspClient` records its last activity timestamp (`lastUsed`). The server's background scavenger (`Server.scavenge()`) calls `lspManager.ReapIdle(10 * time.Minute)`, shutting down idle language servers (jdtls only after 2 hours, since starting it again is slow) without marking them permanently stopped so they respawn transparently on the next request.

## 8. Java (`jdtls`)

[`java.go`](../../java.go) adds what jdtls needs beyond the generic client. [`java_server.go`](../../java_server.go) and [`java_markers.go`](../../java_markers.go) hold its endpoints.

### Build mode and source-only mode

jdtls answers nothing until it has imported the Maven or Gradle build. If the import fails, it answers nothing at all, not even for the project's own sources. Javelin therefore runs it in one of two modes:

```mermaid
flowchart TD
    Start[Open a Java project] --> Known{"No build file, no JDK for its Gradle,<br/>or the same build failed before?"}
    Known -->|yes| Source[Source-only mode]
    Known -->|no| Build["Build mode: import the project"]
    Build -->|"source folders found"| Ready[Full navigation]
    Build -->|"import failed, or 90 seconds passed"| Source
    Source -->|"build file changed, or restarted from the LSP menu"| Build
```

- **Detecting a failure.** `javaImported` asks jdtls for its source paths. An import that produced none has failed, whatever jdtls reports.
- **Source-only mode.** `writeSourceProject` writes a plain Eclipse project whose linked folders point at the real source folders, and jdtls opens that. Library types do not resolve, so `javaDiagnostics` drops the errors that such a project cannot judge.
- **Remembering a failure.** `rememberFailure` saves the reason with the build files' modification times. The build is not tried again until one of them changes or the user restarts jdtls, which allows 15 minutes instead of 90 seconds.
- **Waiting.** A request during an import waits up to 1.5 seconds (`javaImportWait`), then the UI falls back to the text index.

### Navigation

| Endpoint | Request to jdtls |
| :--- | :--- |
| `/api/lsp/impl` | `textDocument/implementation` |
| `/api/lsp/super` | `java/findLinks` for a method, parent types for a type |
| `/api/lsp/types` | Type hierarchy, one level at a time |
| `/api/lsp/classes`, `/api/lsp/library` | Workspace symbols; a library class is opened only when chosen |
| `/api/lsp/markers` | `textDocument/implementation` and `java/findLinks` for each declaration |

Markers cost up to two requests per declaration, so a file is limited to 400 declarations and four run at once. The page (`web/src/markers.js`) refreshes them at most every five seconds.

Library classes have `jdt://` addresses rather than files. `localPath` writes them to `~/.javelin/java/library/` so the viewer can open them like any other external file.

### Files

Everything is in `~/.javelin/java/`: `workspaces/` (jdtls indexes, one per project and mode), `projects/` (source-only projects and remembered failures), `library/` and an optional `lombok.jar`. `java.import.generatesMetadataFilesAtProjectRoot=false` keeps Eclipse files out of the repository.

### Jumps before the Java server is ready ([`java_text.go`](../../java_text.go))

A first import can take minutes. Until it ends, a request waits 0.4 seconds for the server (`javaImportWait`) and then `/api/def` answers from the source text. The `java` patterns in `internal/symbols` recognise a declaration by the type before the name, because interface and repository methods have no modifier. `javaOwner` reads the declared type of the variable a method is called on, so `orders.findOne()` goes to `OrderRepository` and not to every `findOne`. A Lombok getter goes to its field. Methods inherited from a library, such as `save` in a Spring Data repository, need the server.
