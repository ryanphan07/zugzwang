package testflag

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// Salt is the player-key salt the golden files were made with.
const Salt = "zugzwang-test-salt"

// Fixtures returns the paths of the PGN fixtures in name order. It must be
// called from a package two levels below the repository root.
func Fixtures(t testing.TB) []string {
	t.Helper()
	paths, err := filepath.Glob("../../testdata/pgn/*.pgn")
	if err != nil || len(paths) == 0 {
		t.Fatalf("no PGN fixtures found (err %v)", err)
	}
	return paths
}

// Stream returns every fixture concatenated, as one PGN stream.
func Stream(t testing.TB) []byte {
	t.Helper()
	var all bytes.Buffer
	for _, path := range Fixtures(t) {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		all.Write(data)
	}
	return all.Bytes()
}
