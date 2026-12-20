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
	"time"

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

func TestMonthFromURL(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"https://database.lichess.org/standard/lichess_db_standard_rated_2026-10.pgn.zst", "2026-10"},
		{"http://127.0.0.1:5/lichess_db_standard_rated_2025-09.pgn.zst", "2025-09"},
		{"https://database.lichess.org/standard/lichess_db_standard_rated_2026-10.pgn", ""},
		{"https://database.lichess.org/standard/lichess_db_antichess_rated_2026-10.pgn.zst", ""},
		{"https://database.lichess.org/standard/lichess_db_standard_rated_2026-13.pgn.zst", ""},
		{"https://database.lichess.org/standard/lichess_db_standard_rated_2026-10.pgn.zst?x=2026-11", ""},
		{"ftp://database.lichess.org/standard/lichess_db_standard_rated_2026-10.pgn.zst", ""},
		{"data/raw/2026-10-d1.pgn.zst", ""},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := MonthFromURL(tt.in)
			if (err != nil) != (tt.want == "") || got != tt.want {
				t.Fatalf("MonthFromURL = %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

func TestOpenURL(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 8))
	day1, day2, day3 := dayGames(rng, 1, 500), dayGames(rng, 2, 300), dayGames(rng, 3, 20_000)
	file := frames(t, day1, day2, day3)
	tests := []struct {
		name      string
		days      int
		want      string
		earlyStop bool
	}{
		{"whole month", 0, day1 + day2 + day3, false},
		{"one day", 1, day1, true},
		{"two days", 2, day1 + day2, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := serve(t, file)
			s, err := OpenURL(context.Background(), sources.New("dev@zugzwang.test"), srv.URL+"/lichess_db_standard_rated_2026-10.pgn.zst", tt.days, false)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			got, err := io.ReadAll(s)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.want {
				t.Errorf("read %d bytes, want %d", len(got), len(tt.want))
			}
			if s.Month != "2026-10" {
				t.Errorf("month = %q", s.Month)
			}
			if early := s.BytesStreamed() < int64(len(file))/4; early != tt.earlyStop || s.BytesStreamed() <= 0 {
				t.Errorf("streamed %d of %d bytes; early stop %t, want %t", s.BytesStreamed(), len(file), early, tt.earlyStop)
			}
		})
	}
}

func TestOpenURLFailures(t *testing.T) {
	rng := rand.New(rand.NewPCG(9, 10))
	whole := frames(t, dayGames(rng, 1, 100))
	tests := []struct {
		name string
		path string
		file []byte
		days int
		want string // error from OpenURL or, if it opens, from reading
	}{
		{"holdout month, no override", "/lichess_db_standard_rated_2026-11.pgn.zst", whole, 0, "holdout month"},
		{"holdout month with days", "/lichess_db_standard_rated_2026-11.pgn.zst", whole, 1, "holdout month"},
		{"not a monthly file", "/notes.pgn.zst", whole, 0, "Lichess monthly file"},
		{"negative days", "/lichess_db_standard_rated_2026-10.pgn.zst", whole, -1, "between 1 and 30"},
		{"days covering the month", "/lichess_db_standard_rated_2026-10.pgn.zst", whole, 31, "between 1 and 30"},
		{"no such month", "/lichess_db_standard_rated_2026-09.pgn.zst", whole, 0, "status 404"},
		{"truncated whole month", "/lichess_db_standard_rated_2026-10.pgn.zst", whole[:len(whole)/2], 0, "unexpected EOF"},
		{"day cutoff never reached", "/lichess_db_standard_rated_2026-10.pgn.zst", whole, 1, "before the day cutoff"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hits := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits++
				if r.URL.Path != "/lichess_db_standard_rated_2026-10.pgn.zst" {
					http.NotFound(w, r)
					return
				}
				w.Header().Set("Content-Length", strconv.Itoa(len(whole)))
				w.Write(tt.file)
			}))
			t.Cleanup(srv.Close)
			s, err := OpenURL(context.Background(), sources.New("dev@zugzwang.test"), srv.URL+tt.path, tt.days, false)
			if err == nil {
				_, err = io.ReadAll(s)
				s.Close()
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want %q", err, tt.want)
			}
			if strings.Contains(tt.want, "holdout") && hits != 0 {
				t.Errorf("holdout refusal made %d requests, want 0", hits)
			}
		})
	}
}

// Only the holdout flag opens the holdout month (D76).
func TestOpenURLHoldout(t *testing.T) {
	file := frames(t, dayGames(rand.New(rand.NewPCG(13, 14)), 1, 10))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write(file) }))
	t.Cleanup(srv.Close)
	s, err := OpenURL(context.Background(), sources.New("dev@zugzwang.test"), srv.URL+"/lichess_db_standard_rated_2026-11.pgn.zst", 0, true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if b, err := io.ReadAll(s); err != nil || len(b) == 0 || s.Month != HoldoutMonth {
		t.Errorf("read %d bytes of %s: %v", len(b), s.Month, err)
	}
}

func TestOpenURLWaitsAfter429(t *testing.T) {
	file := frames(t, dayGames(rand.New(rand.NewPCG(11, 12)), 1, 10))
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls++; calls == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Write(file)
	}))
	t.Cleanup(srv.Close)
	var waits []time.Duration
	client := sources.New("dev@zugzwang.test").WithSleep(func(_ context.Context, d time.Duration) error {
		waits = append(waits, d)
		return nil
	})
	s, err := OpenURL(context.Background(), client, srv.URL+"/lichess_db_standard_rated_2026-10.pgn.zst", 0, false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if len(waits) != 1 || waits[0] != time.Minute || calls != 2 {
		t.Errorf("waits %v over %d calls, want one 60s wait and a retry", waits, calls)
	}
}
