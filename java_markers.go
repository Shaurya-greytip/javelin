package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"

	"px0/internal/render"
)

// javaMaxMarkers bounds the work for one file: each marker costs jdtls one or
// two requests.
const javaMaxMarkers = 400

// Marker is a gutter icon on a Java declaration.
type Marker struct {
	Line int    `json:"line"`
	Col  int    `json:"col"` // UTF-16 units, as positions sent back by the UI
	Word string `json:"word"`
	Type bool   `json:"type,omitempty"` // a class or interface rather than a method
	Up   bool   `json:"up,omitempty"`   // overrides or implements something
	Down int    `json:"down,omitempty"` // how many places implement or override it
}

func isTypeKind(kind int) bool { return kind == 5 || kind == 10 || kind == 11 || kind == 23 }

// Markers finds which declarations in a Java file have something above or
// below them.
func (m *lspManager) Markers(ctx context.Context, abs, rel string) ([]Marker, error) {
	if !strings.EqualFold(filepath.Ext(rel), ".java") {
		return nil, fmt.Errorf("markers are only available for Java")
	}
	c, err := m.client(ctx, rel)
	if err != nil {
		return nil, err
	}
	if err := c.ensureOpen(abs, rel); err != nil {
		return nil, err
	}
	d, err := render.Open(abs, rel)
	if err != nil {
		return nil, err
	}
	doc := map[string]any{"uri": docURI(abs)}
	var syms []lspDocumentSymbol
	if err := c.call(ctx, "textDocument/documentSymbol", map[string]any{"textDocument": doc}, &syms); err != nil {
		return nil, err
	}
	var decls []lspDocumentSymbol
	var walk func([]lspDocumentSymbol)
	walk = func(list []lspDocumentSymbol) {
		for _, s := range list {
			if (isTypeKind(s.Kind) || s.Kind == 6) && s.Location == nil && len(decls) < javaMaxMarkers {
				decls = append(decls, s)
			}
			walk(s.Children)
		}
	}
	walk(syms)

	found := make([]Marker, len(decls))
	errs := make([]error, len(decls))
	slots := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, s := range decls {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			found[i], errs[i] = c.marker(ctx, d.Raw(s.SelectionRange.Start.Line+1), docURI(abs), s)
		}()
	}
	wg.Wait()
	out := []Marker{}
	for i, mk := range found {
		if errs[i] != nil {
			return nil, errs[i]
		}
		if mk.Up || mk.Down > 0 {
			out = append(out, mk)
		}
	}
	return out, nil
}

func (c *lspClient) marker(ctx context.Context, text, uri string, s lspDocumentSymbol) (Marker, error) {
	at := s.SelectionRange.Start
	_, b := c.fromLSPLine(text, at)
	mk := Marker{Line: at.Line + 1, Col: utf16Len(text[:min(b, len(text))]), Word: wordAt(text, b), Type: isTypeKind(s.Kind)}
	pos := map[string]any{"textDocument": map[string]any{"uri": uri}, "position": at}

	var raw json.RawMessage
	if err := c.call(ctx, "textDocument/implementation", pos, &raw); err != nil {
		return mk, err
	}
	locs, err := decodeLocations(raw)
	if err != nil {
		return mk, err
	}
	for _, l := range locs {
		if l.URI != uri || l.Range.Start.Line != at.Line { // jdtls may list the declaration itself
			mk.Down++
		}
	}
	if !mk.Type {
		var up []lspLocation
		if err := c.call(ctx, "java/findLinks", map[string]any{"type": "superImplementation", "position": pos}, &up); err != nil {
			return mk, err
		}
		mk.Up = len(up) > 0
	}
	return mk, nil
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		n++
		if r > 0xFFFF {
			n++
		}
	}
	return n
}

func (s *Server) handleLSPMarkers(w http.ResponseWriter, r *http.Request) {
	abs, rel, _, _, ok := s.lspPos(r)
	if !ok {
		fail(w, 400, "bad path")
		return
	}
	ctx, cancel := lspCtx(r)
	defer cancel()
	marks, err := s.lsp.Markers(ctx, abs, rel)
	resp := s.lspBrief(rel)
	if err != nil {
		resp["error"] = err.Error()
	} else {
		resp["markers"] = marks
	}
	writeJSON(w, resp)
}
