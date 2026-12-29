package main

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"px0/internal/render"
)

// Java support on top of the generic LSP client.
//
// jdtls differs from the other servers in three ways that matter here:
//
//   - It answers nothing useful until it has imported the Maven or Gradle
//     build, and if that import fails it answers nothing at all, not even for
//     the project's own sources. When that happens px0 restarts it in
//     source-only mode: the source folders are handed over directly and the
//     build is ignored, so navigation within the project keeps working.
//   - Library classes are named by jdt:// URIs, not files. They are written to
//     a cache folder so the viewer can open them like any other external file.
//   - Gradle only runs on certain JDKs, so the one it runs on is chosen here.

const (
	jdtlsName = "jdtls"
	// javaImportWait is how long a request waits for an import in progress
	// before giving up, so the UI can fall back to the text index.
	javaImportWait = 1500 * time.Millisecond
	// Restarting jdtls means re-reading the whole workspace, so it is kept far
	// longer than servers that start instantly.
	javaMaxIdle = 2 * time.Hour
	// javaImportLimit is how long the first try at importing a build may take
	// before px0 settles for source-only navigation. An import started from the
	// LSP menu gets javaImportPatience, since someone chose to wait for it.
	javaImportLimit    = 90 * time.Second
	javaImportPatience = 15 * time.Minute
	// jdtls itself needs at least this Java version to run.
	jdtlsMinJava = 25
)

var errImporting = errors.New("still importing the Java project")

// javaClient is the jdtls-specific part of an lspClient.
type javaClient struct {
	sourceOnly bool
	dataDir    string
	project    string // source-only mode: the stand-in project jdtls opens
	importing  atomic.Bool
	ready      chan struct{} // closed once the import has settled, either way
	readyOnce  sync.Once
	statusOnce sync.Once
	onReady    func()

	mu       sync.Mutex
	buildErr string // first error reported against a build file
}

func (j *javaClient) settle() {
	j.importing.Store(false)
	j.readyOnce.Do(func() { close(j.ready) })
}

// javaState is what the manager remembers about Java between restarts.
type javaState struct {
	mu         sync.Mutex
	sourceOnly bool
	patient    bool             // the user asked for the build, so wait for it
	note       string           // why navigation is limited; shown to the user
	roots      []string         // source folders, relative to the root
	files      map[string]int64 // *.java and build files -> mtime, for change events
	libURIs    map[string]bool  // library URIs jdtls itself has named
}

func (m *lspManager) javaNote(rel string) string {
	if !strings.EqualFold(filepath.Ext(rel), ".java") {
		return ""
	}
	m.java.mu.Lock()
	defer m.java.mu.Unlock()
	return m.java.note
}

// javaReset makes the next start try the real build again.
func (m *lspManager) javaReset() {
	m.java.mu.Lock()
	m.java.sourceOnly, m.java.patient, m.java.note = false, true, ""
	m.java.mu.Unlock()
}

// newJavaClient prepares a jdtls process for this workspace.
func (m *lspManager) newJavaClient(def lspServerDef) *lspClient {
	root := m.root
	files, roots := scanJava(root)
	jdks := findJDKs()

	m.java.mu.Lock()
	m.java.files, m.java.roots = files, roots
	if !m.java.sourceOnly {
		if !hasBuildFile(root) {
			m.java.sourceOnly = true // plain sources: nothing to import
		} else if why := gradleBlocked(root, jdks); why != "" {
			m.java.sourceOnly, m.java.note = true, sourceOnlyNote(why)
		} else if note := recallFailure(root, files); note != "" && !m.java.patient {
			m.java.sourceOnly, m.java.note = true, note
		}
	}
	src := m.java.sourceOnly
	limit := javaImportLimit
	if m.java.patient {
		limit = javaImportPatience
	}
	m.java.mu.Unlock()

	mode := "build"
	if src {
		mode = "source"
	}
	j := &javaClient{
		sourceOnly: src,
		dataDir:    filepath.Join(javaDir(), "workspaces", workspaceKey(root)+"-"+mode),
		ready:      make(chan struct{}),
	}
	j.importing.Store(true)
	if src {
		j.project = filepath.Join(javaDir(), "projects", workspaceKey(root))
		if err := writeSourceProject(j.project, root, roots); err != nil {
			m.java.mu.Lock()
			m.java.note = "Could not set up source-only navigation: " + err.Error()
			m.java.mu.Unlock()
		}
	}

	cmd := append([]string{}, def.Cmd...)
	if jar := lombokJar(); jar != "" {
		cmd = append(cmd, "--jvm-arg=-javaagent:"+jar)
	}
	for _, a := range []string{
		"-Xms100m", "-Xmx1G", "-XX:+UseParallelGC", "-XX:GCTimeRatio=4",
		"-XX:AdaptiveSizePolicyWeight=90",
		// Keep .project and .classpath out of the user's repository.
		"-Djava.import.generatesMetadataFilesAtProjectRoot=false",
	} {
		cmd = append(cmd, "--jvm-arg="+a)
	}
	def.Cmd = append(cmd, "-data", j.dataDir)
	def.InitOptions = javaInitOptions(root, src, jdks)

	c := newLSPClient(def, root)
	c.java = j
	j.onReady = func() { m.javaReady(c) }
	if !src {
		time.AfterFunc(limit, func() {
			j.statusOnce.Do(func() {
				if c.alive() == nil {
					m.javaRestart(c, true, sourceOnlyNote("the import took longer than "+limit.String()))
				}
			})
		})
	}
	return c
}

func javaInitOptions(root string, src bool, jdks []jdk) map[string]any {
	runtimes := []any{}
	seen := map[int]bool{}
	for _, k := range jdks {
		if seen[k.major] {
			continue
		}
		seen[k.major] = true
		name := "JavaSE-" + strconv.Itoa(k.major)
		if k.major == 8 {
			name = "JavaSE-1.8"
		}
		runtimes = append(runtimes, map[string]any{"name": name, "path": k.home})
	}
	gradle := map[string]any{"enabled": !src}
	if home := gradleJDK(root, jdks); home != "" {
		gradle["java"] = map[string]any{"home": home}
	}
	java := map[string]any{
		"import":        map[string]any{"gradle": gradle, "maven": map[string]any{"enabled": !src}},
		"configuration": map[string]any{"runtimes": runtimes, "updateBuildConfiguration": "automatic"},
	}
	return map[string]any{
		"settings":                   map[string]any{"java": java},
		"extendedClientCapabilities": map[string]any{"classFileContentsSupport": true},
	}
}

// writeSourceProject describes the source folders as a plain Eclipse project
// of linked folders. jdtls will not take loose sources that sit below a
// pom.xml or build.gradle, so with a broken build this stands in for it. It
// lives in px0's own folder; the repository is only ever pointed at.
func writeSourceProject(dir, root string, roots []string) error {
	esc := func(s string) string {
		var b bytes.Buffer
		_ = xml.EscapeText(&b, []byte(s))
		return b.String()
	}
	var links, entries strings.Builder
	for i, r := range roots {
		name := "src" + strconv.Itoa(i)
		loc := filepath.ToSlash(filepath.Join(root, filepath.FromSlash(r)))
		fmt.Fprintf(&links, "    <link><name>%s</name><type>2</type><location>%s</location></link>\n", name, esc(loc))
		fmt.Fprintf(&entries, "  <classpathentry kind=\"src\" path=\"%s\"/>\n", name)
	}
	if jar := lombokJar(); jar != "" {
		fmt.Fprintf(&entries, "  <classpathentry kind=\"lib\" path=\"%s\"/>\n", esc(filepath.ToSlash(jar)))
	}
	files := map[string]string{
		".project": `<?xml version="1.0" encoding="UTF-8"?>
<projectDescription>
  <name>` + esc(filepath.Base(root)) + `</name>
  <buildSpec><buildCommand><name>org.eclipse.jdt.core.javabuilder</name></buildCommand></buildSpec>
  <natures><nature>org.eclipse.jdt.core.javanature</nature></natures>
  <linkedResources>
` + links.String() + `  </linkedResources>
</projectDescription>
`,
		".classpath": `<?xml version="1.0" encoding="UTF-8"?>
<classpath>
` + entries.String() + `  <classpathentry kind="con" path="org.eclipse.jdt.launching.JRE_CONTAINER"/>
  <classpathentry kind="output" path="bin"/>
</classpath>
`,
		".settings/org.eclipse.jdt.core.prefs": `eclipse.preferences.version=1
org.eclipse.jdt.core.compiler.compliance=25
org.eclipse.jdt.core.compiler.source=25
org.eclipse.jdt.core.compiler.codegen.targetPlatform=25
`,
	}
	for name, text := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// javaDiagnostics drops what a source-only project cannot judge: with the
// libraries missing, every use of one would be reported as an error.
func (c *lspClient) javaDiagnostics(diags []LSPDiagnostic) []LSPDiagnostic {
	if c.java == nil || !c.java.sourceOnly {
		return diags
	}
	kept := diags[:0]
	for _, d := range diags {
		if strings.HasPrefix(d.Message, "Syntax error") {
			kept = append(kept, d)
		}
	}
	return kept
}

// workspaceRoot is the folder the server is asked to open.
func (c *lspClient) workspaceRoot() string {
	if c.java != nil && c.java.project != "" {
		return c.java.project
	}
	return c.root
}

// javaEnv drops a JAVA_HOME too old to run jdtls; the launcher then uses its own.
func javaEnv() []string {
	env := os.Environ()
	if v := jdkMajor(os.Getenv("JAVA_HOME")); v >= jdtlsMinJava {
		return env
	}
	out := env[:0:0]
	for _, kv := range env {
		if !strings.HasPrefix(kv, "JAVA_HOME=") {
			out = append(out, kv)
		}
	}
	return out
}

// javaConfiguration answers workspace/configuration from the same settings the
// server was started with. Anything else is null, meaning "use your default".
func (c *lspClient) javaConfiguration(params json.RawMessage) []any {
	var p struct {
		Items []struct {
			Section string `json:"section"`
		} `json:"items"`
	}
	_ = json.Unmarshal(params, &p)
	out := make([]any, len(p.Items))
	settings, _ := c.def.InitOptions["settings"].(map[string]any)
	for i, it := range p.Items {
		if it.Section == "java" {
			out[i] = settings["java"]
		}
	}
	return out
}

// javaNotification handles jdtls's own notifications.
func (c *lspClient) javaNotification(msg rpcMessage) {
	if msg.Method != "language/status" {
		return
	}
	var p struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(msg.Params, &p) == nil && p.Type == "ServiceReady" {
		// On its own goroutine: it calls the server, and this is the read loop.
		c.java.statusOnce.Do(func() { go c.java.onReady() })
	}
}

func (j *javaClient) buildError() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.buildErr
}

// javaBuild compiles the workspace and returns when that is done, which is
// also when every type in it can be resolved.
func (m *lspManager) javaBuild(c *lspClient) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	_ = c.call(ctx, "java/buildWorkspace", true, nil)
}

func (c *lspClient) noteBuildError(uri string, diags []LSPDiagnostic) {
	if c.java == nil || !isBuildFile(uri) {
		return
	}
	for _, d := range diags {
		if d.Severity == 1 {
			c.java.mu.Lock()
			if c.java.buildErr == "" {
				c.java.buildErr = d.Message
			}
			c.java.mu.Unlock()
			return
		}
	}
}

// javaReady runs once the import has finished. An import that produced no
// source folders failed, whatever jdtls says: fall back to source-only mode.
func (m *lspManager) javaReady(c *lspClient) {
	if c.java.sourceOnly {
		m.javaBuild(c) // until then early answers may be incomplete
		c.java.settle()
		return
	}
	if m.javaImported(c) {
		os.Remove(failureFile(m.root))
		c.java.settle()
		return
	}
	// The error behind a failed import is often reported just after this.
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end) && c.java.buildError() == ""; {
		time.Sleep(50 * time.Millisecond)
	}
	// spawn publishes the client only after its handshake returns.
	for i := 0; i < 100 && !m.isCurrent(c); i++ {
		time.Sleep(20 * time.Millisecond)
	}
	why := c.java.buildError()
	if why == "" {
		why = "the build could not be imported"
	}
	m.javaRestart(c, true, sourceOnlyNote(why))
}

func (m *lspManager) isCurrent(c *lspClient) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.clients[jdtlsName] == c
}

func (m *lspManager) javaImported(c *lspClient) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var res struct {
		Data []struct {
			Path string `json:"path"`
		} `json:"data"`
	}
	if err := c.call(ctx, "workspace/executeCommand", map[string]any{
		"command": "java.project.listSourcePaths", "arguments": []any{},
	}, &res); err != nil {
		return true // cannot tell: do not throw away a server that may work
	}
	for _, d := range res.Data {
		if holdsJava(d.Path) {
			return true
		}
	}
	return false
}

// javaRestart replaces c with a new process, in source-only or build mode.
func (m *lspManager) javaRestart(c *lspClient, sourceOnly bool, note string) {
	m.mu.Lock()
	if m.closed || m.stopped[jdtlsName] || m.clients[jdtlsName] != c {
		m.mu.Unlock()
		c.java.settle()
		return
	}
	m.java.mu.Lock()
	if sourceOnly && !c.java.sourceOnly {
		rememberFailure(m.root, m.java.files, note)
	}
	m.java.sourceOnly, m.java.note = sourceOnly, note
	m.java.mu.Unlock()
	delete(m.clients, jdtlsName)
	done := make(chan struct{})
	m.starting[jdtlsName] = done
	def := m.byExt[".java"]
	m.mu.Unlock()

	c.java.settle() // anyone waiting loops round and finds the new process
	c.shutdown()
	select {
	case <-c.deadCh:
	case <-time.After(8 * time.Second):
	}
	if sourceOnly {
		// The half-imported workspace would be reused as is next time.
		os.RemoveAll(c.java.dataDir)
	}
	m.spawn(def, done)
}

// javaWait holds a request briefly while the project is still being imported.
func javaWait(ctx context.Context, c *lspClient) error {
	select {
	case <-c.java.ready:
		return nil
	default:
	}
	t := time.NewTimer(javaImportWait)
	defer t.Stop()
	select {
	case <-c.java.ready:
		return nil
	case <-c.deadCh:
		return nil // the caller asks for a live client again
	case <-t.C:
		return errImporting
	case <-ctx.Done():
		return ctx.Err()
	}
}

// javaRefresh tells jdtls which files changed on disk. A changed build file
// also ends source-only mode, since the build may import now.
func (m *lspManager) javaRefresh() {
	m.mu.RLock()
	c := m.clients[jdtlsName]
	m.mu.RUnlock()
	if c == nil || c.java == nil || c.alive() != nil || c.java.importing.Load() {
		return
	}
	now, roots := scanJava(m.root)
	m.java.mu.Lock()
	old := m.java.files
	moved := !slices.Equal(roots, m.java.roots)
	note := m.java.note
	m.java.files, m.java.roots = now, roots
	m.java.mu.Unlock()

	changes := []any{}
	build := false
	add := func(p string, kind int) {
		changes = append(changes, map[string]any{"uri": pathToURI(p), "type": kind})
		build = build || isBuildFile(p)
	}
	for p, t := range now {
		if was, ok := old[p]; !ok {
			add(p, 1)
		} else if was != t {
			add(p, 2)
		}
	}
	for p := range old {
		if _, ok := now[p]; !ok {
			add(p, 3)
		}
	}
	if len(changes) == 0 {
		return
	}
	if build && c.java.sourceOnly {
		go m.javaRestart(c, false, "")
		return
	}
	if moved && c.java.sourceOnly {
		go m.javaRestart(c, true, note) // a new source folder has to be linked
		return
	}
	c.notifyAsync("workspace/didChangeWatchedFiles", map[string]any{"changes": changes})
}

// javaStop makes sure jdtls is gone. Called when px0 itself is exiting: a
// server stuck in an import ignores the polite request, and left behind it
// would hold on to memory and lock its workspace.
func (c *lspClient) javaStop() {
	select {
	case <-c.deadCh:
	case <-time.After(2 * time.Second):
		if c.cmd != nil && c.cmd.Process != nil {
			c.cmd.Process.Kill()
		}
	}
}

// A build that did not import is not tried again on every launch, only once a
// build file changes or the user restarts jdtls from the LSP menu.
type importFailure struct {
	Builds map[string]int64 `json:"builds"`
	Note   string           `json:"note"`
}

func failureFile(root string) string {
	return filepath.Join(javaDir(), "projects", workspaceKey(root)+".failed.json")
}

func buildFiles(files map[string]int64) map[string]int64 {
	out := map[string]int64{}
	for p, t := range files {
		if isBuildFile(p) {
			out[p] = t
		}
	}
	return out
}

func rememberFailure(root string, files map[string]int64, note string) {
	data, err := json.Marshal(importFailure{buildFiles(files), note})
	if err != nil {
		return
	}
	p := failureFile(root)
	if os.MkdirAll(filepath.Dir(p), 0o755) == nil {
		_ = os.WriteFile(p, data, 0o644) // best effort: worst case it is retried
	}
}

// recallFailure returns why the build last failed, if it is still the same build.
func recallFailure(root string, files map[string]int64) string {
	data, err := os.ReadFile(failureFile(root))
	if err != nil {
		return ""
	}
	var f importFailure
	if json.Unmarshal(data, &f) != nil || !maps.Equal(f.Builds, buildFiles(files)) {
		return ""
	}
	return f.Note
}

func sourceOnlyNote(why string) string {
	why = strings.TrimSpace(why)
	if i := strings.IndexByte(why, '\n'); i > 0 && !strings.HasSuffix(why[:i], "exception.") {
		why = why[:i]
	}
	why = strings.Join(strings.Fields(why), " ")
	if r := []rune(why); len(r) > 400 {
		why = string(r[:400]) + "…"
	}
	return "The build was not imported, so navigation covers this project's own code only. Reason: " + why
}

// ---------------------------------------------------------------- navigation

// Implementations lists what implements or overrides the symbol at a position.
func (m *lspManager) Implementations(ctx context.Context, abs, rel string, line, col int) ([]NavHit, error) {
	return m.locate(ctx, "textDocument/implementation", abs, rel, line, col, nil)
}

// Super finds the method a method overrides or implements, or, on a type
// name, that type's parents.
func (m *lspManager) Super(ctx context.Context, abs, rel string, line, col int) ([]NavHit, error) {
	if !strings.EqualFold(filepath.Ext(rel), ".java") {
		return nil, fmt.Errorf("super navigation is only available for Java")
	}
	c, pos, err := m.position(ctx, abs, rel, line, col)
	if err != nil {
		return nil, err
	}
	var locs []lspLocation
	if err := c.call(ctx, "java/findLinks", map[string]any{"type": "superImplementation", "position": pos}, &locs); err != nil {
		return nil, err
	}
	if len(locs) == 0 {
		d, err := render.Open(abs, rel)
		if err != nil {
			return nil, err
		}
		text := d.Raw(line)
		word := wordAt(text, utf16ToByte(text, col))
		var items []json.RawMessage
		if err := c.call(ctx, "textDocument/prepareTypeHierarchy", pos, &items); err != nil {
			return nil, err
		}
		for _, raw := range items {
			var it lspCallItem
			// On a method this names the enclosing type, which was not asked about.
			if json.Unmarshal(raw, &it) != nil || word == "" || bareName(it.Name) != word {
				continue
			}
			var parents []lspCallItem
			if err := c.call(ctx, "typeHierarchy/supertypes", map[string]any{"item": raw}, &parents); err != nil {
				return nil, err
			}
			for _, p := range parents {
				if p.Name != "Object" {
					locs = append(locs, lspLocation{URI: p.URI, Range: p.SelectionRange})
				}
			}
		}
	}
	return m.resolve(ctx, c, locs, true), nil
}

func bareName(s string) string {
	if i := strings.IndexAny(s, "< "); i >= 0 {
		s = s[:i]
	}
	return s[strings.LastIndexByte(s, '.')+1:]
}

func wordAt(s string, i int) string {
	is := func(b byte) bool {
		return b == '_' || b == '$' || b >= 0x80 || '0' <= b && b <= '9' || 'a' <= b && b <= 'z' || 'A' <= b && b <= 'Z'
	}
	if i > len(s) {
		i = len(s)
	}
	a, b := i, i
	for a > 0 && is(s[a-1]) {
		a--
	}
	for b < len(s) && is(s[b]) {
		b++
	}
	return s[a:b]
}

// PrepareTypes resolves the type at a position into the root of a hierarchy.
func (m *lspManager) PrepareTypes(ctx context.Context, abs, rel string, line, col int) ([]CallNode, error) {
	c, pos, err := m.position(ctx, abs, rel, line, col)
	if err != nil {
		return nil, err
	}
	var raw []json.RawMessage
	if err := c.call(ctx, "textDocument/prepareTypeHierarchy", pos, &raw); err != nil {
		return nil, err
	}
	return m.typeNodes(ctx, c, raw), nil
}

// Types expands one node of a type hierarchy into its parents or its subtypes.
func (m *lspManager) Types(ctx context.Context, rel, item string, sub bool) ([]CallNode, error) {
	c, err := m.client(ctx, rel)
	if err != nil {
		return nil, err
	}
	if _, _, err := m.callNode(ctx, c, json.RawMessage(item), false); err != nil {
		return nil, err
	}
	method := "typeHierarchy/supertypes"
	if sub {
		method = "typeHierarchy/subtypes"
	}
	var raw []json.RawMessage
	if err := c.call(ctx, method, map[string]any{"item": json.RawMessage(item)}, &raw); err != nil {
		return nil, err
	}
	out := m.typeNodes(ctx, c, raw)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (m *lspManager) typeNodes(ctx context.Context, c *lspClient, raw []json.RawMessage) []CallNode {
	out := make([]CallNode, 0, len(raw))
	for _, r := range raw {
		if n, _, err := m.callNode(ctx, c, r, true); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// ClassHit is one result of a class search. Library classes carry a URI, which
// OpenLibrary turns into a file only if the class is actually opened.
type ClassHit struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Container string `json:"container"`
	Path      string `json:"path,omitempty"`
	URI       string `json:"uri,omitempty"`
	Line      int    `json:"line"`
}

func (m *lspManager) Classes(ctx context.Context, query string) ([]ClassHit, error) {
	c, err := m.client(ctx, "x.java")
	if err != nil {
		return nil, err
	}
	// jdtls matches from the start of a name or by its capitals; the wildcard
	// also finds "Service" inside "OrderService".
	queries := []string{query}
	if len(query) >= 3 && !strings.ContainsAny(query, "*?") {
		queries = append(queries, "*"+query)
	}
	type symbol struct {
		Name          string      `json:"name"`
		Kind          int         `json:"kind"`
		ContainerName string      `json:"containerName"`
		Location      lspLocation `json:"location"`
	}
	var found []symbol
	for _, q := range queries {
		var res []symbol
		if err := c.call(ctx, "workspace/symbol", map[string]any{"query": q}, &res); err != nil {
			return nil, err
		}
		found = append(found, res...)
	}
	// The project's own classes first, then the closest names.
	rank := func(s symbol) int {
		n := 0
		if strings.HasPrefix(s.Location.URI, "jdt:") {
			n += 4
		}
		if name, q := strings.ToLower(s.Name), strings.ToLower(query); name == q {
			return n
		} else if strings.HasPrefix(name, q) {
			return n + 1
		}
		return n + 2
	}
	sort.SliceStable(found, func(i, j int) bool {
		a, b := found[i], found[j]
		if ra, rb := rank(a), rank(b); ra != rb {
			return ra < rb
		}
		return len(a.Name) < len(b.Name)
	})
	out := []ClassHit{}
	seen := map[string]bool{}
	for _, s := range found {
		key := s.ContainerName + "." + s.Name
		if seen[key] || len(out) >= 100 {
			continue
		}
		seen[key] = true
		h := ClassHit{Name: s.Name, Kind: lspSymbolKind[s.Kind], Container: s.ContainerName, Line: s.Location.Range.Start.Line + 1}
		if strings.HasPrefix(s.Location.URI, "jdt:") {
			m.rememberLib(s.Location.URI)
			h.URI = s.Location.URI
		} else if abs, err := uriToPath(s.Location.URI); err == nil {
			h.Path, _ = m.treePath(abs, true)
		} else {
			continue
		}
		out = append(out, h)
	}
	return out, nil
}

// OpenLibrary opens a library class from an earlier Classes result, and finds
// the line declaring it: a search answers before the source is at hand.
func (m *lspManager) OpenLibrary(ctx context.Context, uri string) (string, int, error) {
	m.java.mu.Lock()
	known := m.java.libURIs[uri]
	m.java.mu.Unlock()
	if !known {
		return "", 0, fmt.Errorf("unknown class")
	}
	c, err := m.client(ctx, "x.java")
	if err != nil {
		return "", 0, err
	}
	abs, err := m.localPath(ctx, c, uri)
	if err != nil {
		return "", 0, err
	}
	line := 1
	if data, err := os.ReadFile(abs); err == nil {
		line = declarationLine(string(data), strings.TrimSuffix(filepath.Base(abs), filepath.Ext(abs)))
	}
	rel, _ := m.treePath(abs, true)
	return rel, line, nil
}

// declarationLine finds where a type is declared, or 1.
func declarationLine(src, name string) int {
	name = name[strings.LastIndexByte(name, '$')+1:] // Outer$Inner
	re, err := regexp.Compile(`^[^*/"]*\b(?:class|interface|enum|record)\s+` + regexp.QuoteMeta(name) + `\b`)
	if err != nil {
		return 1
	}
	for i, l := range strings.Split(src, "\n") {
		if re.MatchString(l) {
			return i + 1
		}
	}
	return 1
}

func (m *lspManager) rememberLib(uri string) {
	m.java.mu.Lock()
	defer m.java.mu.Unlock()
	if m.java.libURIs == nil || len(m.java.libURIs) > 20000 {
		m.java.libURIs = map[string]bool{}
	}
	m.java.libURIs[uri] = true
}

// ---------------------------------------------------------------- library sources

// jdtFiles maps a cached library source file to the jdt:// URI it came from.
var jdtFiles sync.Map

// docURI is the URI the server knows a file by.
func docURI(abs string) string {
	if u, ok := jdtFiles.Load(abs); ok {
		return u.(string)
	}
	return pathToURI(abs)
}

func isLibraryFile(abs string) bool {
	_, ok := jdtFiles.Load(abs)
	return ok
}

// localPath maps any URI a server names to a file on disk, writing library
// classes to the cache first.
func (m *lspManager) localPath(ctx context.Context, c *lspClient, uri string) (string, error) {
	if c.java == nil || !strings.HasPrefix(uri, "jdt:") {
		return uriToPath(uri)
	}
	abs, err := jdtPath(uri)
	if err != nil {
		return "", err
	}
	var text string
	if err := c.call(ctx, "java/classFileContents", map[string]any{"uri": uri}, &text); err != nil {
		return "", err
	}
	if text == "" {
		return "", fmt.Errorf("no source available for %s", filepath.Base(abs))
	}
	// The first answer may be decompiled, and a later one the real source once
	// it has been downloaded, so an existing file is replaced when it differs.
	if old, err := os.ReadFile(abs); err != nil || !bytes.Equal(old, []byte(text)) {
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			return "", err
		}
		tmp, err := os.CreateTemp(filepath.Dir(abs), ".tmp-*")
		if err != nil {
			return "", err
		}
		_, werr := tmp.WriteString(text)
		cerr := tmp.Close()
		if err := errors.Join(werr, cerr); err != nil {
			os.Remove(tmp.Name())
			return "", err
		}
		if err := os.Rename(tmp.Name(), abs); err != nil {
			os.Remove(tmp.Name())
			return "", err
		}
	}
	jdtFiles.Store(abs, uri)
	return abs, nil
}

// jdtPath turns jdt://contents/<jar>/<package>/<Class>.class?... into a path
// in the cache folder.
func jdtPath(uri string) (string, error) {
	u, err := url.Parse(uri)
	if err != nil {
		return "", err
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 2 {
		return "", fmt.Errorf("unexpected class uri %s", uri)
	}
	for _, p := range parts {
		if p == "" || p == "." || p == ".." || strings.ContainsAny(p, `\:`) {
			return "", fmt.Errorf("unexpected class uri %s", uri)
		}
	}
	last := len(parts) - 1
	if name := strings.TrimSuffix(parts[last], ".class"); filepath.Ext(name) == "" {
		parts[last] = name + ".java"
	} else {
		parts[last] = name // already a source name, such as Extensions.kt
	}
	return filepath.Join(append([]string{javaDir(), "library"}, parts...)...), nil
}

// ---------------------------------------------------------------- project & JDK discovery

func javaDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		home = os.TempDir()
	}
	return filepath.Join(home, ".javelin", "java")
}

func workspaceKey(root string) string {
	h := uint64(14695981039346656037)
	for i := 0; i < len(root); i++ {
		h = (h ^ uint64(root[i])) * 1099511628211
	}
	return fmt.Sprintf("%s-%016x", filepath.Base(root), h)
}

func isBuildFile(p string) bool {
	switch p[strings.LastIndexAny(p, `/\`)+1:] {
	case "pom.xml", "build.gradle", "build.gradle.kts", "settings.gradle", "settings.gradle.kts",
		"gradle.properties", "gradle-wrapper.properties", "libs.versions.toml":
		return true
	}
	return false
}

func exists(elem ...string) bool {
	_, err := os.Stat(filepath.Join(elem...))
	return err == nil
}

func hasGradle(root string) bool {
	return exists(root, "build.gradle") || exists(root, "build.gradle.kts") ||
		exists(root, "settings.gradle") || exists(root, "settings.gradle.kts")
}

// hasBuildFile looks two levels down too, for repositories of several projects.
func hasBuildFile(root string) bool {
	if exists(root, "pom.xml") || hasGradle(root) {
		return true
	}
	for _, pat := range []string{"*/pom.xml", "*/build.gradle*", "*/*/pom.xml", "*/*/build.gradle*"} {
		if hits, _ := filepath.Glob(filepath.Join(root, pat)); len(hits) > 0 {
			return true
		}
	}
	return false
}

var javaPackage = regexp.MustCompile(`(?m)^\s*package\s+([\w.]+)\s*;`)

// scanJava lists Java and build files with their modification times, and the
// source folders the packages imply (absolute path minus package path),
// relative to root.
func scanJava(root string) (map[string]int64, []string) {
	files := map[string]int64{}
	rootSet := map[string]bool{}
	doneDir := map[string]bool{}
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if p == root {
				return nil
			}
			switch name {
			case "node_modules", "target", "bin", "out":
				return fs.SkipDir
			case "build":
				// Build output, unless it is a package called "build".
				if !strings.Contains(filepath.ToSlash(p), "/java/") {
					return fs.SkipDir
				}
			}
			if strings.HasPrefix(name, ".") {
				return fs.SkipDir
			}
			return nil
		}
		isJava := strings.HasSuffix(name, ".java")
		if !isJava && !isBuildFile(name) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		files[p] = info.ModTime().UnixNano()
		dir := filepath.Dir(p)
		if !isJava || doneDir[dir] || name == "package-info.java" || name == "module-info.java" {
			return nil
		}
		doneDir[dir] = true
		data, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		src := dir
		if match := javaPackage.FindSubmatch(data); match != nil {
			pkg := string(filepath.Separator) + strings.ReplaceAll(string(match[1]), ".", string(filepath.Separator))
			src = strings.TrimSuffix(dir, pkg)
		}
		if rel, err := filepath.Rel(root, src); err == nil && !strings.HasPrefix(rel, "..") {
			rootSet[filepath.ToSlash(rel)] = true
		}
		return nil
	})
	// Source folders may not nest: keep the inner ones.
	var roots []string
	for a := range rootSet {
		outer := false
		for b := range rootSet {
			if a != b && (a == "." || strings.HasPrefix(b, a+"/")) {
				outer = true
			}
		}
		if !outer {
			roots = append(roots, a)
		}
	}
	sort.Strings(roots)
	return files, roots
}

func holdsJava(dir string) bool {
	found := false
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".java") {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	return found
}

type jdk struct {
	home  string
	major int
}

var javaVersionLine = regexp.MustCompile(`(?m)^JAVA_VERSION="(?:1\.)?(\d+)`)

func jdkMajor(home string) int {
	if home == "" {
		return 0
	}
	data, err := os.ReadFile(filepath.Join(home, "release"))
	if err != nil {
		return 0
	}
	if m := javaVersionLine.FindSubmatch(data); m != nil {
		n, _ := strconv.Atoi(string(m[1]))
		return n
	}
	return 0
}

// findJDKs lists installed JDKs, newest first.
func findJDKs() []jdk {
	home, _ := os.UserHomeDir()
	pats := []string{
		filepath.Join(home, ".sdkman/candidates/java/*"),
		filepath.Join(home, ".gradle/jdks/*"),
		filepath.Join(home, ".gradle/jdks/*/*/Contents/Home"),
	}
	switch runtime.GOOS {
	case "darwin":
		pats = append(pats,
			filepath.Join(home, "Library/Java/JavaVirtualMachines/*/Contents/Home"),
			"/Library/Java/JavaVirtualMachines/*/Contents/Home",
			"/opt/homebrew/opt/openjdk*/libexec/openjdk.jdk/Contents/Home",
			"/usr/local/opt/openjdk*/libexec/openjdk.jdk/Contents/Home")
	case "windows":
		pf := os.Getenv("ProgramFiles")
		pats = append(pats, filepath.Join(pf, "Java", "*"), filepath.Join(pf, "Eclipse Adoptium", "*"))
	default:
		pats = append(pats, "/usr/lib/jvm/*")
	}
	homes := []string{os.Getenv("JAVA_HOME")}
	for _, p := range pats {
		hits, _ := filepath.Glob(p)
		homes = append(homes, hits...)
	}
	seen := map[string]bool{}
	var out []jdk
	for _, h := range homes {
		real, err := filepath.EvalSymlinks(h)
		if h == "" || err != nil || seen[real] {
			continue
		}
		seen[real] = true
		if v := jdkMajor(h); v >= 8 {
			out = append(out, jdk{h, v})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].major > out[j].major })
	return out
}

var gradleDist = regexp.MustCompile(`gradle-(\d+)\.(\d+)`)

// gradleVersion reads the wrapper's version, or 0, 0 without one.
func gradleVersion(root string) (major, minor int) {
	data, err := os.ReadFile(filepath.Join(root, "gradle", "wrapper", "gradle-wrapper.properties"))
	if err != nil {
		return 0, 0
	}
	if m := gradleDist.FindSubmatch(data); m != nil {
		major, _ = strconv.Atoi(string(m[1]))
		minor, _ = strconv.Atoi(string(m[2]))
	}
	return major, minor
}

// gradleMaxJava is the newest Java a Gradle version runs on, from
// https://docs.gradle.org/current/userguide/compatibility.html
func gradleMaxJava(major, minor int) int {
	table := []struct{ major, minor, java int }{
		{9, 8, 27}, {9, 4, 26}, {9, 1, 25}, {8, 14, 24}, {8, 10, 23}, {8, 8, 22}, {8, 5, 21},
		{8, 3, 20}, {7, 6, 19}, {7, 5, 18}, {7, 3, 17}, {7, 0, 16}, {6, 7, 15}, {6, 3, 14},
		{6, 0, 13}, {5, 4, 12}, {5, 0, 11},
	}
	for _, r := range table {
		if major > r.major || major == r.major && minor >= r.minor {
			return r.java
		}
	}
	return 8
}

// gradleJDK picks the newest installed JDK the project's Gradle can run on.
func gradleJDK(root string, jdks []jdk) string {
	major, minor := gradleVersion(root)
	top, low := 21, 17 // no wrapper: safe range for the Gradle jdtls brings
	if major > 0 {
		top, low = gradleMaxJava(major, minor), 8
		if major >= 9 {
			low = 17
		}
	}
	for _, k := range jdks {
		if k.major <= top && k.major >= low {
			return k.home
		}
	}
	return ""
}

// gradleBlocked explains why a Gradle build cannot possibly be imported here,
// so px0 can skip a download and an import that are bound to fail.
func gradleBlocked(root string, jdks []jdk) string {
	major, minor := gradleVersion(root)
	if major == 0 || !hasGradle(root) || exists(root, "pom.xml") || gradleJDK(root, jdks) != "" {
		return ""
	}
	return fmt.Sprintf("this project uses Gradle %d.%d, which runs on Java %d or older, and no such JDK is installed",
		major, minor, gradleMaxJava(major, minor))
}

// lombokJar finds the agent that lets jdtls see Lombok's generated members.
func lombokJar() string {
	if own := filepath.Join(javaDir(), "lombok.jar"); exists(own) {
		return own
	}
	home, _ := os.UserHomeDir()
	best, bestV := "", 0
	for _, pat := range []string{
		".m2/repository/org/projectlombok/lombok/*/lombok-*.jar",
		".gradle/caches/modules-2/files-2.1/org.projectlombok/lombok/*/*/lombok-*.jar",
	} {
		hits, _ := filepath.Glob(filepath.Join(home, pat))
		for _, h := range hits {
			v := 0
			name := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(h), "lombok-"), ".jar")
			parts := strings.Split(name, ".")
			if len(parts) != 3 {
				continue // sources, javadoc
			}
			for _, p := range parts {
				n, err := strconv.Atoi(p)
				if err != nil {
					v = 0
					break
				}
				v = v*1000 + n
			}
			if v > bestV {
				best, bestV = h, v
			}
		}
	}
	return best
}
