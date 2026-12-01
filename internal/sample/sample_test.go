package sample

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"

	"github.com/ryanphan07/zugzwang/internal/sources"
	_ "github.com/ryanphan07/zugzwang/internal/testflag" // defines -update
)

// dayGames returns n games dated that day of October 2026, with random headers so
// the stream does not compress to nothing.
func dayGames(rng *rand.Rand, day, n int) string {
	var b strings.Builder
	for range n {
		fmt.Fprintf(&b, "[Site \"https://lichess.org/%08x\"]\n[UTCDate \"2026.10.%02d\"]\n[Annotator \"%x%x%x%x\"]\n[Result \"1-0\"]\n\n1. e4 { [%%clk 0:01:00] } 1-0\n\n",
			rng.Uint32(), day, rng.Uint64(), rng.Uint64(), rng.Uint64(), rng.Uint64())
	}
	return b.String()
}

// frames compresses each part as its own zstd frame, as parallel compressors do.
func frames(t *testing.T, parts ...string) []byte {
	t.Helper()
	enc, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Close()
	var out []byte
	for _, p := range parts {
		out = enc.EncodeAll([]byte(p), out)
	}
	return out
}

// serve answers with the file at the monthly file's path.
func serve(t *testing.T, file []byte) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/lichess_db_standard_rated_2026-10.pgn.zst" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(file)))
		w.Write(file) // fails once the client hangs up
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestRunStopsAtCutoff(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	day1, day2 := dayGames(rng, 1, 500), dayGames(rng, 2, 300)
	file := frames(t, day1, day2, dayGames(rng, 3, 40_000))

	tests := []struct {
		days  int
		want  string
		games int
	}{
		{1, day1, 500},
		{2, day1 + day2, 800},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("days=%d", tt.days), func(t *testing.T) {
			srv := serve(t, file)
			dir := t.TempDir()
			res, err := Run(context.Background(), sources.New("dev@zugzwang.test"),
				Options{Month: "2026-10", Days: tt.days, DataDir: dir, BaseURL: srv.URL})
			if err != nil {
				t.Fatal(err)
			}
			if res.Games != tt.games || res.FileBytes != int64(len(file)) {
				t.Errorf("games = %d, file bytes = %d; want %d, %d", res.Games, res.FileBytes, tt.games, len(file))
			}
			if res.BytesStreamed <= 0 || res.BytesStreamed > res.FileBytes/4 {
				t.Errorf("streamed %d of %d bytes; the download did not stop early", res.BytesStreamed, res.FileBytes)
			}
			if want := filepath.Join(dir, "raw", fmt.Sprintf("2026-10-d%d.pgn.zst", tt.days)); res.Path != want {
				t.Errorf("path = %s, want %s", res.Path, want)
			}
			data, err := os.ReadFile(res.Path)
			if err != nil {
				t.Fatal(err)
			}
			dec, err := zstd.NewReader(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			defer dec.Close()
			got, err := io.ReadAll(dec)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.want {
				t.Errorf("sample holds %d bytes of games, want exactly the first %d day(s), %d bytes", len(got), tt.days, len(tt.want))
			}
		})
	}
}

func TestRunFailures(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	day1 := dayGames(rng, 1, 100)
	whole := frames(t, day1)
	tests := []struct {
		name  string
		file  []byte
		month string
		days  int
		want  string
	}{
		{"ends before the cutoff", whole, "2026-10", 1, "before the day cutoff"},
		{"cut off mid-stream", whole[:len(whole)/2], "2026-10", 1, "read monthly file"},
		{"first game already late", frames(t, dayGames(rng, 5, 2)), "2026-10", 1, "already past"},
		{"no dates", frames(t, strings.ReplaceAll(dayGames(rng, 1, maxUndated+5), "UTCDate", "OtherTag")), "2026-10", 1, "without a readable UTCDate"},
		{"no such month", whole, "2026-09", 1, "status 404"},
		{"bad month", whole, "october", 1, "YYYY-MM"},
		{"zero days", whole, "2026-10", 0, "between 1 and 30"},
		{"the whole month", whole, "2026-10", 31, "between 1 and 30"},
		{"the whole of February", whole, "2026-02", 28, "between 1 and 27"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := serve(t, tt.file)
			dir := t.TempDir()
			_, err := Run(context.Background(), sources.New("dev@zugzwang.test"),
				Options{Month: tt.month, Days: tt.days, DataDir: dir, BaseURL: srv.URL})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want %q", err, tt.want)
			}
			if left, _ := os.ReadDir(filepath.Join(dir, "raw")); len(left) != 0 {
				t.Errorf("a failed run left %d file(s)", len(left))
			}
		})
	}
}

func TestRunCancelled(t *testing.T) {
	srv := serve(t, frames(t, dayGames(rand.New(rand.NewPCG(5, 6)), 1, 10)))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Run(ctx, sources.New("dev@zugzwang.test"), Options{Month: "2026-10", Days: 1, DataDir: t.TempDir(), BaseURL: srv.URL})
	if err == nil {
		t.Fatal("a cancelled run succeeded")
	}
}

// The holdout month is refused before any request unless explicitly allowed (D23).
func TestRunRefusesHoldout(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	opts := Options{Month: HoldoutMonth, Days: 1, DataDir: t.TempDir(), BaseURL: srv.URL}
	if _, err := Run(context.Background(), sources.New("dev@zugzwang.test"), opts); err == nil || !strings.Contains(err.Error(), "holdout month") || hits != 0 {
		t.Fatalf("error = %v after %d requests, want a holdout refusal and none", err, hits)
	}
	opts.AllowHoldout = true
	if _, err := Run(context.Background(), sources.New("dev@zugzwang.test"), opts); err == nil || !strings.Contains(err.Error(), "status 404") || hits != 1 {
		t.Fatalf("with -allow-holdout: error = %v after %d requests, want the request made", err, hits)
	}
}
