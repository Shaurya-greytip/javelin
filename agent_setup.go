package main

// Setting up a coding agent from the page: which ones there are, whether each
// is installed and signed in, and a button that does the missing part. The
// work happens in a Terminal window, because installers and sign-ins ask
// questions that only the user can answer.

import (
	"context"
	_ "embed"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/px0-ai/harness"
)

// agentProduct is what the user knows a harness as, and how to get it going.
type agentProduct struct {
	Name, Label, By string
	install         string   // the vendor's own command for macOS and Linux
	installWin      string   // and for PowerShell
	login           []string // arguments that sign in
	status          []string // arguments that exit 0 when signed in; nil if there is no such command
}

var agentProducts = []agentProduct{
	{"claude", "Claude", "Claude Code",
		"curl -fsSL https://claude.ai/install.sh | bash", "irm https://claude.ai/install.ps1 | iex",
		[]string{"auth", "login"}, []string{"auth", "status"}},
	{"grok", "Grok Build", "formerly Cursor",
		"curl -fsSL https://x.ai/cli/unified/install.sh | bash", "irm https://x.ai/cli/unified/install.ps1 | iex",
		[]string{"login"}, nil},
	{"agy", "Gemini", "Google Antigravity",
		"curl -fsSL https://antigravity.google/cli/install.sh | bash", "irm https://antigravity.google/cli/install.ps1 | iex",
		[]string{"login"}, []string{"login", "--status"}},
}

func findAgentProduct(name string) *agentProduct {
	for i := range agentProducts {
		if agentProducts[i].Name == name {
			return &agentProducts[i]
		}
	}
	return nil
}

// grokArgs is Grok Build's headless command line, which the harness package
// does not know: it still has the command's older name, cursor-agent.
func grokArgs(model string) []string {
	args := []string{"grok", "--always-approve"}
	if model != "" {
		args = append(args, "--model", model)
	}
	return append(args, "-p", harness.Placeholder)
}

var (
	grokModelsMu   sync.Mutex
	grokModelsList []string // kept once known: asking takes seconds
	modelID        = regexp.MustCompile(`^[A-Za-z][\w./:\[\]-]*$`)
)

// discoverModels lists the models an installed agent offers. The harness
// package does not know Grok Build under its new name.
func discoverModels(ctx context.Context, name string) ([]string, error) {
	if name != "grok" {
		return harness.DiscoverModels(ctx, name)
	}
	grokModelsMu.Lock()
	defer grokModelsMu.Unlock()
	if grokModelsList != nil {
		return slices.Clone(grokModelsList), nil
	}
	bin, ok := harness.LookPath("grok")
	if !ok {
		return nil, errors.New("grok is not installed")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "models")
	cmd.WaitDelay = time.Second // it may leave its daemon running
	out, err := cmd.Output()
	list := parseGrokModels(string(out))
	if len(list) == 0 {
		if err == nil {
			err = errors.New("no models in the output of grok models")
		}
		return nil, err
	}
	grokModelsList = list
	return slices.Clone(list), nil
}

// parseGrokModels finds the model names in a listing for people: one on a
// line, perhaps with a bullet before it and a remark after it. Its layout is
// not documented, so prose is told apart by its shape.
func parseGrokModels(s string) []string {
	var list []string
	for _, line := range strings.Split(ansiCodes.ReplaceAllString(s, ""), "\n") {
		line = strings.TrimSpace(line)
		text := strings.TrimSpace(strings.TrimLeft(line, "-*•●○›>✓✔ \t"))
		f := strings.Fields(text)
		if len(f) == 0 || !modelID.MatchString(f[0]) || strings.HasSuffix(f[0], ":") || !strings.ContainsAny(f[0], "0123456789-/") {
			continue
		}
		rest := strings.TrimPrefix(text, f[0])
		remark := rest == "" || text != line || strings.HasPrefix(rest, "  ") || strings.HasPrefix(rest, "\t") || strings.HasPrefix(rest, " (") || strings.HasPrefix(rest, " - ")
		if remark && !slices.Contains(list, f[0]) {
			list = append(list, f[0])
		}
	}
	return list
}

// useBundledClaude: the Claude desktop app carries its own Claude Code, so
// someone who has the app need not install it again. An installed one wins.
func useBundledClaude() {
	if _, ok := harness.LookPath("claude"); ok || runtime.GOOS != "darwin" {
		return
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	if dir := bundledClaude(filepath.Join(home, "Library", "Application Support", "Claude", "claude-code")); dir != "" {
		os.Setenv("PATH", os.Getenv("PATH")+string(os.PathListSeparator)+dir)
	}
}

// bundledClaude returns the folder of the newest copy under root, or "".
func bundledClaude(root string) string {
	best, newest := "", time.Time{}
	for _, depth := range []string{"*", filepath.Join("*", "*")} {
		found, _ := filepath.Glob(filepath.Join(root, depth, "claude.app", "Contents", "MacOS", "claude"))
		for _, p := range found {
			if st, err := os.Stat(p); err == nil && st.Mode()&0o111 != 0 && st.ModTime().After(newest) {
				best, newest = filepath.Dir(p), st.ModTime()
			}
		}
	}
	return best
}

type agentSetupRow struct {
	Name      string `json:"name"`
	Label     string `json:"label"`
	By        string `json:"by"`
	Installed bool   `json:"installed"`
	SignedIn  *bool  `json:"signedIn"` // null when the agent cannot tell
	Install   string `json:"install,omitempty"`
}

// agentSetupRows checks every agent at once: each check starts a program.
func agentSetupRows(ctx context.Context) []agentSetupRow {
	useBundledClaude()
	rows := make([]agentSetupRow, len(agentProducts))
	var wg sync.WaitGroup
	for i, p := range agentProducts {
		bin, ok := harness.LookPath(p.Name)
		rows[i] = agentSetupRow{Name: p.Name, Label: p.Label, By: p.By, Installed: ok}
		if !ok {
			rows[i].Install = p.install
			if runtime.GOOS == "windows" {
				rows[i].Install = p.installWin
			}
			continue
		}
		if p.status == nil {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			err := exec.CommandContext(c, bin, p.status...).Run()
			var exit *exec.ExitError
			if c.Err() == nil && (err == nil || errors.As(err, &exit)) {
				in := err == nil
				rows[i].SignedIn = &in
			}
		}()
	}
	wg.Wait()
	// Agents without a button here still work once they are installed.
	for _, h := range harness.Detect(nil) {
		if h.Installed && findAgentProduct(h.Name) == nil {
			rows = append(rows, agentSetupRow{Name: h.Name, Label: h.Name, Installed: true})
		}
	}
	return rows
}

//go:embed agent_install.sh
var agentInstallScript string

// agentSetupScript installs p if it is missing, then signs in.
func agentSetupScript(p *agentProduct, bin string) string {
	var b strings.Builder
	b.WriteString("#!/bin/bash\nclear\necho 'Setting up " + p.Label + " (" + p.By + ") for Javelin.'\necho\n")
	b.WriteString("export PATH=\"$HOME/.local/bin:$PATH\"\n")
	if bin == "" {
		b.WriteString("set -o pipefail\ndo_install() { " + p.install + "; }\n" + agentInstallScript)
		b.WriteString("echo 'The download can be a few hundred MB, so this may take some minutes.'\necho\n")
		b.WriteString("if ! install_with_progress; then\n  echo\n  echo 'The installation failed. Nothing else was changed.'\n  exit 1\nfi\n")
		bin = p.Name
	}
	b.WriteString("echo 'Now sign in. Follow the steps below; your browser may open.'\necho\n")
	b.WriteString("if " + shellQuote(bin) + " " + strings.Join(p.login, " ") + "; then\n")
	b.WriteString("  echo\n  echo 'Done. Close this window and go back to Javelin.'\nelse\n  echo\n  echo 'Sign-in did not finish. Try again from the Agent menu in Javelin.'\nfi\n")
	return b.String()
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func (s *Server) handleAgentSetup(w http.ResponseWriter, r *http.Request) {
	if !s.agentOrFail(w) {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, map[string]any{"agents": agentSetupRows(r.Context()), "terminal": runtime.GOOS == "darwin"})
		return
	}
	if !localPost(w, r) {
		return
	}
	if !fromThisComputer(r) {
		fail(w, http.StatusForbidden, "agents can only be set up on the computer Javelin runs on")
		return
	}
	p := findAgentProduct(r.URL.Query().Get("name"))
	if p == nil || runtime.GOOS != "darwin" {
		fail(w, 400, "Javelin cannot set up this agent here")
		return
	}
	useBundledClaude()
	bin, _ := harness.LookPath(p.Name)
	dir := filepath.Join(workbenchStateDir(), "agents")
	file := filepath.Join(dir, "set-up-"+p.Name+".command")
	err := os.MkdirAll(dir, 0o700)
	if err == nil {
		err = os.WriteFile(file, []byte(agentSetupScript(p, bin)), 0o700)
	}
	if err == nil {
		err = exec.Command("open", file).Run()
	}
	if err != nil {
		fail(w, 500, "could not open Terminal: "+err.Error())
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// fromThisComputer looks past the workbench, which passes on who asked.
func fromThisComputer(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsLoopback() {
		return false
	}
	if via := r.Header.Get("X-Forwarded-For"); via != "" {
		ip := net.ParseIP(via)
		return ip != nil && ip.IsLoopback()
	}
	return true
}
