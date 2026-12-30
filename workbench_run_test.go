package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestBootModules(t *testing.T) {
	app := "package a;\n@SpringBootApplication\npublic class A {}\n"
	root := writeTree(t, map[string]string{
		"pom.xml":                         "",
		"api/pom.xml":                     "",
		"api/src/main/java/A.java":        app,
		"api/src/test/java/T.java":        app,
		"lib/pom.xml":                     "",
		"lib/src/main/java/L.java":        "// @SpringBootApplication\nclass L {}",
		"api/target/src/main/java/A.java": app,
	})
	if got := bootModules(root); !reflect.DeepEqual(got, []string{"api"}) {
		t.Errorf("bootModules = %v", got)
	}
	if got := bootModules(filepath.Join(root, "api")); !reflect.DeepEqual(got, []string{"."}) {
		t.Errorf("bootModules(api) = %v", got)
	}
	if got := projectsIn(root); !reflect.DeepEqual(got, []string{root}) {
		t.Errorf("projectsIn(project) = %v", got)
	}
}

func TestProjectsInFolder(t *testing.T) {
	root := writeTree(t, map[string]string{"a/pom.xml": "", "b/build.gradle": "", "c/readme": "", ".d/pom.xml": ""})
	want := []string{filepath.Join(root, "a"), filepath.Join(root, "b")}
	if got := projectsIn(root); !reflect.DeepEqual(got, want) {
		t.Errorf("projectsIn = %v, want %v", got, want)
	}
}

func TestAppLogParsing(t *testing.T) {
	for line, port := range map[string]int{
		"o.s.b.w.embedded.tomcat.TomcatWebServer  : Tomcat started on port 8081 (http) with context path '/'": 8081,
		"TomcatWebServer  : Tomcat started on port(s): 9090 (http) with context path ''":                      9090,
		"TomcatWebServer  : Tomcat initialized with port 8080 (http)":                                         0,
	} {
		app := &wbApp{state: "starting"}
		app.add(line)
		app.add("Tomcat started on port 7000 (http)")
		if port == 0 {
			port = 7000
		}
		if app.port != port {
			t.Errorf("%q: port %d, want %d", line, app.port, port)
		}
	}
	app := &wbApp{state: "starting"}
	app.add("\x1b[32m INFO\x1b[0m com.example.App : Started App in 1.9 seconds (process running for 2.2)")
	if app.state != "running" || strings.Contains(app.log[0], "\x1b") {
		t.Errorf("state %q, log %q", app.state, app.log[0])
	}
	for i := 0; i < wbAppLogLines+5; i++ {
		app.add("x")
	}
	if len(app.log) != wbAppLogLines || app.dropped != 6 {
		t.Errorf("kept %d, dropped %d", len(app.log), app.dropped)
	}
	app = &wbApp{log: []string{"ERROR x", "Description:", "", "Web server failed to start. Port 8080 was already in use."}}
	if got := app.failure(); !strings.HasPrefix(got, "Web server failed") {
		t.Errorf("failure = %q", got)
	}
}

func TestMavenJDK(t *testing.T) {
	jdks := []jdk{{"/27", 27}, {"/21", 21}, {"/17", 17}}
	root := writeTree(t, map[string]string{"pom.xml": "<java.version>21</java.version>"})
	if got := mavenJDK(jdks, root); got != "/21" {
		t.Errorf("mavenJDK = %q", got)
	}
}

func TestAppsAreLocalOnly(t *testing.T) {
	wb := &workbench{store: &wbStore{path: filepath.Join(t.TempDir(), "w.json")}, apps: wbApps{byID: map[string]*wbApp{}}}
	post := func(remote, host, origin string) int {
		r := httptest.NewRequest("POST", "http://"+host+"/api/wb/app/start", strings.NewReader(`{"id":"x"}`))
		r.RemoteAddr = remote
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		wb.handleAppStart(w, r)
		return w.Code
	}
	if c := post("192.168.1.9:5", "192.168.1.2:7777", "http://192.168.1.2:7777"); c != 403 {
		t.Errorf("from the network: %d", c)
	}
	if c := post("127.0.0.1:5", "127.0.0.1:7777", "http://evil.example"); c != 403 {
		t.Errorf("from another site: %d", c)
	}
	if c := post("127.0.0.1:5", "127.0.0.1:7777", "http://127.0.0.1:7777"); c != 404 {
		t.Errorf("from the page, unknown id: %d", c)
	}
}

func TestRunCommand(t *testing.T) {
	app := "@SpringBootApplication\nclass A {}\n"
	mvn := writeTree(t, map[string]string{"pom.xml": "", "mvnw": "", "mvnw.cmd": "", "src/main/java/A.java": app})
	os.Chmod(filepath.Join(mvn, "mvnw"), 0o755)
	cmd, err := runCommand(mvn, os.Environ())
	if err != nil || !strings.HasPrefix(filepath.Base(cmd.Path), "mvnw") || cmd.Args[len(cmd.Args)-1] != "spring-boot:run" {
		t.Errorf("maven: %v, %v", cmd, err)
	}
	two := writeTree(t, map[string]string{"a/pom.xml": "", "a/src/main/java/A.java": app, "b/pom.xml": "", "b/src/main/java/B.java": app})
	if _, err := runCommand(two, os.Environ()); err == nil || !strings.Contains(err.Error(), "a, b") {
		t.Errorf("two apps: %v", err)
	}
	if _, err := runCommand(t.TempDir(), os.Environ()); err == nil {
		t.Error("an empty folder should have nothing to run")
	}
}

func TestTwigProxy(t *testing.T) {
	var host string
	twig := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host = r.Host
		w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	}))
	defer twig.Close()
	addr := strings.TrimPrefix(twig.URL, "http://")
	h := twigProxy(addr, 5000, "http://localhost:7777")
	get := func(host string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "http://"+host+"/", nil))
		return w
	}
	if w := get("evil.example:5000"); w.Code != 403 || host != "" {
		t.Errorf("another host name got %d", w.Code)
	}
	w := get("localhost:5000")
	if csp := w.Header().Get("Content-Security-Policy"); w.Code != 200 || host != addr || csp != "default-src 'none'; frame-ancestors http://localhost:7777" {
		t.Errorf("code %d, host %q, policy %q", w.Code, host, csp)
	}
}
