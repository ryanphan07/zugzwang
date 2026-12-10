package labels

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/parquet-go/parquet-go"

	"github.com/ryanphan07/zugzwang/internal/features"
	"github.com/ryanphan07/zugzwang/internal/parquetout"
	"github.com/ryanphan07/zugzwang/internal/uci"
)

// Row is one labelled loss, attached to the loser's row by (GameID, Color) (D20, D60).
type Row struct {
	GameID         string  `parquet:"game_id" json:"game_id"`
	Color          string  `parquet:"color,dict" json:"color"`
	Blunder        bool    `parquet:"blunder" json:"blunder"`
	Humiliation    bool    `parquet:"humiliation" json:"humiliation"`
	MaxDrop        float64 `parquet:"max_drop" json:"max_drop"`
	MateMoves      int32   `parquet:"mate_moves" json:"mate_moves"`
	ExtraPromotion bool    `parquet:"extra_promotion" json:"extra_promotion"`
	Positions      int32   `parquet:"positions" json:"positions"`
	Engine         string  `parquet:"engine,dict" json:"engine"`
	Depth          int32   `parquet:"depth" json:"depth"`
}

// SkipReason says why a loss gets no label.
type SkipReason string

// The skip reasons, in the order they are checked.
const (
	SkipRulesInfraction SkipReason = "rules_infraction" // excluded from all analysis (D28)
	SkipUnterminated    SkipReason = "unterminated"     // excluded from all analysis (D28)
	SkipNoMoves         SkipReason = "no_moves"         // the loser made no moves
	SkipIllegalMoves    SkipReason = "illegal_moves"    // moves_san does not replay
)

// StatsFile is the counts sidecar written next to the part files.
const StatsFile = "_label_stats.json"

// Engine options fixed by D59.
var engineOptions = uci.Options{Threads: 1, Hash: 16}

// Options configures a run.
type Options struct {
	EnginePath string
	Workers    int // <= 0 means GOMAXPROCS; never more than the losses selected
	Limit      int // > 0 keeps the Limit most recent losses by utc_start
	// PlayerKey, if set, keeps only that player's rows: in personal Parquet,
	// which holds both players' rows (D34), the account owner's own losses.
	PlayerKey string
}

// Stats holds counts and durations only, never game IDs.
type Stats struct {
	RowsRead       int                `json:"rows_read"`
	PlayerOnly     bool               `json:"player_only"` // losses counted for one player key only
	LossesRead     int                `json:"losses_read"`
	LossesSelected int                `json:"losses_selected"`
	Limit          int                `json:"limit,omitempty"`
	Labelled       int                `json:"labelled"`
	Skipped        map[SkipReason]int `json:"skipped"`
	Blunders       int                `json:"blunders"`
	Humiliations   int                `json:"humiliations"`
	Positions      int                `json:"positions_evaluated"`
	Workers        int                `json:"workers"`
	WallSeconds    float64            `json:"wall_time_s"`
	MeanSeconds    float64            `json:"mean_s_per_labelled_loss"`
	P95Seconds     float64            `json:"p95_s_per_labelled_loss"`
	Engine         string             `json:"engine"`
	Depth          int                `json:"depth"`
}

// Dir labels the losses in the parser's Parquet directory inDir into Parquet
// files in outDir, replacing earlier part files only on success (D20), then
// writes outDir/StatsFile.
func Dir(ctx context.Context, inDir, outDir string, opts Options) (Stats, error) {
	start := time.Now()
	rows, err := readRows(inDir)
	if err != nil {
		return Stats{}, err
	}
	st := Stats{RowsRead: len(rows), PlayerOnly: opts.PlayerKey != "", Limit: max(opts.Limit, 0), Depth: Depth, Skipped: map[SkipReason]int{}}
	st.LossesRead = len(selectLosses(rows, opts.PlayerKey, 0))
	losses := selectLosses(rows, opts.PlayerKey, opts.Limit)
	st.LossesSelected = len(losses)

	out, err := parquetout.New[Row](outDir, 0)
	if err != nil {
		return st, err
	}
	defer out.Abort()
	if err := run(ctx, losses, out, opts, &st); err != nil {
		return st, err
	}
	if err := out.Commit(); err != nil {
		return st, err
	}
	st.WallSeconds = time.Since(start).Seconds()
	return st, writeStats(outDir, st)
}

// readRows reads every part file in name order, so input order is stable.
func readRows(dir string) ([]features.Row, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "part-*.parquet"))
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("no part-*.parquet files in %s", dir)
	}
	sort.Strings(paths)
	var rows []features.Row
	for _, p := range paths {
		part, err := parquet.ReadFile[features.Row](p)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", filepath.Base(p), err)
		}
		rows = append(rows, part...)
	}
	return rows, nil
}

// selectLosses keeps rows with score 0 (of playerKey's rows, if it is set) in
// input order; with limit > 0, only the limit most recent by utc_start (ties
// broken by game_id, color).
func selectLosses(rows []features.Row, playerKey string, limit int) []features.Row {
	type indexed struct {
		i int
		r features.Row
	}
	var losses []indexed
	for i, r := range rows {
		if r.Score == 0 && (playerKey == "" || r.PlayerKey == playerKey) {
			losses = append(losses, indexed{i, r})
		}
	}
	if limit > 0 && len(losses) > limit {
		slices.SortStableFunc(losses, func(a, b indexed) int {
			return cmp.Or(b.r.UTCStart.Compare(a.r.UTCStart), cmp.Compare(a.r.GameID, b.r.GameID), cmp.Compare(a.r.Color, b.r.Color))
		})
		losses = losses[:limit]
		slices.SortFunc(losses, func(a, b indexed) int { return cmp.Compare(a.i, b.i) })
	}
	out := make([]features.Row, len(losses))
	for i, l := range losses {
		out[i] = l.r
	}
	return out
}

type result struct {
	row       *Row
	skip      SkipReason
	positions int
	seconds   float64
	err       error
}

type job struct {
	loss features.Row
	out  chan<- result
}

// run labels losses with a bounded pool: a feeder hands out losses in order,
// each worker owns one engine process, and this goroutine is the only writer,
// taking results in input order so the output is the same for any worker
// count. All goroutines and engines are gone when run returns.
func run(ctx context.Context, losses []features.Row, w *parquetout.Writer[Row], opts Options, st *Stats) error {
	workers := opts.Workers
	if workers <= 0 {
		workers = runtime.GOMAXPROCS(0)
	}
	workers = max(1, min(workers, len(losses)))
	st.Workers = workers

	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	jobs := make(chan job)
	order := make(chan chan result, 4*workers)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(order)
		defer close(jobs)
		for _, l := range losses {
			res := make(chan result, 1) // buffered: a worker never blocks on it
			select {
			case order <- res:
			case <-ctx.Done():
				return
			}
			select {
			case jobs <- job{l, res}:
			case <-ctx.Done():
				return
			}
		}
	}()
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := work(ctx, opts.EnginePath, jobs); err != nil {
				cancel(err)
			}
		}()
	}

	var seconds []float64
	err := collect(ctx, order, func(res result) error {
		if res.err != nil {
			return res.err
		}
		if res.skip != "" {
			st.Skipped[res.skip]++
			return nil
		}
		st.Labelled++
		st.Positions += res.positions
		st.Engine = res.row.Engine
		if res.row.Blunder {
			st.Blunders++
		}
		if res.row.Humiliation {
			st.Humiliations++
		}
		seconds = append(seconds, res.seconds)
		return w.Write([]Row{*res.row})
	})
	cancel(err) // releases the feeder and workers if the writer stopped early
	wg.Wait()
	st.MeanSeconds, st.P95Seconds = meanP95(seconds)
	return err
}

func collect(ctx context.Context, order <-chan chan result, write func(result) error) error {
	for {
		var next chan result
		var ok bool
		select {
		case next, ok = <-order:
		case <-ctx.Done():
			return context.Cause(ctx)
		}
		if !ok {
			return context.Cause(ctx) // nil unless a worker failed
		}
		select {
		case res := <-next:
			if err := write(res); err != nil {
				return err
			}
		case <-ctx.Done():
			return context.Cause(ctx)
		}
	}
}

// work starts this worker's engine and labels jobs until they run out. An
// engine failure ends the run: a loss is never silently left out.
func work(ctx context.Context, enginePath string, jobs <-chan job) error {
	eng, err := uci.Start(ctx, enginePath, engineOptions)
	if err != nil {
		return err
	}
	defer eng.Close()
	for {
		select {
		case j, ok := <-jobs:
			if !ok {
				return nil
			}
			res := labelOne(ctx, eng, j.loss)
			j.out <- res
			if res.err != nil {
				return res.err
			}
		case <-ctx.Done():
			return nil
		}
	}
}

// labelOne applies the skip rules, then scores the window with the engine.
func labelOne(ctx context.Context, eng *uci.Engine, loss features.Row) result {
	switch loss.Termination {
	case "Rules infraction":
		return result{skip: SkipRulesInfraction}
	case "Unterminated":
		return result{skip: SkipUnterminated}
	}
	loserWhite := loss.Color == "white"
	first, ok := Window(int(loss.Plies), loserWhite)
	if !ok {
		return result{skip: SkipNoMoves}
	}
	g, err := Replay(loss.MovesSAN)
	if err != nil || len(g.Plies) != int(loss.Plies) {
		return result{skip: SkipIllegalMoves}
	}

	begin := time.Now()
	if err := eng.NewGame(ctx); err != nil {
		return result{err: fmt.Errorf("engine: %w", err)}
	}
	n := EnginePositions(g, first)
	scores := make([]uci.Score, n)
	for i := range n {
		if scores[i], err = eng.Eval(ctx, g.UCI(first+i), Depth); err != nil {
			return result{err: fmt.Errorf("engine: %w", err)}
		}
	}
	l := Classify(g, loserWhite, first, Evals(g, first, scores))
	return result{
		row: &Row{
			GameID: loss.GameID, Color: loss.Color,
			Blunder: l.Blunder, Humiliation: l.Humiliation, MaxDrop: l.MaxDrop,
			MateMoves: int32(l.MateMoves), ExtraPromotion: l.ExtraPromotion,
			Positions: int32(n), Engine: eng.Name(), Depth: Depth,
		},
		positions: n,
		seconds:   time.Since(begin).Seconds(),
	}
}

// meanP95 uses the nearest-rank p95.
func meanP95(xs []float64) (mean, p95 float64) {
	if len(xs) == 0 {
		return 0, 0
	}
	s := slices.Clone(xs)
	slices.Sort(s)
	sum := 0.0
	for _, x := range s {
		sum += x
	}
	rank := int(math.Ceil(0.95*float64(len(s)))) - 1
	return sum / float64(len(s)), s[rank]
}

// writeStats replaces outDir/StatsFile.
func writeStats(outDir string, st Stats) error {
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	temp := filepath.Join(outDir, "."+StatsFile+".tmp")
	if err := os.WriteFile(temp, append(data, '\n'), 0o644); err != nil {
		return fmt.Errorf("write label stats: %w", err)
	}
	return os.Rename(temp, filepath.Join(outDir, StatsFile))
}

// StartEngine starts an engine with D59's options (Threads=1, Hash=16). The
// Lambda handler keeps one for the container's life (D63); cancelling ctx
// kills the process.
func StartEngine(ctx context.Context, path string) (*uci.Engine, error) {
	return uci.Start(ctx, path, engineOptions)
}

// Outcome is one loss's label, or the reason it has none.
type Outcome struct {
	Row       *Row
	Skip      SkipReason
	Positions int
	Seconds   float64 // engine time for this loss
}

// LabelLoss labels one loss exactly as Dir does (labelOne). An error means
// the engine failed and must not be reused.
func LabelLoss(ctx context.Context, eng *uci.Engine, loss features.Row) (Outcome, error) {
	res := labelOne(ctx, eng, loss)
	return Outcome{Row: res.row, Skip: res.skip, Positions: res.positions, Seconds: res.seconds}, res.err
}
