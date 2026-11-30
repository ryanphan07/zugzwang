package features_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ryanphan07/zugzwang/internal/features"
	"github.com/ryanphan07/zugzwang/internal/pgn"
	"github.com/ryanphan07/zugzwang/internal/testflag"
)

type golden struct {
	Dropped features.DropReason `json:"dropped,omitempty"`
	Error   string              `json:"error,omitempty"`
	Rows    []features.Row      `json:"rows,omitempty"`
}

func TestGolden(t *testing.T) {
	for _, path := range testflag.Fixtures(t) {
		name := strings.TrimSuffix(filepath.Base(path), ".pgn")
		t.Run(name, func(t *testing.T) {
			f, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			split := pgn.NewSplitter(f)
			raw, err := split.Next()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := split.Next(); !errors.Is(err, io.EOF) {
				t.Fatalf("want exactly one game per fixture, second Next = %v", err)
			}

			var got golden
			g, err := pgn.Parse(raw)
			if err == nil {
				got.Rows, got.Dropped, err = features.Rows(g, testflag.Salt)
			}
			if err != nil {
				got.Error = err.Error()
			}
			var buf bytes.Buffer
			enc := json.NewEncoder(&buf)
			enc.SetIndent("", "  ")
			enc.SetEscapeHTML(false)
			if err := enc.Encode(got); err != nil {
				t.Fatal(err)
			}

			goldenPath := filepath.Join("../../testdata/golden", name+".json")
			if *testflag.Update {
				if err := os.WriteFile(goldenPath, buf.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(goldenPath)
			if err != nil {
				t.Fatalf("%v (create it with -update)", err)
			}
			if !bytes.Equal(buf.Bytes(), want) {
				t.Errorf("rows differ from %s\ngot:\n%s\nwant:\n%s", goldenPath, buf.Bytes(), want)
			}
		})
	}
}
