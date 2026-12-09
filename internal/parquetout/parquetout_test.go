package parquetout

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/parquet-go/parquet-go"

	"github.com/ryanphan07/zugzwang/internal/features"
	_ "github.com/ryanphan07/zugzwang/internal/testflag" // defines -update
)

func rows(n int, id string) []features.Row {
	out := make([]features.Row, n)
	for i := range out {
		out[i] = features.Row{GameID: id, Plies: int32(i), UTCStart: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)}
	}
	return out
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func write(t *testing.T, dir string, perFile int, in []features.Row) {
	t.Helper()
	w, err := New[features.Row](dir, perFile)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Abort()
	if err := w.Write(in); err != nil {
		t.Fatal(err)
	}
	if err := w.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestRollingAndReplacing(t *testing.T) {
	tests := []struct {
		name    string
		rows    int
		perFile int
		counts  []int
	}{
		{"three files, across write batches", 2*batchRows + 600, batchRows + 100, []int{batchRows + 100, batchRows + 100, 400}},
		{"exact multiple leaves no empty file", 6, 3, []int{3, 3}},
		{"fewer files than before", 2, 3, []int{2}},
		{"no rows", 0, 3, []int{0}},
	}
	// One directory throughout: each run must replace the one before.
	dir := t.TempDir()
	other := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(other, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := rows(tt.rows, "abcd1234")
			write(t, dir, tt.perFile, in)
			want := []string{"notes.txt"}
			total := 0
			for i, count := range tt.counts {
				want = append(want, partName(i))
				got, err := parquet.ReadFile[features.Row](filepath.Join(dir, partName(i)))
				if err != nil {
					t.Fatal(err)
				}
				if len(got) != count {
					t.Fatalf("%s has %d rows, want %d", partName(i), len(got), count)
				}
				for j, r := range got {
					if r.Plies != in[total+j].Plies {
						t.Fatalf("%s row %d is out of order", partName(i), j)
					}
				}
				total += count
			}
			if got := names(t, dir); !reflect.DeepEqual(got, want) {
				t.Errorf("directory holds %v, want %v", got, want)
			}
		})
	}
}

func TestAbortKeepsEarlierOutput(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, 3, rows(4, "earlier1"))
	w, err := New[features.Row](dir, 3)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Write(rows(8, "newrows1")); err != nil {
		t.Fatal(err)
	}
	w.Abort()
	if got, want := names(t, dir), []string{partName(0), partName(1)}; !reflect.DeepEqual(got, want) {
		t.Fatalf("directory holds %v, want %v", got, want)
	}
	got, err := parquet.ReadFile[features.Row](filepath.Join(dir, partName(0)))
	if err != nil || len(got) != 3 || got[0].GameID != "earlier1" {
		t.Errorf("earlier output changed: %d rows, err %v", len(got), err)
	}
}

// The column names and types are what the Spark job reads.
func TestSchema(t *testing.T) {
	schema := parquet.SchemaOf(features.Row{}).String()
	for _, column := range []string{
		"required binary game_id (STRING);",
		"required int64 utc_start (TIMESTAMP(isAdjustedToUTC=true,unit=MICROS));",
		"required binary speed (STRING);",
		"required int32 base_seconds (INT(32,true));",
		"required int32 increment_seconds (INT(32,true));",
		"required binary player_key (STRING);",
		"required binary opponent_key (STRING);",
		"required binary color (STRING);",
		"required int32 rating (INT(32,true));",
		"required int32 opponent_rating (INT(32,true));",
		"optional int32 rating_diff (INT(32,true));",
		"required double score;",
		"required binary termination (STRING);",
		"required binary eco (STRING);",
		"required binary opening (STRING);",
		"required int32 plies (INT(32,true));",
		"optional int32 clock_start_s (INT(32,true));",
		"optional int32 clock_end_s (INT(32,true));",
		"optional double min_clock_fraction;",
		"required int32 moves_under_10pct (INT(32,true));",
		"required boolean lost_on_time;",
		"required boolean mated;",
		"required binary moves_san (STRING);",
	} {
		if !strings.Contains(schema, column) {
			t.Errorf("schema lacks %q", column)
		}
	}
	if t.Failed() {
		t.Log(schema)
	}
}

func TestStreamingPublishesEachPartAndKeepsDiskBounded(t *testing.T) {
	tests := []struct {
		name    string
		rows    int
		perFile int
		counts  []int
	}{
		{"three parts", 2*batchRows + 600, batchRows + 100, []int{batchRows + 100, batchRows + 100, 400}},
		{"exact multiple", 6, 3, []int{3, 3}},
		{"no rows still publishes one empty part", 0, 3, []int{0}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, sink := t.TempDir(), t.TempDir()
			var published []string
			w, err := NewStreaming[features.Row](dir, tt.perFile, func(name, temp string) error {
				if n := len(names(t, dir)); n != 1 {
					t.Errorf("%d files on disk while publishing %s, want 1", n, name)
				}
				published = append(published, name)
				return os.Rename(temp, filepath.Join(sink, name))
			})
			if err != nil {
				t.Fatal(err)
			}
			defer w.Abort()
			in := rows(tt.rows, "abcd1234")
			if err := w.Write(in); err != nil {
				t.Fatal(err)
			}
			if err := w.Commit(); err != nil {
				t.Fatal(err)
			}
			var want []string
			total := 0
			for i, count := range tt.counts {
				want = append(want, partName(i))
				got, err := parquet.ReadFile[features.Row](filepath.Join(sink, partName(i)))
				if err != nil {
					t.Fatal(err)
				}
				if len(got) != count {
					t.Fatalf("%s has %d rows, want %d", partName(i), len(got), count)
				}
				for j, r := range got {
					if r.Plies != in[total+j].Plies {
						t.Fatalf("%s row %d is out of order", partName(i), j)
					}
				}
				total += count
			}
			if !reflect.DeepEqual(published, want) {
				t.Errorf("published %v, want %v", published, want)
			}
			if left := names(t, dir); len(left) != 0 {
				t.Errorf("local directory still holds %v", left)
			}
		})
	}
}

func TestStreamingPublishErrorStopsAndCleansUp(t *testing.T) {
	dir := t.TempDir()
	w, err := NewStreaming[features.Row](dir, 2, func(string, string) error { return os.ErrPermission })
	if err != nil {
		t.Fatal(err)
	}
	defer w.Abort()
	if err := w.Write(rows(3, "abcd1234")); err == nil || !strings.Contains(err.Error(), "publish part") {
		t.Fatalf("Write error = %v, want a publish error", err)
	}
	w.Abort()
	if left := names(t, dir); len(left) != 0 {
		t.Errorf("local directory still holds %v", left)
	}
}
