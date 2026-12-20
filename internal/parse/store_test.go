package parse

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/ryanphan07/zugzwang/internal/s3sink"
	"github.com/ryanphan07/zugzwang/internal/s3sink/fakes3"
	"github.com/ryanphan07/zugzwang/internal/sample"
	"github.com/ryanphan07/zugzwang/internal/sources"
	"github.com/ryanphan07/zugzwang/internal/testflag"
)

const monthPath = "/lichess_db_standard_rated_2026-10.pgn.zst"

// serveMonth replays pgn, zstd-compressed, as the 2026-10 monthly file.
func serveMonth(t *testing.T, pgn []byte) string {
	t.Helper()
	enc, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	file := enc.EncodeAll(pgn, nil)
	enc.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != monthPath {
			http.NotFound(w, r)
			return
		}
		w.Write(file)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + monthPath
}

func openMonth(t *testing.T, url string) *sample.Stream {
	t.Helper()
	s, err := sample.OpenURL(context.Background(), sources.New("dev@zugzwang.test"), url, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func newStore(t *testing.T, fake *fakes3.Server) *s3sink.S3 {
	t.Helper()
	st, err := s3sink.New(context.Background(), "s3://"+fake.Bucket+"/parquet/month=2026-10", s3sink.Options{Region: "us-east-2", Endpoint: fake.URL})
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// The fixtures streamed from a URL to S3 give the same part bytes as a local
// parse, the stats and marker come last, and a rerun replaces the prefix.
func TestToStoreMatchesLocalParseAndReplacesPrefix(t *testing.T) {
	opts := Options{Salt: testflag.Salt, Workers: 3, RowsPerFile: 5, Logger: quiet, MaxErrorShare: fixtureShare}
	localDir := t.TempDir()
	if _, err := File(context.Background(), writeInput(t, "games.pgn", testflag.Stream(t)), localDir, opts); err != nil {
		t.Fatal(err)
	}
	local, _ := readOutput(t, localDir)

	fake := fakes3.New(t, "zz-data-test")
	fake.PageSize = 3
	fake.Seed("parquet/month=2026-10/part-00099.parquet", []byte("stale"))
	fake.Seed("parquet/month=2026-10/_SUCCESS", nil)
	fake.Seed("parquet/month=2026-09/part-00000.parquet", []byte("other month"))
	url := serveMonth(t, testflag.Stream(t))

	for run := range 2 {
		partsDir := t.TempDir()
		opts.TempDir = partsDir
		stats, err := ToStore(context.Background(), openMonth(t, url), newStore(t, fake), opts)
		if err != nil {
			t.Fatalf("run %d: %v", run, err)
		}
		if !reflect.DeepEqual(stats, fixtureStats) {
			t.Fatalf("run %d: stats = %+v, want %+v", run, stats, fixtureStats)
		}

		var wantKeys []string
		for name, data := range local {
			key := "parquet/month=2026-10/" + name
			wantKeys = append(wantKeys, key)
			if got, _ := fake.Object(key); string(got) != string(data) {
				t.Errorf("run %d: %s differs from the local parse", run, name)
			}
		}
		wantKeys = append(wantKeys, "parquet/month=2026-09/part-00000.parquet",
			"parquet/month=2026-10/"+StatsFile, "parquet/month=2026-10/"+SuccessFile)
		slices.Sort(wantKeys)
		if got := fake.Keys(); !slices.Equal(got, wantKeys) {
			t.Errorf("run %d: keys %v, want %v", run, got, wantKeys)
		}
		puts := fake.PutOrder()
		if n := len(puts); n < 2 || puts[n-1] != "parquet/month=2026-10/"+SuccessFile || puts[n-2] != "parquet/month=2026-10/"+StatsFile {
			t.Errorf("run %d: put order ends %v, want stats then marker", run, puts)
		}

		var sidecar struct {
			GamesRead     int     `json:"games_read"`
			RowsWritten   int     `json:"rows_written"`
			BytesStreamed int64   `json:"bytes_streamed"`
			WallSeconds   float64 `json:"wall_time_s"`
		}
		data, _ := fake.Object("parquet/month=2026-10/" + StatsFile)
		if err := json.Unmarshal(data, &sidecar); err != nil {
			t.Fatal(err)
		}
		if sidecar.GamesRead != 18 || sidecar.RowsWritten != 22 || sidecar.BytesStreamed <= 0 || sidecar.WallSeconds <= 0 {
			t.Errorf("run %d: %s = %+v", run, StatsFile, sidecar)
		}
		if left, _ := os.ReadDir(partsDir); len(left) != 0 {
			t.Errorf("run %d: %d local entries left behind", run, len(left))
		}
	}
}

// D27 holds for a streamed run: too many parse errors fail it, and the prefix
// never gets a marker.
func TestToStoreErrorShareFromStream(t *testing.T) {
	tests := []struct {
		name      string
		good, bad int
		wantErr   string
	}{
		{"at the share", 99, 1, ""},
		{"over the share", 98, 2, "2 of 100 games failed to parse"},
		{"no games", 0, 0, "read 0 games"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := fakes3.New(t, "zz-data-test")
			opts := Options{Salt: testflag.Salt, Logger: quiet, MaxErrorShare: DefaultMaxErrorShare, TempDir: t.TempDir()}
			stats, err := ToStore(context.Background(), openMonth(t, serveMonth(t, syntheticGames(tt.good, tt.bad))), newStore(t, fake), opts)
			_, marked := fake.Object("parquet/month=2026-10/" + SuccessFile)
			if tt.wantErr == "" {
				if err != nil || !marked || stats.RowsWritten != 2*tt.good {
					t.Fatalf("err = %v, marker %t, rows %d; want success with %d rows", err, marked, stats.RowsWritten, 2*tt.good)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want %q", err, tt.wantErr)
			}
			if _, statsWritten := fake.Object("parquet/month=2026-10/" + StatsFile); marked || statsWritten {
				t.Errorf("failed run wrote marker %t, stats %t", marked, statsWritten)
			}
		})
	}
}

// Cancelling mid-stream stops every goroutine, writes no marker and leaves no
// local part behind.
func TestToStoreCancelledMidStream(t *testing.T) {
	fake := fakes3.New(t, "zz-data-test")
	partsDir := t.TempDir()
	store := newStore(t, fake)
	// One request first, so the HTTP client's idle keep-alive connection
	// (two goroutines here, one in the fake) is counted before the run.
	if _, err := store.Clear(context.Background()); err != nil {
		t.Fatal(err)
	}
	before := runtime.NumGoroutine()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	time.AfterFunc(50*time.Millisecond, cancel)

	_, err := ToStore(ctx, &endless{data: testflag.Stream(t)}, store,
		Options{Salt: testflag.Salt, Workers: 4, RowsPerFile: 50, Logger: quiet, MaxErrorShare: fixtureShare, TempDir: partsDir})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if _, marked := fake.Object("parquet/month=2026-10/" + SuccessFile); marked {
		t.Error("a cancelled run wrote the marker")
	}
	if left, _ := os.ReadDir(partsDir); len(left) != 0 {
		t.Errorf("%d local entries left behind", len(left))
	}
	for deadline := time.Now().Add(2 * time.Second); runtime.NumGoroutine() > before; {
		if time.Now().After(deadline) {
			t.Fatalf("goroutines: %d before, %d after", before, runtime.NumGoroutine())
		}
		time.Sleep(5 * time.Millisecond)
	}
}
