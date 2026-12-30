package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkbenchExportImport(t *testing.T) {
	st := newTestStore(t)
	wb := &workbench{store: st}
	mkdir := func(p string) string {
		t.Helper()
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	setHome := func(p string) { t.Setenv("HOME", p); t.Setenv("USERPROFILE", p) }
	post := func(body, from string) (int, map[string]any) {
		r := httptest.NewRequest("POST", "http://localhost/api/wb/import", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "http://localhost")
		r.RemoteAddr = from
		w := httptest.NewRecorder()
		wb.handleImport(w, r)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	const local = "127.0.0.1:5"

	first := mkdir(filepath.Join(t.TempDir(), "first"))
	setHome(first)
	api := wbDirItem(mkdir(filepath.Join(first, "w", "api")))
	api.Pinned, api.LastOpened = true, 9
	api.Run = &wbRun{Command: "make run", Stop: "make stop", Port: 8081}
	gone := wbDirItem(mkdir(filepath.Join(first, "w", "gone")))
	pr := wbPRItem(PRTarget{Provider: "github", Owner: "o", Repo: "r", Number: 1, URL: "u"})
	if err := st.Update(func(f *wbFile) { f.Items = []wbItem{api, gone, pr} }); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(exportProjects(st.Load()))
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"javelinProjects":1,"projects":[{"path":"~/w/api","pinned":true,"command":"make run","stop":"make stop","port":8081},{"path":"~/w/gone"}]}`; string(b) != want {
		t.Fatalf("got  %s\nwant %s", b, want)
	}

	// The other computer: another home folder, and only one of the projects.
	second := mkdir(filepath.Join(t.TempDir(), "second"))
	setHome(second)
	here := wbDirItem(mkdir(filepath.Join(second, "w", "api")))
	if err := st.Update(func(f *wbFile) { f.Items = nil }); err != nil {
		t.Fatal(err)
	}
	code, out := post(string(b), local)
	if code != http.StatusOK || out["added"] != 1.0 || len(out["missing"].([]any)) != 1 {
		t.Fatalf("%d %v", code, out)
	}
	got, ok := st.Get(here.ID)
	if !ok || !got.Pinned || got.Run == nil || *got.Run != *api.Run {
		t.Fatalf("got %+v", got)
	}

	// Again: the file's settings win, but a project without any keeps its own.
	if code, out = post(`{"javelinProjects":1,"projects":[{"path":"~/w/api"}]}`, local); code != http.StatusOK || out["updated"] != 0.0 {
		t.Fatalf("%d %v", code, out)
	}
	if code, out = post(`{"javelinProjects":1,"projects":[{"path":"~/w/api","command":"new"}]}`, local); code != http.StatusOK || out["updated"] != 1.0 {
		t.Fatalf("%d %v", code, out)
	}
	if got, _ = st.Get(here.ID); !got.Pinned || got.Run.Command != "new" || len(st.Load().Items) != 1 {
		t.Fatalf("got %+v", got)
	}

	for _, bad := range []string{`{"projects":[]}`, `nonsense`, `{"javelinProjects":2}`, `{"javelinProjects":1,"projects":[{"path":"w/api"}]}`, `{"javelinProjects":1,"projects":[{"path":"~/w/api","port":70000}]}`} {
		if code, _ := post(bad, local); code != http.StatusBadRequest {
			t.Errorf("%s: got %d", bad, code)
		}
	}
	if code, _ := post(string(b), "10.0.0.9:5"); code != http.StatusForbidden {
		t.Errorf("from another computer: got %d", code)
	}
}
