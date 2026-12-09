package labels

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/ryanphan07/zugzwang/internal/testflag"
)

const goldenLabels = "../../testdata/golden/engine_labels.json"

// TestEngineGolden compares labels made by the real Stockfish in the engine
// image (make engine-check, which sets ZZ_ENGINE_CHECK_OUT) with the golden
// labels for the parser's fixture losses. Stockfish at a fixed depth with one
// thread after ucinewgame is deterministic, so any difference is a real change
// (D59). Without the variable the test is skipped: unit tests never run Stockfish.
func TestEngineGolden(t *testing.T) {
	dir := os.Getenv("ZZ_ENGINE_CHECK_OUT")
	if dir == "" {
		t.Skip("ZZ_ENGINE_CHECK_OUT unset; run make engine-check")
	}
	got, err := json.MarshalIndent(readLabels(t, dir), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	if *testflag.Update {
		if err := os.WriteFile(filepath.Clean(goldenLabels), got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(goldenLabels)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("engine labels differ from %s:\n%s", goldenLabels, got)
	}
}
