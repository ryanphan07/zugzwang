package parse

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/parquet-go/parquet-go"

	"github.com/ryanphan07/zugzwang/internal/features"
	"github.com/ryanphan07/zugzwang/internal/pgn"
	"github.com/ryanphan07/zugzwang/internal/testflag"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

// fixtureShare admits the fixtures' one unreadable game in 18.
const fixtureShare = 0.1

// fixtureStats is what the fixtures, concatenated, must produce.
var fixtureStats = Stats{
	GamesRead:   18,
	RowsWritten: 22,
	ParseErrors: 1,
	Dropped: map[features.DropReason]int{
		features.DropVariant: 1, features.DropBot: 1, features.DropNoResult: 1, features.DropNoClock: 3,
	},
	GamesByDate: map[string]int{"2017.03.01": 1, "2026.10.01": 17},
}

type collector struct{ rows []features.Row }

func (c *collector) Write(rows []features.Row) error {
	c.rows = append(c.rows, rows...)
	return nil
}

func goldenRows(t *testing.T) []features.Row {
	t.Helper()
	var rows []features.Row
	for _, path := range testflag.Fixtures(t) {
		name := strings.TrimSuffix(filepath.Base(path), ".pgn")
		data, err := os.ReadFile(filepath.Join("../../testdata/golden", name+".json"))
		if err != nil {
			t.Fatal(err)
		}
		var g struct{ Rows []features.Row }
		if err := json.Unmarshal(data, &g); err != nil {
			t.Fatal(err)
		}
		rows = append(rows, g.Rows...)
	}
	return rows
}

// readOutput returns the part files' contents by name, and their rows in order.
func readOutput(t *testing.T, dir string) (map[string][]byte, []features.Row) {
	t.Helper()
	entries, err := os.ReadDir(dir) // sorted by name
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	var rows []features.Row
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "part-") {
			continue // the stats sidecar and hidden temporaries
		}
		path := filepath.Join(dir, e.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		files[e.Name()] = data
		part, err := parquet.ReadFile[features.Row](path)
		if err != nil {
			t.Fatalf("read %s: %v", e.Name(), err)
		}
		rows = append(rows, part...)
	}
	for i := range rows {
		rows[i].UTCStart = rows[i].UTCStart.UTC()
	}
	return files, rows
}

func writeInput(t *testing.T, name string, data []byte) string {
	t.Helper()
	if strings.HasSuffix(name, ".zst") {
		enc, err := zstd.NewWriter(nil)
		if err != nil {
			t.Fatal(err)
		}
		data = enc.EncodeAll(data, nil)
		enc.Close()
	}
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// The fixtures give exactly the golden rows, from plain or compressed input, and
// rerunning into the same directory replaces the output with identical bytes.
func TestFileMatchesGoldenAndIsRepeatable(t *testing.T) {
	want := goldenRows(t)
	plain := writeInput(t, "games.pgn", testflag.Stream(t))
	compressed := writeInput(t, "games.pgn.zst", testflag.Stream(t))
	out := t.TempDir()

	var first map[string][]byte
	for i, run := range []struct {
		in      string
		workers int
	}{{plain, 1}, {plain, 8}, {compressed, 3}} {
		stats, err := File(context.Background(), run.in, out, Options{
			Salt: testflag.Salt, Workers: run.workers, RowsPerFile: 5, Logger: quiet, MaxErrorShare: fixtureShare,
		})
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(stats, fixtureStats) {
			t.Fatalf("run %d: stats = %+v, want %+v", i, stats, fixtureStats)
		}
		var sidecar struct {
			GamesRead   int            `json:"games_read"`
			GamesByDate map[string]int `json:"games_read_by_utc_date"`
		}
		data, err := os.ReadFile(filepath.Join(out, StatsFile))
		if err != nil || json.Unmarshal(data, &sidecar) != nil {
			t.Fatalf("run %d: read %s: %v", i, StatsFile, err)
		}
		if sidecar.GamesRead != fixtureStats.GamesRead || !reflect.DeepEqual(sidecar.GamesByDate, fixtureStats.GamesByDate) {
			t.Errorf("run %d: %s = %+v", i, StatsFile, sidecar)
		}
		files, rows := readOutput(t, out)
		if !reflect.DeepEqual(rows, want) {
			t.Fatalf("run %d: %d rows differ from the %d golden rows\ngot  %+v\nwant %+v", i, len(rows), len(want), rows, want)
		}
		if i == 0 {
			first = files
			if len(files) != 5 {
				t.Errorf("got %d files for %d rows at 5 per file", len(files), len(rows))
			}
		} else if !reflect.DeepEqual(files, first) {
			t.Errorf("run %d: output files differ from the first run", i)
		}
	}
}

// Many games and workers, for the race detector and the ordering guarantee.
func TestRunConcurrentKeepsOrder(t *testing.T) {
	const copies = 300
	input := bytes.Repeat(testflag.Stream(t), copies)
	var got collector
	stats, err := Run(context.Background(), bytes.NewReader(input), &got, Options{Salt: testflag.Salt, Workers: 8, Logger: quiet})
	if err != nil {
		t.Fatal(err)
	}
	if stats.GamesRead != copies*fixtureStats.GamesRead || stats.RowsWritten != len(got.rows) {
		t.Fatalf("stats = %+v with %d rows", stats, len(got.rows))
	}
	want := goldenRows(t)
	if len(got.rows) != copies*len(want) {
		t.Fatalf("got %d rows, want %d", len(got.rows), copies*len(want))
	}
	for i, row := range got.rows {
		if !reflect.DeepEqual(row, want[i%len(want)]) {
			t.Fatalf("row %d is out of order or wrong: %+v", i, row)
		}
	}
}

func TestRunTruncatedLastGame(t *testing.T) {
	// The fixtures, then the first 200 bytes of another game.
	cut := append(testflag.Stream(t), testflag.Stream(t)[:200]...)
	var got collector
	stats, err := Run(context.Background(), bytes.NewReader(cut), &got, Options{Salt: testflag.Salt, Logger: quiet})
	if err != nil {
		t.Fatal(err)
	}
	if stats.GamesRead != fixtureStats.GamesRead+1 || stats.ParseErrors != fixtureStats.ParseErrors+1 || stats.RowsWritten != fixtureStats.RowsWritten {
		t.Errorf("stats = %+v, want one more game, counted as a parse error", stats)
	}
}

type failingWriter struct{ err error }

func (f failingWriter) Write([]features.Row) error { return f.err }

// endless yields the same games forever, so only cancellation can stop Run.
type endless struct {
	data []byte
	off  int
}

func (e *endless) Read(p []byte) (int, error) {
	n := copy(p, e.data[e.off:])
	e.off = (e.off + n) % len(e.data)
	return n, nil
}

func TestRunStops(t *testing.T) {
	broken := errors.New("broken")
	tests := []struct {
		name  string
		input func() io.Reader
		w     RowWriter
		after time.Duration // cancel the context after this long; 0 means never
		want  error
	}{
		{"cancelled", func() io.Reader { return &endless{data: testflag.Stream(t)} }, &discard{}, 20 * time.Millisecond, context.Canceled},
		{"write error", func() io.Reader { return &endless{data: testflag.Stream(t)} }, failingWriter{broken}, 0, broken},
		{"read error", func() io.Reader {
			return io.MultiReader(bytes.NewReader(testflag.Stream(t)), iotest.ErrReader(broken))
		}, &discard{}, 0, broken},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := runtime.NumGoroutine()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tt.after > 0 {
				time.AfterFunc(tt.after, cancel)
			}
			_, err := Run(ctx, tt.input(), tt.w, Options{Salt: testflag.Salt, Workers: 4, Logger: quiet})
			if !errors.Is(err, tt.want) {
				t.Errorf("error = %v, want %v", err, tt.want)
			}
			// Run waits for its goroutines; the timer's may still be exiting.
			for deadline := time.Now().Add(time.Second); runtime.NumGoroutine() > before; {
				if time.Now().After(deadline) {
					t.Fatalf("goroutines: %d before, %d after", before, runtime.NumGoroutine())
				}
				time.Sleep(time.Millisecond)
			}
		})
	}
}

type discard struct{}

func (*discard) Write([]features.Row) error { return nil }

func TestFileReadErrorKeepsEarlierOutput(t *testing.T) {
	out := t.TempDir()
	opts := Options{Salt: testflag.Salt, Logger: quiet, MaxErrorShare: fixtureShare}
	if _, err := File(context.Background(), writeInput(t, "games.pgn", testflag.Stream(t)), out, opts); err != nil {
		t.Fatal(err)
	}
	before, _ := readOutput(t, out)

	good, err := os.ReadFile(writeInput(t, "games.pgn.zst", testflag.Stream(t)))
	if err != nil {
		t.Fatal(err)
	}
	cut := filepath.Join(t.TempDir(), "cut.pgn.zst")
	if err := os.WriteFile(cut, good[:len(good)/2], 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := File(context.Background(), cut, out, opts); err == nil {
		t.Fatal("a truncated zstd file parsed without error")
	}
	if after, _ := readOutput(t, out); !reflect.DeepEqual(after, before) {
		t.Error("a failed run changed the earlier output")
	}
}

// No username may reach a Parquet file, a log line or an error message.
func TestNoUsernamesLeak(t *testing.T) {
	input := testflag.Stream(t)
	names := map[string]bool{}
	split := pgn.NewSplitter(bytes.NewReader(input))
	for {
		raw, err := split.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, side := range []string{"White", "Black"} {
			names[strings.ToLower(pgn.Header(raw, side))] = true
		}
	}
	for name := range names {
		if !strings.HasPrefix(name, "zzfx_") {
			t.Fatal("a fixture username lacks the zzfx_ prefix, so this test cannot see it")
		}
	}

	// Broken games that put a username where an error might repeat it.
	const white, black = "[White \"zzfx_alder\"]\n", "[Black \"zzfx_birch\"]\n"
	const rest = "[Result \"1-0\"]\n[UTCDate \"2026.10.01\"]\n[UTCTime \"00:00:00\"]\n[WhiteElo \"1500\"]\n[BlackElo \"1500\"]\n[TimeControl \"60+0\"]\n"
	const ok = "\n1. e4 { [%clk 0:01:00] } 1-0\n\n"
	site := func(v string) string { return "[Site \"" + v + "\"]\n" }
	for _, broken := range []string{
		site("https://lichess.org/@/zzfx_alder") + white + black + rest + ok,
		site("https://lichess.org/leak0001") + white + black + strings.Replace(rest, "\"1500\"", "\"zzfx_alder\"", 1) + ok,
		site("https://lichess.org/leak0002") + white + black + strings.Replace(rest, "60+0", "zzfx_birch", 1) + ok,
		site("https://lichess.org/leak0003") + white + "[Black zzfx_birch]\n" + rest + ok,
		site("https://lichess.org/leak0004") + white + black + rest + "\n1. zzfx_birch 1-0\n\n",
		site("https://lichess.org/leak0005") + white + black + rest + "\n1. e4 { zzfx_birch",
	} {
		input = append(input, broken...)
	}

	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	out := t.TempDir()
	stats, err := File(context.Background(), writeInput(t, "games.pgn", input), out, Options{Salt: testflag.Salt, Logger: logger, MaxErrorShare: 1})
	if err != nil {
		t.Fatal(err)
	}
	if want := fixtureStats.ParseErrors + 6; stats.ParseErrors != want || strings.Count(logs.String(), "parse error") != want {
		t.Fatalf("parse errors = %d, want %d, each logged", stats.ParseErrors, want)
	}

	files, rows := readOutput(t, out)
	if len(rows) != fixtureStats.RowsWritten {
		t.Fatalf("got %d rows", len(rows))
	}
	places := map[string]string{"logs": logs.String()}
	for name, data := range files {
		places[name] = string(data) // footer and statistics
	}
	for _, row := range rows { // decoded values, which the file stores compressed
		data, err := json.Marshal(row)
		if err != nil {
			t.Fatal(err)
		}
		places["row "+row.GameID+" "+row.Color] = string(data)
	}
	// Every fixture name starts with zzfx_, checked above. Report only where.
	for place, text := range places {
		if strings.Contains(strings.ToLower(text), "zzfx") {
			t.Errorf("username text appears in %s", place)
		}
	}
}

// syntheticGames returns good games that each give 2 rows, then bad games that
// each fail to parse.
func syntheticGames(good, bad int) []byte {
	var b strings.Builder
	head := func(i int) string {
		return fmt.Sprintf("[Site \"https://lichess.org/syn%05d\"]\n[White \"a\"]\n[Black \"b\"]\n[Result \"1-0\"]\n[UTCDate \"2026.10.01\"]\n[UTCTime \"00:00:00\"]\n[WhiteElo \"1500\"]\n[BlackElo \"1500\"]\n[TimeControl \"60+0\"]\n", i)
	}
	for i := range good {
		b.WriteString(head(i) + "\n1. e4 { [%clk 0:01:00] } 1-0\n\n")
	}
	for i := range bad {
		b.WriteString(head(good+i) + "\n1. e4 { [%clk 0:01:00] } 1... notamove { [%clk 0:01:00] } 1-0\n\n")
	}
	return []byte(b.String())
}

// A run that reads no games, or whose parse errors exceed the allowed share,
// fails and leaves the previous output in place (D27).
func TestFileErrorShare(t *testing.T) {
	tests := []struct {
		name      string
		good, bad int
		wantErr   string
	}{
		{"no games", 0, 0, "read 0 games"},
		{"under the share", 199, 1, ""},
		{"at the share", 99, 1, ""},
		{"over the share", 98, 2, "2 of 100 games failed to parse"},
		{"every game fails", 0, 3, "3 of 3 games failed to parse"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := t.TempDir()
			opts := Options{Salt: testflag.Salt, Logger: quiet, MaxErrorShare: DefaultMaxErrorShare}
			if _, err := File(context.Background(), writeInput(t, "prev.pgn", syntheticGames(3, 0)), out, opts); err != nil {
				t.Fatal(err)
			}
			before, _ := readOutput(t, out)

			stats, err := File(context.Background(), writeInput(t, "games.pgn", syntheticGames(tt.good, tt.bad)), out, opts)
			if stats.GamesRead != tt.good+tt.bad || stats.ParseErrors != tt.bad {
				t.Fatalf("read %d games with %d errors, want %d with %d", stats.GamesRead, stats.ParseErrors, tt.good+tt.bad, tt.bad)
			}
			after, rows := readOutput(t, out)
			if tt.wantErr == "" {
				if err != nil || len(rows) != 2*tt.good {
					t.Fatalf("err = %v, %d rows; want nil, %d rows", err, len(rows), 2*tt.good)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want %q", err, tt.wantErr)
			}
			if !reflect.DeepEqual(after, before) {
				t.Error("a failed run changed the earlier output")
			}
		})
	}
}

// Only the first maxErrorLogs parse errors get a line each; one line counts the rest.
func TestRunCapsErrorLogs(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	stats, err := Run(context.Background(), bytes.NewReader(syntheticGames(5, maxErrorLogs+5)), &discard{}, Options{Salt: testflag.Salt, Logger: logger})
	if err != nil || stats.ParseErrors != maxErrorLogs+5 {
		t.Fatalf("err = %v, parse errors = %d", err, stats.ParseErrors)
	}
	if got := strings.Count(logs.String(), "msg=\"parse error\""); got != maxErrorLogs {
		t.Errorf("%d per-game lines, want %d", got, maxErrorLogs)
	}
	if got := strings.Count(logs.String(), "not logged one by one\" count=5"); got != 1 {
		t.Errorf("%d summary lines with count=5, want 1\n%s", got, logs.String())
	}
}

// The committed Parquet fixture is the parser's output on testdata/pgn. The Spark
// tests read it, so this proves Spark reads the parser's types. Regenerate with
// go test ./internal/parse -update.
func TestParquetFixture(t *testing.T) {
	out := t.TempDir()
	opts := Options{Salt: testflag.Salt, Logger: quiet, MaxErrorShare: fixtureShare}
	if _, err := File(context.Background(), writeInput(t, "games.pgn", testflag.Stream(t)), out, opts); err != nil {
		t.Fatal(err)
	}
	files, _ := readOutput(t, out)
	got, ok := files["part-00000.parquet"]
	if len(files) != 1 || !ok {
		t.Fatalf("want one part file, got %d", len(files))
	}
	path := "../../testdata/parquet/fixtures/part-00000.parquet"
	if *testflag.Update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (create it with -update)", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s is stale; regenerate with go test ./internal/parse -update", path)
	}
}
