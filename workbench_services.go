package main

// The Services panel: Homebrew services and Docker containers, listed and
// controlled through the brew and docker commands. Nothing is configured in
// px0; what the commands report is what the page shows.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	wbListTimeout   = 15 * time.Second
	wbActionTimeout = 90 * time.Second
	wbLogBytes      = 128 << 10
)

type wbService struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	State  string `json:"state"` // "running", "stopped" or "failed"
	Detail string `json:"detail,omitempty"`
	Ports  []int  `json:"ports,omitempty"`
	Group  string `json:"group,omitempty"` // Docker Compose project
}

type wbServiceSource struct {
	Source string      `json:"source"`
	Note   string      `json:"note,omitempty"`   // why there is no list
	Engine bool        `json:"engine,omitempty"` // Docker can be started from here
	Items  []wbService `json:"items"`
}

// serviceTool runs one of the commands. Paths are looked up on each use, so a
// tool installed while px0 runs is found.
type serviceTool struct {
	name   string
	places []string // where it lives when it is not on the PATH
}

var (
	brewTool   = serviceTool{"brew", []string{"/opt/homebrew/bin/brew", "/usr/local/bin/brew", "/home/linuxbrew/.linuxbrew/bin/brew"}}
	dockerTool = serviceTool{"docker", []string{"~/.docker/bin/docker", "/Applications/Docker.app/Contents/Resources/bin/docker", "/usr/local/bin/docker"}}
)

func (t serviceTool) path() string {
	if p, err := exec.LookPath(t.name); err == nil {
		return p
	}
	home, _ := os.UserHomeDir()
	for _, p := range t.places {
		if rest, ok := strings.CutPrefix(p, "~"); ok {
			p = home + rest
		}
		if exists(p) {
			return p
		}
	}
	return ""
}

// run returns what the command printed, or its complaint as the error.
func (t serviceTool) run(ctx context.Context, args ...string) ([]byte, []byte, error) {
	bin := t.path()
	if bin == "" {
		return nil, nil, errors.New(t.name + " is not installed")
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = append(os.Environ(), "HOMEBREW_NO_AUTO_UPDATE=1", "HOMEBREW_NO_ENV_HINTS=1",
		// docker finds its own helpers next to itself
		"PATH="+filepath.Dir(bin)+string(os.PathListSeparator)+os.Getenv("PATH"))
	cmd.WaitDelay = time.Second
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		err = errors.New(t.name + " did not answer in time")
	} else if err != nil {
		if s := strings.TrimSpace(ansiCodes.ReplaceAllString(errOut.String(), "")); s != "" {
			err = errors.New(s)
		}
	}
	return out.Bytes(), errOut.Bytes(), err
}

/* ---------- listing ---------- */

func listBrew(ctx context.Context) wbServiceSource {
	src := wbServiceSource{Source: "brew", Items: []wbService{}}
	out, _, err := brewTool.run(ctx, "services", "list", "--json")
	if err == nil {
		src.Items, err = parseBrew(out)
	}
	if err != nil {
		src.Note = err.Error()
	}
	return src
}

func parseBrew(out []byte) ([]wbService, error) {
	var rows []struct {
		Name     string `json:"name"`
		Status   string `json:"status"`
		ExitCode *int   `json:"exit_code"`
	}
	items := []wbService{}
	if out = bytes.TrimSpace(out); len(out) == 0 {
		return items, nil
	}
	if err := json.Unmarshal(out, &rows); err != nil {
		return items, errors.New("brew services gave an answer Javelin does not understand")
	}
	for _, r := range rows {
		s := wbService{ID: r.Name, Name: r.Name, State: "stopped"}
		switch r.Status {
		case "started":
			s.State = "running"
		case "error":
			s.State, s.Detail = "failed", "error"
			if r.ExitCode != nil {
				s.Detail = "exited with code " + strconv.Itoa(*r.ExitCode)
			}
		case "scheduled", "other", "unknown":
			s.Detail = r.Status
		}
		items = append(items, s)
	}
	return items, nil
}

func listDocker(ctx context.Context) wbServiceSource {
	src := wbServiceSource{Source: "docker", Items: []wbService{}}
	out, _, err := dockerTool.run(ctx, "ps", "--all", "--no-trunc", "--format", "{{json .}}")
	if err != nil {
		src.Note = err.Error()
		if engineOff(src.Note) {
			src.Note, src.Engine = "Docker is not running.", dockerApp() != ""
		}
		return src
	}
	src.Items = parseDocker(out)
	return src
}

func engineOff(msg string) bool {
	msg = strings.ToLower(msg)
	return strings.Contains(msg, "cannot connect to the docker daemon") || strings.Contains(msg, "is the docker daemon running") ||
		strings.Contains(msg, "failed to connect to the docker api")
}

// dockerApp is the Mac app that runs the engine, if there is one.
func dockerApp() string {
	if runtime.GOOS != "darwin" {
		return ""
	}
	for _, name := range []string{"Docker", "OrbStack", "Rancher Desktop"} {
		if exists("/Applications/" + name + ".app") {
			return name
		}
	}
	return ""
}

var dockerPort = regexp.MustCompile(`:(\d+)->`)

func parseDocker(out []byte) []wbService {
	items := []wbService{}
	for _, line := range bytes.Split(out, []byte("\n")) {
		var r struct{ ID, Names, Image, State, Status, Ports, Labels string }
		if json.Unmarshal(line, &r) != nil || r.ID == "" {
			continue
		}
		s := wbService{ID: r.ID, Name: r.Names, State: "stopped", Detail: r.Image + " · " + r.Status}
		switch r.State {
		case "running", "restarting", "paused":
			s.State = "running"
		case "dead":
			s.State = "failed"
		}
		for _, m := range dockerPort.FindAllStringSubmatch(r.Ports, -1) {
			if p, _ := strconv.Atoi(m[1]); !slices.Contains(s.Ports, p) { // IPv4 and IPv6 repeat it
				s.Ports = append(s.Ports, p)
			}
		}
		for _, l := range strings.Split(r.Labels, ",") {
			if v, ok := strings.CutPrefix(l, "com.docker.compose.project="); ok {
				s.Group = v
			}
		}
		items = append(items, s)
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.Group != b.Group {
			return a.Group < b.Group
		}
		return a.Name < b.Name
	})
	return items
}

func listService(ctx context.Context, source string) (wbServiceSource, error) {
	ctx, cancel := context.WithTimeout(ctx, wbListTimeout)
	defer cancel()
	switch source {
	case "brew":
		return listBrew(ctx), nil
	case "docker":
		return listDocker(ctx), nil
	}
	return wbServiceSource{}, errors.New("unknown kind of service")
}

/* ---------- acting ---------- */

// serviceArgs builds the command for an action on services that were listed
// just now, so that nothing else ever reaches the command line.
func serviceArgs(list wbServiceSource, action string, ids []string) ([][]string, error) {
	if action != "start" && action != "stop" && action != "restart" {
		return nil, errors.New("unknown action")
	}
	if len(ids) == 0 {
		return nil, errors.New("no service was named")
	}
	for _, id := range ids {
		if strings.HasPrefix(id, "-") || !slices.ContainsFunc(list.Items, func(s wbService) bool { return s.ID == id }) {
			return nil, errors.New("that service is no longer there")
		}
	}
	if list.Source == "docker" {
		return [][]string{append([]string{action}, ids...)}, nil
	}
	var cmds [][]string
	for _, id := range ids {
		cmds = append(cmds, []string{"services", action, id})
	}
	return cmds, nil
}

func toolOf(source string) serviceTool {
	if source == "docker" {
		return dockerTool
	}
	return brewTool
}

// serviceLog returns the end of a service's log.
func serviceLog(ctx context.Context, list wbServiceSource, id string) (string, error) {
	if _, err := serviceArgs(list, "start", []string{id}); err != nil { // checks the id
		return "", err
	}
	if list.Source == "docker" {
		out, errOut, err := dockerTool.run(ctx, "logs", "--tail", "500", id)
		if err != nil {
			return "", err
		}
		// Many images log to stderr. The two streams cannot be put back in order.
		return ansiCodes.ReplaceAllString(string(out)+string(errOut), ""), nil
	}
	out, _, err := brewTool.run(ctx, "services", "info", id, "--json")
	if err != nil {
		return "", err
	}
	var info []struct {
		Log string `json:"log_path"`
		Err string `json:"error_log_path"`
	}
	if json.Unmarshal(out, &info) != nil || len(info) == 0 {
		return "", errors.New("brew did not say where the log is")
	}
	text := ""
	for i, p := range []string{info[0].Log, info[0].Err} {
		if p == "" || i == 1 && p == info[0].Log {
			continue
		}
		if t, err := fileTail(p, wbLogBytes); err == nil {
			text += t
		}
	}
	return ansiCodes.ReplaceAllString(text, ""), nil
}

func fileTail(p string, n int64) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	if st.Size() > n {
		f.Seek(-n, io.SeekEnd)
	}
	b, err := io.ReadAll(io.LimitReader(f, n))
	return strings.ToValidUTF8(string(b), ""), err
}

/* ---------- HTTP ---------- */

func (wb *workbench) handleServices(w http.ResponseWriter, r *http.Request) {
	if !trustedGet(w, r) || !localRunner(w, r) {
		return
	}
	names := []string{"brew", "docker"}
	out := make([]wbServiceSource, len(names))
	var wg sync.WaitGroup
	for i, n := range names {
		wg.Add(1)
		go func() { defer wg.Done(); out[i], _ = listService(r.Context(), n) }()
	}
	wg.Wait()
	writeJSON(w, map[string]any{"sources": out})
}

func (wb *workbench) handleServiceAction(w http.ResponseWriter, r *http.Request) {
	if !localPost(w, r) || !localRunner(w, r) {
		return
	}
	var body struct {
		Source string   `json:"source"`
		Action string   `json:"action"`
		IDs    []string `json:"ids"`
	}
	if readJSONBody(r, &body) != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	// Leaving the page must not cut a database's shutdown short.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), wbActionTimeout)
	defer cancel()
	if body.Source == "docker" && body.Action == "start-engine" {
		app := dockerApp()
		if app == "" {
			fail(w, http.StatusBadRequest, "no Docker app was found to start")
			return
		}
		if err := exec.CommandContext(ctx, "open", "-g", "-a", app).Run(); err != nil {
			fail(w, http.StatusInternalServerError, app+" could not be opened: "+err.Error())
			return
		}
		writeJSON(w, map[string]any{"ok": true})
		return
	}
	list, err := listService(ctx, body.Source)
	if err == nil && list.Note != "" {
		err = errors.New(list.Note)
	}
	var cmds [][]string
	if err == nil {
		cmds, err = serviceArgs(list, body.Action, body.IDs)
	}
	for _, args := range cmds {
		if err == nil {
			_, _, err = toolOf(body.Source).run(ctx, args...)
		}
	}
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (wb *workbench) handleServiceLog(w http.ResponseWriter, r *http.Request) {
	if !trustedGet(w, r) || !localRunner(w, r) {
		return
	}
	q := r.URL.Query()
	ctx, cancel := context.WithTimeout(r.Context(), 2*wbListTimeout)
	defer cancel()
	list, err := listService(ctx, q.Get("source"))
	text := ""
	if err == nil {
		text, err = serviceLog(ctx, list, q.Get("id"))
	}
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, map[string]any{"text": text})
}
