package main

import (
	"context"
	"net/http"
	"strings"
)

type navFunc func(ctx context.Context, abs, rel string, line, col int) ([]NavHit, error)

func (s *Server) lspImplementations(ctx context.Context, abs, rel string, line, col int) ([]NavHit, error) {
	return s.lsp.Implementations(ctx, abs, rel, line, col)
}

func (s *Server) lspSuper(ctx context.Context, abs, rel string, line, col int) ([]NavHit, error) {
	return s.lsp.Super(ctx, abs, rel, line, col)
}

// handleLSPNav serves a position-based jump that answers with a list of places.
func (s *Server) handleLSPNav(find navFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		abs, rel, line, col, ok := s.lspPos(r)
		if !ok {
			fail(w, 400, "bad path")
			return
		}
		ctx, cancel := lspCtx(r)
		defer cancel()
		hits, err := find(ctx, abs, rel, line, col)
		s.lspRespond(w, rel, hits, err)
	}
}

// handleLSPTypes serves type hierarchies the way handleLSPCalls serves call
// trails: a position gives the root, an item expands to its parents, or to its
// subtypes when dir=sub.
func (s *Server) handleLSPTypes(w http.ResponseWriter, r *http.Request) {
	abs, rel, line, col, ok := s.lspPos(r)
	if !ok {
		fail(w, 400, "bad path")
		return
	}
	ctx, cancel := lspCtx(r)
	defer cancel()
	q := r.URL.Query()
	var nodes []CallNode
	var err error
	if item := q.Get("item"); item != "" {
		nodes, err = s.lsp.Types(ctx, rel, item, q.Get("dir") == "sub")
	} else {
		nodes, err = s.lsp.PrepareTypes(ctx, abs, rel, line, col)
	}
	if nodes == nil {
		nodes = []CallNode{}
	}
	resp := s.lspBrief(rel)
	resp["nodes"] = nodes
	if err != nil {
		resp["error"] = err.Error()
	}
	writeJSON(w, resp)
}

// handleLSPClasses searches Java classes by name, libraries included.
func (s *Server) handleLSPClasses(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := lspCtx(r)
	defer cancel()
	hits := []ClassHit{}
	resp := s.lspBrief("x.java")
	if q := strings.TrimSpace(r.URL.Query().Get("q")); q != "" {
		found, err := s.lsp.Classes(ctx, q)
		if err != nil {
			resp["error"] = err.Error()
		} else if found != nil {
			hits = found
		}
	}
	resp["classes"] = hits
	writeJSON(w, resp)
}

// handleLSPLibrary makes a library class from a class search openable.
func (s *Server) handleLSPLibrary(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := lspCtx(r)
	defer cancel()
	path, line, err := s.lsp.OpenLibrary(ctx, r.URL.Query().Get("uri"))
	if err != nil {
		fail(w, 404, err.Error())
		return
	}
	writeJSON(w, map[string]any{"path": path, "line": line})
}
