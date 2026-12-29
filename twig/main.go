// Twig is a small, friendly Git client. It serves its interface on localhost
// and does all the work with the git that is already installed.
package main

import (
	"context"
	"crypto/rand"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func main() {
	port := flag.String("port", "", "port to listen on (default 7421, or a free one if that is taken)")
	noOpen := flag.Bool("no-open", false, "do not open a browser")
	app := flag.Bool("app", false, "run inside the desktop app: exit when stdin closes")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage: twig [options] [repository]")
		flag.PrintDefaults()
	}
	flag.Parse()

	s := &Server{token: os.Getenv("TWIG_TOKEN"), repos: map[string]*Repo{}}
	if s.token == "" {
		s.token = rand.Text()
	}
	if flag.NArg() > 0 {
		s.start, _ = filepath.Abs(flag.Arg(0))
	} else if wd, err := os.Getwd(); err == nil && !*app {
		if r, err := openRepo(wd); err == nil {
			s.start = r.Root
		}
	}
	if *app {
		useLoginPath()
	}
	var l net.Listener
	var err error
	if *port != "" {
		l, err = s.listen(*port)
	} else if l, err = s.listen("7421"); err != nil { // a steady address lets the browser remember the theme
		l, err = s.listen("0")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "twig:", err)
		os.Exit(1)
	}
	url := "http://127.0.0.1:" + s.port + "/#" + s.token
	fmt.Println(url)
	if *app {
		go func() { // the window owns this process: when it goes, so do we
			_, _ = io.Copy(io.Discard, os.Stdin)
			os.Exit(0)
		}()
	} else if !*noOpen {
		openBrowser(url)
	}
	srv := &http.Server{Handler: s.handler(), ReadHeaderTimeout: 10 * time.Second}
	fmt.Fprintln(os.Stderr, "twig:", srv.Serve(l))
	os.Exit(1)
}

// useLoginPath: apps opened from Finder get a bare PATH, which hides tools that
// hooks and credential helpers need (node, gh, git-lfs).
func useLoginPath() {
	sh := os.Getenv("SHELL")
	if sh == "" || runtime.GOOS == "windows" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, sh, "-ilc", `printf '\n__TWIG__%s' "$PATH"`)
	isolate(c)
	c.WaitDelay = time.Second
	out, err := c.Output()
	if _, p, ok := strings.Cut(string(out), "__TWIG__"); err == nil && ok && p != "" {
		os.Setenv("PATH", strings.TrimSpace(p))
	}
}

func openBrowser(url string) {
	switch runtime.GOOS {
	case "darwin":
		_ = exec.Command("open", url).Start()
	case "windows":
		_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	default:
		_ = exec.Command("xdg-open", url).Start()
	}
}
