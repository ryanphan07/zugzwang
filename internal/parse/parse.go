// Package parse runs the PGN-to-rows pipeline: one reader splits the stream into
// games, a bounded pool of workers parses them, and one writer stores the rows
// in input order, so the same input always gives the same output.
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
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/ryanphan07/zugzwang/internal/features"
	"github.com/ryanphan07/zugzwang/internal/parquetout"
	"github.com/ryanphan07/zugzwang/internal/pgn"
	"github.com/ryanphan07/zugzwang/internal/s3sink"
)

// DefaultMaxErrorShare is the CLI's default for Options.MaxErrorShare (D27).
const DefaultMaxErrorShare = 0.01

// maxErrorLogs caps the per-game parse error lines; later errors are only counted.
const maxErrorLogs = 20

// Options configures a run.
type Options struct {
	Salt        string
	Workers     int          // <= 0 means GOMAXPROCS
	RowsPerFile int          // File only; <= 0 means parquetout.DefaultRowsPerFile
	Logger      *slog.Logger // nil means slog.Default()
	// MaxErrorShare is the largest share of games read that may fail to parse
	// before File fails and leaves its output unchanged. The zero value allows none.
	MaxErrorShare float64
	// AllowErrors lets a run through with up to this many parse errors, whatever
	// their share, if at least one game parsed. A share of a small input would let
	// one bad game fail it (history's slices).
	AllowErrors int
	// Normalize, if set, adjusts each parsed game before rows are built (the
	// Chess.com reader sets the game ID and maps headers to Lichess's vocabulary).
	// An error counts as a parse error. Lichess input leaves it nil.
	Normalize func(*pgn.Game) error
	// TempDir holds ToStore's one part in progress; "" means os.TempDir().
	TempDir string
}

// StatsFile is the counts sidecar File writes next to the part files. The
// leading underscore makes Spark skip it when it reads the directory.
const StatsFile = "_parse_stats.json"

// SuccessFile is the empty marker ToStore writes last: a prefix without it is
// incomplete (D45).
const SuccessFile = "_SUCCESS"

// Stats counts games. Every game read is written, dropped or a parse error.
type Stats struct {
	GamesRead   int
	RowsWritten int
	ParseErrors int
	Dropped     map[features.DropReason]int
	// GamesByDate counts every game read (kept, dropped or failed) by its
	// UTCDate header, YYYY.MM.DD; a missing or unreadable date counts under "".
	GamesByDate map[string]int
}

// RowWriter receives rows from a single goroutine.
type RowWriter interface {
	Write([]features.Row) error
}

type result struct {
	rows   []features.Row
	reason features.DropReason
	gameID string
	date   string
	err    error
}

type job struct {
	raw []byte
	out chan<- result
}

// File parses a .pgn or .pgn.zst file into Parquet files in outDir and writes
// the run's counts to outDir/StatsFile.
func File(ctx context.Context, inPath, outDir string, opts Options) (Stats, error) {
	f, err := os.Open(inPath)
	if err != nil {
		return Stats{}, err
	}
	defer f.Close()

	var r io.Reader = f
	if strings.HasSuffix(inPath, ".zst") {
		dec, err := zstd.NewReader(f)
		if err != nil {
			return Stats{}, fmt.Errorf("open zstd stream: %w", err)
		}
		defer dec.Close()
		r = dec
	}

	return ReaderToDir(ctx, r, outDir, opts)
}

// ReaderToDir is File for a stream that is already open: ToDir, then the
// counts in outDir/StatsFile.
func ReaderToDir(ctx context.Context, r io.Reader, outDir string, opts Options) (Stats, error) {
	stats, err := ToDir(ctx, r, outDir, opts)
	if err != nil {
		return stats, err
	}
	return stats, writeStats(outDir, stats)
}

// ToDir parses a PGN stream into Parquet files in outDir, replacing earlier part
// files only on success (D20, D27).
func ToDir(ctx context.Context, r io.Reader, outDir string, opts Options) (Stats, error) {
	out, err := parquetout.New[features.Row](outDir, opts.RowsPerFile)
	if err != nil {
		return Stats{}, err
	}
	defer out.Abort()

	stats, err := Run(ctx, r, out, opts)
	if err != nil {
		return stats, err
	}
	if err := checkErrors(stats, opts); err != nil {
		return stats, err // the deferred Abort keeps the earlier output
	}
	return stats, out.Commit()
}

// ToStore parses a PGN stream into Parquet parts uploaded to store, for runs
// on AWS (D45). It clears the store's prefix first, uploads each part as soon
// as it fills and deletes it locally, then writes StatsFile and, last,
// SuccessFile. A failed run leaves the prefix without SuccessFile. If r has a
// BytesStreamed method, its count goes into StatsFile with the wall time.
func ToStore(ctx context.Context, r io.Reader, store s3sink.Store, opts Options) (Stats, error) {
	start := time.Now()
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}
	cleared, err := store.Clear(ctx)
	if err != nil {
		return Stats{}, err
	}
	log.Info("cleared output prefix", "objects_deleted", cleared)

	tmp, err := os.MkdirTemp(opts.TempDir, "zz-parts-")
	if err != nil {
		return Stats{}, fmt.Errorf("create part directory: %w", err)
	}
	defer os.RemoveAll(tmp)
	out, err := parquetout.NewStreaming[features.Row](tmp, opts.RowsPerFile, func(name, temp string) error {
		if err := s3sink.PutFile(ctx, store, name, temp); err != nil {
			return err
		}
		log.Info("part uploaded", "part", name, "elapsed_s", int(time.Since(start).Seconds()))
		return nil
	})
	if err != nil {
		return Stats{}, err
	}
	defer out.Abort()

	stats, err := Run(ctx, r, out, opts)
	if err != nil {
		return stats, err
	}
	if err := checkErrors(stats, opts); err != nil {
		return stats, err
	}
	if err := out.Commit(); err != nil {
		return stats, err
	}
	var extra runExtra
	if c, ok := r.(interface{ BytesStreamed() int64 }); ok {
		extra.BytesStreamed = c.BytesStreamed()
	}
	extra.WallSeconds = time.Since(start).Seconds()
	data, err := statsJSON(stats, extra)
	if err != nil {
		return stats, err
	}
	if err := store.Put(ctx, StatsFile, bytes.NewReader(data)); err != nil {
		return stats, err
	}
	return stats, store.Put(ctx, SuccessFile, bytes.NewReader(nil))
}

// runExtra is what only a streamed run knows; zero values are left out, so a
// local parse's StatsFile is unchanged.
type runExtra struct {
	BytesStreamed int64
	WallSeconds   float64
}

// statsJSON holds counts, dates and durations only.
func statsJSON(st Stats, extra runExtra) ([]byte, error) {
	data, err := json.MarshalIndent(struct {
		GamesRead     int                         `json:"games_read"`
		RowsWritten   int                         `json:"rows_written"`
		ParseErrors   int                         `json:"parse_errors"`
		Dropped       map[features.DropReason]int `json:"dropped"`
		GamesByDate   map[string]int              `json:"games_read_by_utc_date"`
		BytesStreamed int64                       `json:"bytes_streamed,omitempty"`
		WallSeconds   float64                     `json:"wall_time_s,omitempty"`
	}{st.GamesRead, st.RowsWritten, st.ParseErrors, st.Dropped, st.GamesByDate, extra.BytesStreamed, extra.WallSeconds}, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// writeStats replaces outDir/StatsFile. It holds counts and dates only.
// shortcut: written after the part files are swapped in, so a crash between
// the two leaves the previous run's counts until a rerun.
func writeStats(outDir string, st Stats) error {
	data, err := statsJSON(st, runExtra{})
	if err != nil {
		return err
	}
	temp := filepath.Join(outDir, "."+StatsFile+".tmp")
	if err := os.WriteFile(temp, data, 0o644); err != nil {
		return fmt.Errorf("write parse stats: %w", err)
	}
	return os.Rename(temp, filepath.Join(outDir, StatsFile))
}

// ErrNoGames means the input held no games at all. For a monthly file that is a
// broken download (D27); a player with no rated games looks the same.
var ErrNoGames = errors.New("read 0 games")

// checkErrors fails a run that read no games, or whose parse errors exceed both
// the allowed count and the allowed share of games read: each means the input or
// the parser is broken.
func checkErrors(st Stats, opts Options) error {
	if st.GamesRead == 0 {
		return ErrNoGames
	}
	if st.ParseErrors <= opts.AllowErrors && st.ParseErrors < st.GamesRead {
		return nil
	}
	if share := float64(st.ParseErrors) / float64(st.GamesRead); share > opts.MaxErrorShare {
		return fmt.Errorf("%d of %d games failed to parse, more than the allowed share %g", st.ParseErrors, st.GamesRead, opts.MaxErrorShare)
	}
	return nil
}

// Run parses every game in r. A game that cannot be parsed is counted and logged
// by ID; a read error, a write error or cancellation stops the run. All
// goroutines have exited when Run returns.
func Run(ctx context.Context, r io.Reader, w RowWriter, opts Options) (Stats, error) {
	workers := opts.Workers
	if workers <= 0 {
		workers = runtime.GOMAXPROCS(0)
	}
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}

	ctx, cancel := context.WithCancelCause(ctx)
	jobs := make(chan job)
	// order holds each game's result slot in input order. Its capacity bounds how
	// far the reader runs ahead of the writer, and so the memory in flight.
	order := make(chan chan result, 4*workers)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		read(ctx, cancel, r, jobs, order)
	}()
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			work(ctx, jobs, opts.Salt, opts.Normalize)
		}()
	}

	stats, err := write(ctx, order, w, log)
	cancel(err) // releases the reader and workers if the writer stopped early
	wg.Wait()
	if n := stats.ParseErrors - maxErrorLogs; n > 0 {
		log.Warn("further games failed to parse, not logged one by one", "count", n)
	}
	return stats, err
}

func read(ctx context.Context, cancel context.CancelCauseFunc, r io.Reader, jobs chan<- job, order chan<- chan result) {
	defer close(order)
	defer close(jobs)
	split := pgn.NewSplitter(r)
	for ctx.Err() == nil {
		raw, err := split.Next()
		if errors.Is(err, io.EOF) {
			return
		}
		if err != nil {
			cancel(fmt.Errorf("read input: %w", err)) // before the deferred closes
			return
		}
		out := make(chan result, 1) // buffered: a worker never blocks on it
		select {
		case order <- out:
		case <-ctx.Done():
			return
		}
		select {
		case jobs <- job{raw, out}:
		case <-ctx.Done():
			return
		}
	}
}

func work(ctx context.Context, jobs <-chan job, salt string, normalize func(*pgn.Game) error) {
	for {
		select {
		case j, ok := <-jobs:
			if !ok {
				return
			}
			j.out <- process(j.raw, salt, normalize)
		case <-ctx.Done():
			return
		}
	}
}

func process(raw []byte, salt string, normalize func(*pgn.Game) error) result {
	g, err := pgn.Parse(raw)
	date := g.Headers["UTCDate"]
	if _, bad := time.Parse("2006.01.02", date); bad != nil {
		date = "" // never echo an unreadable header value
	}
	if err == nil && normalize != nil {
		err = normalize(g)
	}
	if err != nil {
		return result{gameID: g.ID, date: date, err: err}
	}
	rows, reason, err := features.Rows(g, salt)
	return result{rows: rows, reason: reason, gameID: g.ID, date: date, err: err}
}

func write(ctx context.Context, order <-chan chan result, w RowWriter, log *slog.Logger) (Stats, error) {
	stats := Stats{Dropped: map[features.DropReason]int{}, GamesByDate: map[string]int{}}
	for {
		var next chan result
		var ok bool
		select {
		case next, ok = <-order:
		case <-ctx.Done():
			return stats, context.Cause(ctx)
		}
		if !ok {
			return stats, context.Cause(ctx) // nil unless the reader failed
		}
		var res result
		select {
		case res = <-next:
		case <-ctx.Done():
			return stats, context.Cause(ctx)
		}

		stats.GamesRead++
		stats.GamesByDate[res.date]++
		switch {
		case res.err != nil:
			stats.ParseErrors++
			if stats.ParseErrors > maxErrorLogs {
				continue
			}
			log.Warn("parse error", "game_id", res.gameID, "game_number", stats.GamesRead, "error", res.err)
		case res.reason != "":
			stats.Dropped[res.reason]++
		default:
			if err := w.Write(res.rows); err != nil {
				return stats, err
			}
			stats.RowsWritten += len(res.rows)
		}
	}
}
