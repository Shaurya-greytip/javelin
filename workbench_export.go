package main

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// wbExport is the file that carries the project list to another computer. It
// is meant to be read and edited by hand. Pull requests are left out: they are
// worktrees of a clone here.
type wbExport struct {
	Javelin  int               `json:"javelinProjects"` // the format's version
	Projects []wbExportProject `json:"projects"`
}

type wbExportProject struct {
	Path   string `json:"path"` // ~/ when in the home folder, which differs between computers
	Pinned bool   `json:"pinned,omitempty"`
	wbRun
}

func exportProjects(f wbFile) wbExport {
	out := wbExport{Javelin: 1, Projects: []wbExportProject{}}
	for _, it := range f.Items {
		if it.Kind != "dir" {
			continue
		}
		p := wbExportProject{Path: filepath.ToSlash(tildePath(it.Path)), Pinned: it.Pinned}
		if it.Run != nil {
			p.wbRun = *it.Run
		}
		out.Projects = append(out.Projects, p)
	}
	return out
}

func (wb *workbench) handleExport(w http.ResponseWriter, r *http.Request) {
	if !trustedGet(w, r) || !localRunner(w, r) {
		return
	}
	writeJSON(w, exportProjects(wb.store.Load()))
}

// handleImport adds the file's projects to the list. For one that is already
// there the file's run settings win, and a pin is only ever added. Folders that
// are not on this computer are reported, not listed.
func (wb *workbench) handleImport(w http.ResponseWriter, r *http.Request) {
	if !localPost(w, r) || !localRunner(w, r) {
		return
	}
	var in wbExport
	if json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&in) != nil || in.Javelin == 0 {
		fail(w, http.StatusBadRequest, "this is not a Javelin projects file")
		return
	}
	if in.Javelin > 1 {
		fail(w, http.StatusBadRequest, "this file is from a newer Javelin; update this one first")
		return
	}
	missing := []string{}
	var items []wbItem
	now := time.Now().UnixMilli()
	for i, p := range in.Projects {
		dir := filepath.FromSlash(strings.TrimSpace(p.Path))
		if dir != "~" && !strings.HasPrefix(dir, "~"+string(filepath.Separator)) && !filepath.IsAbs(dir) {
			fail(w, http.StatusBadRequest, "a project's path must start with ~/ or be a full path: "+p.Path)
			return
		}
		if p.Port < 0 || p.Port > 65535 {
			fail(w, http.StatusBadRequest, "the port must be between 1 and 65535: "+p.Path)
			return
		}
		dir, err := expandPath(dir, wb.cwd)
		if err != nil {
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
		if st, err := os.Stat(dir); err != nil || !st.IsDir() || tooWide(dir) {
			missing = append(missing, p.Path)
			continue
		}
		it := wbDirItem(dir)
		it.Pinned = p.Pinned
		it.LastOpened = now - int64(i) // keeps the file's order
		it.Runs = canRun(it)
		if set := (wbRun{Command: strings.TrimSpace(p.Command), Stop: strings.TrimSpace(p.Stop), Port: p.Port}); set != (wbRun{}) {
			it.Run = &set
		}
		items = append(items, it)
	}
	added, updated := 0, 0
	err := wb.store.Update(func(f *wbFile) {
		at := map[string]int{}
		for i, it := range f.Items {
			at[it.ID] = i
		}
		for _, it := range items {
			i, known := at[it.ID]
			if !known {
				at[it.ID] = len(f.Items)
				f.Items = append(f.Items, it)
				added++
				continue
			}
			old := &f.Items[i]
			changed := it.Pinned && !old.Pinned
			old.Pinned = old.Pinned || it.Pinned
			if it.Run != nil && (old.Run == nil || *old.Run != *it.Run) {
				old.Run = it.Run
				changed = true
			}
			if changed {
				updated++
			}
		}
	})
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]any{"added": added, "updated": updated, "missing": missing})
}
