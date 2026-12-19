// Package importertest replays testdata/history as Lichess's and Chess.com's
// history endpoints, for tests of the importer and the site.
package importertest

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// Player is the synthetic account in testdata/history, on both sites.
const Player = "zzfx_me"

// Sites serves both sites on one address and records the paths asked for.
type Sites struct {
	URL string

	t     testing.TB
	mu    sync.Mutex
	paths []string
	// Override, if set, may answer a request first and report that it did.
	Override func(w http.ResponseWriter, r *http.Request) bool
}

// New starts the server. Call it from a package two levels below the root.
func New(t testing.TB) *Sites {
	s := &Sites{t: t}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	s.URL = srv.URL
	return s
}

// Paths returns the requests so far.
func (s *Sites) Paths() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.paths...)
}

func (s *Sites) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.paths = append(s.paths, r.Method+" "+r.URL.Path)
	s.mu.Unlock()
	if s.Override != nil && s.Override(w, r) {
		return
	}
	file, ok := map[string]string{
		"/api/games/user/" + Player:                 "lichess/export.pgn",
		"/pub/player/" + Player + "/games/archives": "chesscom/archives.json",
		"/pub/player/" + Player + "/games/2026/10":  "chesscom/2026-10.json",
		"/pub/player/" + Player + "/games/2026/11":  "chesscom/2026-11.json",
	}[r.URL.Path]
	if !ok {
		http.NotFound(w, r)
		return
	}
	data, err := os.ReadFile(filepath.Join("../../testdata/history", file))
	if err != nil {
		s.t.Error(err)
	}
	w.Write(data)
}
