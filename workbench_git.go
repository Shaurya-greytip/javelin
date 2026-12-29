package main

// The Git view of a project tab is Twig, a separate small Git client, started
// per project when it is first shown. Twig refuses to be framed, so it is
// served to the page through a second local port that allows exactly the
// workbench's own origin to frame it. Its access token still guards it.

import (
	"bufio"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const wbTwigStart = 15 * time.Second

type wbTwig struct {
	token  string
	origin string // the page allowed to frame it
	port   int    // of the framing proxy
	stdin  io.Closer
	srv    *http.Server
	done   chan struct{}
}

type wbTwigs struct {
	mu     sync.Mutex
	byID   map[string]*wbTwig
	closed bool
}

// findTwig looks for the Twig binary: $JAVELIN_TWIG, the PATH, the twig
// folder in this repository or beside it, one bundled with px0, then Twig's own Mac app.
func findTwig(exe string) string {
	if p := os.Getenv("JAVELIN_TWIG"); p != "" {
		return p
	}
	if p, err := exec.LookPath("twig"); err == nil {
		return p
	}
	name := "twig"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	home, _ := os.UserHomeDir()
	var places []string
	// Up from px0 itself, or from px0/dist/Javelin.app/Contents/Resources/px0.
	for i, d := 0, filepath.Dir(exe); i < 6; i, d = i+1, filepath.Dir(d) {
		places = append(places, filepath.Join(d, "twig", name))
	}
	for _, p := range append(places,
		filepath.Join(filepath.Dir(exe), name),
		"/Applications/Twig.app/Contents/Resources/twig",
		filepath.Join(home, "Applications/Twig.app/Contents/Resources/twig"),
	) {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

// open returns the running Twig of a project, starting it if need be.
func (t *wbTwigs) open(it wbItem, bin, origin string) (*wbTwig, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return nil, errors.New("Javelin is shutting down")
	}
	if tw := t.byID[it.ID]; tw != nil {
		select {
		case <-tw.done:
		default:
			if tw.origin == origin {
				return tw, nil
			}
			tw.stop() // px0 is open under another address now
		}
	}
	tw, err := startTwig(bin, it.Path, origin)
	if err != nil {
		return nil, err
	}
	t.byID[it.ID] = tw
	return tw, nil
}

func startTwig(bin, dir, origin string) (*wbTwig, error) {
	tw := &wbTwig{token: rand.Text(), origin: origin, done: make(chan struct{})}
	// -app ties it to its stdin, so it cannot outlive px0.
	cmd := exec.Command(bin, "-app", "-port", "0", dir)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "TWIG_TOKEN="+tw.token)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	tw.stdin = stdin
	addr := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(stdout).ReadString('\n')
		addr <- strings.TrimSpace(line)
		io.Copy(io.Discard, stdout)
		cmd.Wait()
		close(tw.done)
	}()
	var target *url.URL
	select {
	case line := <-addr:
		target, err = url.Parse(line)
		if err != nil || target.Host == "" {
			err = errors.New("Twig did not start")
		}
	case <-time.After(wbTwigStart):
		err = errors.New("Twig took too long to start")
	}
	if err == nil {
		err = tw.serve(target)
	}
	if err != nil {
		tw.stop()
		return nil, err
	}
	return tw, nil
}

func (tw *wbTwig) serve(target *url.URL) error {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	tw.port = ln.Addr().(*net.TCPAddr).Port
	tw.srv = &http.Server{Handler: twigProxy(target.Host, tw.port, tw.origin), ReadHeaderTimeout: 10 * time.Second}
	go tw.srv.Serve(ln)
	go func() {
		<-tw.done
		tw.srv.Close()
	}()
	return nil
}

func twigProxy(twig string, port int, origin string) http.Handler {
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(&url.URL{Scheme: "http", Host: twig})
			pr.Out.Host = twig
		},
		ModifyResponse: func(r *http.Response) error {
			allowFraming(r.Header, origin)
			return nil
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Twig's own check against DNS rebinding sees the rewritten Host, so
		// it has to be made here.
		if r.Host != fmt.Sprintf("127.0.0.1:%d", port) && r.Host != fmt.Sprintf("localhost:%d", port) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		proxy.ServeHTTP(w, r)
	})
}

// allowFraming lets one origin, and no other, show a page in a frame.
func allowFraming(h http.Header, origin string) {
	if csp := h.Get("Content-Security-Policy"); csp != "" {
		h.Set("Content-Security-Policy", strings.Replace(csp, "frame-ancestors 'none'", "frame-ancestors "+origin, 1))
	}
}

func (tw *wbTwig) stop() { tw.stdin.Close() }

func (t *wbTwigs) stop(id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if tw := t.byID[id]; tw != nil {
		tw.stop()
		delete(t.byID, id)
	}
}

func (t *wbTwigs) close() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.closed = true
	for _, tw := range t.byID {
		tw.stop()
	}
}

// handleGit starts Twig for a project and says where to load it from.
func (wb *workbench) handleGit(w http.ResponseWriter, r *http.Request) {
	it, ok := wb.appPost(w, r)
	if !ok {
		return
	}
	if !gitAvailable(it.Path) {
		fail(w, http.StatusBadRequest, "This project is not in a Git repository.")
		return
	}
	bin := findTwig(wb.exe)
	if bin == "" {
		fail(w, http.StatusBadRequest, "Twig was not found. Run make build in the Javelin folder, put it on your PATH, or set JAVELIN_TWIG to it.")
		return
	}
	tw, err := wb.twigs.open(it, bin, "http://"+r.Host)
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]any{"port": tw.port, "token": tw.token})
}

// workbenchPagePolicy is the page's own policy: it shows workspaces and Twig
// in frames.
func workbenchPagePolicy() string {
	return contentSecurityPolicy + " frame-src 'self' http://127.0.0.1:* http://localhost:*;"
}
