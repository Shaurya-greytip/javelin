package main

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// carryOverPx0 brings settings, projects and downloaded repositories along
// from when this program was called px0. It does nothing once the new folder
// has settings or projects of its own. The old one is left in place, minus the
// repositories, which can be too large to copy.
func carryOverPx0() {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		carryOver(filepath.Join(home, ".px0"), filepath.Join(home, ".javelin"))
	}
	for _, v := range []string{"XDG_CONFIG_HOME", "XDG_STATE_HOME"} {
		if d := os.Getenv(v); d != "" {
			carryOver(filepath.Join(d, "px0"), filepath.Join(d, "javelin"))
		}
	}
}

// rebuilt lists what is not worth copying. Java indexes also hold paths into
// the old folder.
var rebuilt = map[string]bool{
	"cache": true, "java": true, "repos": true, "agents": true, "workbench.lock": true, "update_check.json": true,
}

func carryOver(from, to string) {
	// These two mark a finished copy, so they are put in place last.
	last := []string{"settings.json", "workbench.json"}
	for _, name := range last {
		if exists(filepath.Join(to, name)) {
			return
		}
	}
	ents, err := os.ReadDir(from)
	if err != nil {
		return
	}
	tmp, err := os.MkdirTemp(filepath.Dir(to), ".javelin-new-*")
	if err != nil {
		return
	}
	defer os.RemoveAll(tmp)
	var names []string
	for _, e := range ents {
		if !rebuilt[e.Name()] && !slices.Contains(last, e.Name()) {
			names = append(names, e.Name())
		}
	}
	names = append(names, filepath.Join("java", "lombok.jar"))
	names = append(names, last...)
	for _, name := range names {
		if _, err := os.Stat(filepath.Join(from, name)); err != nil {
			continue
		}
		if copyTree(filepath.Join(from, name), filepath.Join(tmp, name)) != nil {
			return
		}
	}

	if os.MkdirAll(filepath.Join(to, "java"), 0o755) != nil {
		return
	}
	oldRepos, newRepos := filepath.Join(from, "repos"), filepath.Join(to, "repos")
	if !exists(newRepos) {
		os.Rename(oldRepos, newRepos)
	}
	if exists(newRepos) && !exists(oldRepos) {
		list := filepath.Join(tmp, "workbench.json")
		if b, err := os.ReadFile(list); err == nil {
			os.WriteFile(list, bytes.ReplaceAll(b, jsonText(oldRepos), jsonText(newRepos)), 0o600)
		}
	}
	for _, name := range names {
		if dst := filepath.Join(to, name); !exists(dst) {
			os.Rename(filepath.Join(tmp, name), dst)
		}
	}
}

// jsonText is s as it appears inside a JSON string.
func jsonText(s string) []byte {
	b, _ := json.Marshal(s)
	return b[1 : len(b)-1]
}

func copyTree(from, to string) error {
	return filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, p)
		if err != nil {
			return err
		}
		dst := filepath.Join(to, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o700)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return err
		}
		return os.WriteFile(dst, b, info.Mode().Perm())
	})
}
