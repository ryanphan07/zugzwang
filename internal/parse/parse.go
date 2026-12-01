// Package parse runs the PGN-to-rows pipeline: one reader splits the stream into
// games, a bounded pool of workers parses them, and one writer stores the rows
// in input order, so the same input always gives the same output.
package parse

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"runtime"
	"strings"
	"sync"

	"github.com/klauspost/compress/zstd"

	"github.com/ryanphan07/zugzwang/internal/features"
	"github.com/ryanphan07/zugzwang/internal/parquetout"
	"github.com/ryanphan07/zugzwang/internal/pgn"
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
}

// Stats counts games. Every game read is written, dropped or a parse error.
type Stats struct {
	GamesRead   int
	RowsWritten int
	ParseErrors int
	Dropped     map[features.DropReason]int
}

// RowWriter receives rows from a single goroutine.
type RowWriter interface {
	Write([]features.Row) error
}

type result struct {
	rows   []features.Row
	reason features.DropReason
	gameID string
	err    error
}

type job struct {
	raw []byte
	out chan<- result
}

// File parses a .pgn or .pgn.zst file into Parquet files in outDir.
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

	out, err := parquetout.New(outDir, opts.RowsPerFile)
	if err != nil {
		return Stats{}, err
	}
	defer out.Abort()

	stats, err := Run(ctx, r, out, opts)
	if err != nil {
		return stats, err
	}
	if err := checkErrors(stats, opts.MaxErrorShare); err != nil {
		return stats, err // the deferred Abort keeps the earlier output
	}
	return stats, out.Commit()
}

// checkErrors fails a run that read no games, or whose parse errors exceed the
// allowed share of games read: both mean the input or the parser is broken.
func checkErrors(st Stats, maxShare float64) error {
	if st.GamesRead == 0 {
		return errors.New("read 0 games")
	}
	if share := float64(st.ParseErrors) / float64(st.GamesRead); share > maxShare {
		return fmt.Errorf("%d of %d games failed to parse, more than the allowed share %g", st.ParseErrors, st.GamesRead, maxShare)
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
			work(ctx, jobs, opts.Salt)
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

func work(ctx context.Context, jobs <-chan job, salt string) {
	for {
		select {
		case j, ok := <-jobs:
			if !ok {
				return
			}
			j.out <- process(j.raw, salt)
		case <-ctx.Done():
			return
		}
	}
}

func process(raw []byte, salt string) result {
	g, err := pgn.Parse(raw)
	if err != nil {
		return result{gameID: g.ID, err: err}
	}
	rows, reason, err := features.Rows(g, salt)
	return result{rows: rows, reason: reason, gameID: g.ID, err: err}
}

func write(ctx context.Context, order <-chan chan result, w RowWriter, log *slog.Logger) (Stats, error) {
	stats := Stats{Dropped: map[features.DropReason]int{}}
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
