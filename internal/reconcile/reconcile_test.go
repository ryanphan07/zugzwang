package reconcile

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/parquet-go/parquet-go"

	"github.com/ryanphan07/zugzwang/internal/parse"
	"github.com/ryanphan07/zugzwang/internal/sources"
	_ "github.com/ryanphan07/zugzwang/internal/testflag" // defines -update
)

// hfRow is the part of the Hugging Face schema the reconciler reads; Site
// stands in for the other columns.
type hfRow struct {
	Site    string `parquet:"Site"`
	UTCDate int32  `parquet:"UTCDate,date"`
}

func day(s string) int32 {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return epochDay(t)
}

// synthFile writes a Parquet file whose row groups hold the given dates, in order.
func synthFile(t *testing.T, groups ...[]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := parquet.NewGenericWriter[hfRow](&buf)
	for gi, g := range groups {
		rows := make([]hfRow, len(g))
		for i, d := range g {
			rows[i] = hfRow{Site: fmt.Sprintf("https://lichess.org/zzfx%02d%02d", gi, i), UTCDate: day(d)}
		}
		if _, err := w.Write(rows); err != nil {
			t.Fatal(err)
		}
		if err := w.Flush(); err != nil { // ends the row group
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func rep(d string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = d
	}
	return out
}

func cat(parts ...[]string) []string {
	var out []string
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// fakeHub replays a synthetic month of Hugging Face files.
type fakeHub struct {
	files map[string][]byte // path under the repository -> bytes
	mu    sync.Mutex
	paths []string
}

func (h *fakeHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	h.paths = append(h.paths, r.URL.Path)
	h.mu.Unlock()
	const tree = "/api/datasets/" + Dataset + "/tree/main/data/year=2025/month=09"
	const resolve = "/datasets/" + Dataset + "/resolve/main/"
	switch {
	case r.URL.Path == tree:
		var entries []treeEntry
		for p, data := range h.files {
			entries = append(entries, treeEntry{Type: "file", Path: p, Size: int64(len(data))})
		}
		json.NewEncoder(w).Encode(entries)
	case strings.HasPrefix(r.URL.Path, resolve):
		data, ok := h.files[strings.TrimPrefix(r.URL.Path, resolve)]
		if !ok {
			http.NotFound(w, r)
			return
		}
		http.ServeContent(w, r, "f.parquet", time.Time{}, bytes.NewReader(data))
	default:
		http.NotFound(w, r)
	}
}

func month(t *testing.T) map[string][]byte {
	const dir = "data/year=2025/month=09/"
	return map[string][]byte{
		// day 1 starts inside the first row group, after two games from the day before
		dir + "train-00000-of-00003.parquet": synthFile(t,
			cat(rep("2025-08-31", 2), rep("2025-09-01", 3)),
			rep("2025-09-01", 5),
			cat(rep("2025-09-01", 1), rep("2025-09-02", 4))),
		dir + "train-00001-of-00003.parquet": synthFile(t,
			rep("2025-09-02", 5),
			cat(rep("2025-09-03", 2), rep("2025-09-04", 3)),
			rep("2025-09-04", 5)),
		// after the compared days: never requested
		dir + "train-00002-of-00003.parquet": synthFile(t, rep("2025-09-05", 5)),
	}
}

func writeStats(t *testing.T, byDate map[string]int) string {
	t.Helper()
	dir := t.TempDir()
	data, _ := json.Marshal(map[string]any{"games_read_by_utc_date": byDate})
	if err := os.WriteFile(filepath.Join(dir, parse.StatsFile), data, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestRun(t *testing.T) {
	matching := map[string]int{"2025.08.31": 2, "2025.09.01": 9, "2025.09.02": 9, "2025.09.03": 2}
	for _, tt := range []struct {
		name     string
		month    string
		byDate   map[string]int
		files    bool
		cap      int64
		wantErr  error
		wantDays []Day
	}{
		{"all days match", "2025-09", matching, true, 0, nil,
			[]Day{{"2025.09.01", 9, 9}, {"2025.09.02", 9, 9}, {"2025.09.03", 2, 2}}},
		{"day 2 differs", "2025-09", map[string]int{"2025.09.01": 9, "2025.09.02": 8, "2025.09.03": 2}, true, 0, ErrMismatch,
			[]Day{{"2025.09.01", 9, 9}, {"2025.09.02", 8, 9}, {"2025.09.03", 2, 2}}},
		{"a day missing from the parser compares as 0", "2025-09", map[string]int{"2025.09.01": 9, "2025.09.03": 2}, true, 0, ErrMismatch,
			[]Day{{"2025.09.01", 9, 9}, {"2025.09.02", 0, 9}, {"2025.09.03", 2, 2}}},
		{"month not on the hub", "2025-09", matching, false, 0, ErrNoMonth, nil},
		{"transfer cap", "2025-09", matching, true, 600, ErrCap, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			hub := &fakeHub{files: map[string][]byte{}}
			if tt.files {
				hub.files = month(t)
			}
			srv := httptest.NewServer(hub)
			defer srv.Close()

			r, err := Run(context.Background(), sources.New("dev@zugzwang.test"),
				Options{Month: tt.month, InDir: writeStats(t, tt.byDate), BaseURL: srv.URL, Cap: tt.cap})
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if tt.wantDays != nil && !reflect.DeepEqual(r.Days, tt.wantDays) {
				t.Errorf("days = %+v\nwant %+v", r.Days, tt.wantDays)
			}
			if tt.wantErr == ErrCap && (!r.TransferCapped || r.BytesRead > tt.cap) {
				t.Errorf("capped %v after %d bytes, cap %d", r.TransferCapped, r.BytesRead, tt.cap)
			}
			if tt.wantErr != nil {
				return
			}
			for _, p := range hub.paths {
				if strings.Contains(p, "00002-of") {
					t.Errorf("requested %s, which starts after the last compared day", p)
				}
			}
			if !r.StoppedEarly || r.OutOfOrder != 0 || r.FilesListed != 3 || len(r.FilesRead) != 2 {
				t.Errorf("report = %+v", r)
			}
			// spanning row groups: 08-31/09-01, 09-01/09-02, 09-03/09-04
			if r.RowGroupsRead != 3 {
				t.Errorf("read the date column of %d row groups, want 3", r.RowGroupsRead)
			}
			if !reflect.DeepEqual(r.ParserOther, map[string]int{"2025.08.31": 2}) {
				t.Errorf("parser dates outside the month = %v", r.ParserOther)
			}
		})
	}
}

func TestRefusesHoldoutMonth(t *testing.T) {
	hub := &fakeHub{files: month(t)}
	srv := httptest.NewServer(hub)
	defer srv.Close()
	_, err := Run(context.Background(), sources.New("dev@zugzwang.test"),
		Options{Month: "2026-11", InDir: writeStats(t, map[string]int{"2026.11.01": 1}), BaseURL: srv.URL})
	if err == nil || !strings.Contains(err.Error(), "holdout") || len(hub.paths) != 0 {
		t.Errorf("err = %v after %d requests; want a holdout refusal before any request", err, len(hub.paths))
	}
}
