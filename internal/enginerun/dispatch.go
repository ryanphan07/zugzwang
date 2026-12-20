package enginerun

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ryanphan07/zugzwang/internal/features"
	"github.com/ryanphan07/zugzwang/internal/labels"
	"github.com/ryanphan07/zugzwang/internal/parquetout"
	"github.com/ryanphan07/zugzwang/internal/s3sink"
)

// Mode is what a run does (D64).
type Mode string

const (
	ModeCheck  Mode = "check"  // fixture losses on Lambda, compared with the golden labels
	ModeProbe  Mode = "probe"  // the ProbeSize losses with the largest ranks, timing only
	ModeSample Mode = "sample" // the N losses with the smallest ranks, N from the probe (D66)
)

// HoldoutMonth is refused without Options.Holdout (D23). Its sample takes N
// from DiscoveryMonth's probe: it has no probe of its own (D77).
const (
	HoldoutMonth   = "2026-11"
	DiscoveryMonth = "2026-10"
)

// DefaultCapGBs is the circuit breaker: a run stops before the month's
// recorded billed GB-s (select and label, every mode) could pass it (D64).
const DefaultCapGBs = 160_000.0

// Invoker calls the function synchronously. Tests fake it.
type Invoker interface {
	// Invoke runs one RequestResponse invocation with LogType=Tail. A
	// throttle (TooManyRequestsException) returns an error wrapping ErrThrottled.
	Invoke(ctx context.Context, payload []byte) (InvokeResult, error)
	// UnreservedConcurrency is the account's UnreservedConcurrentExecutions.
	UnreservedConcurrency(ctx context.Context) (int, error)
}

// InvokeResult is one invocation's reply.
type InvokeResult struct {
	Payload       []byte
	FunctionError string // set when the handler returned an error
	LogTail       string // the decoded LogResult
}

// ErrThrottled marks a throttled invocation.
var ErrThrottled = errors.New("lambda throttled the invocation")

// ErrBudget is the circuit breaker's error.
var ErrBudget = errors.New("circuit breaker")

// Store reads and writes objects under one prefix (s3sink.S3 does).
type Store interface {
	Get(ctx context.Context, name string) ([]byte, error)
	Put(ctx context.Context, name string, body io.Reader) error
	List(ctx context.Context, sub string) ([]string, error)
}

// Options configures Run.
type Options struct {
	Mode        Mode
	Month       string
	Concurrency int // <= 0 means DefaultConcurrency
	Invoker     Invoker
	// Engine is s3://<bucket>/engine/month=<Month>/: select results, shards,
	// stats. Parts is s3://<bucket>/parquet/month=<Month>/ (probe, sample).
	// Labels is s3://<bucket>/engine/month=<Month>/labels/ (sample).
	Engine Store
	Parts  Store
	Labels s3sink.Store
	// Check mode: the parser's fixture rows and the golden labels file.
	Fixtures []features.Row
	Golden   []byte
	// Holdout runs the holdout month's sample, and nothing else (D77).
	// Discovery is then s3://<bucket>/engine/month=<DiscoveryMonth>/, whose
	// probe stats give N.
	Holdout   bool
	Discovery Store
	CapGBs    float64                         // <= 0 means DefaultCapGBs
	Backoff   func(attempt int) time.Duration // nil means backoff
	TempDir   string                          // local staging for the labels Parquet
	Log       io.Writer                       // progress: counts only; nil discards
}

// DefaultConcurrency fits the account's measured unreserved concurrency of 10
// (STATUS.md, Z2-S4b) with the 2 the dispatcher leaves free.
const DefaultConcurrency = 8

// maxThrottleRetries bounds retries of one throttled invocation.
const maxThrottleRetries = 10

// backoff is 1 s, 2 s, 4 s, ... capped at 60 s.
func backoff(attempt int) time.Duration {
	return time.Duration(math.Min(60, math.Pow(2, float64(attempt-1)))) * time.Second
}

// StatsFile is written under <mode>/ in the engine prefix.
const StatsFile = "_engine_stats.json"

// SampleInputs are D66's rule and its inputs, recorded with every probe and sample.
type SampleInputs struct {
	N            int     `json:"n_sample"`
	ShardSize    int     `json:"shard_size_k"`
	PerLossGBs   float64 `json:"g_gb_s_per_labelled_loss"`
	SelectGBs    float64 `json:"s_select_gb_s"`
	P99Seconds   float64 `json:"p99_s_per_labelled_loss"`
	BudgetGBs    float64 `json:"budget_gb_s"`
	Margin       float64 `json:"margin"`
	ProbeLosses  int     `json:"probe_labelled"`
	FromProbeRun string  `json:"from"`
	// NSourceMonth is the month whose probe gave N, when it is not the run's own (D77).
	NSourceMonth string `json:"n_source_month,omitempty"`
}

// Stats is a run's _engine_stats.json: counts, seconds, GB-s and hashes only.
type Stats struct {
	Mode              Mode                      `json:"mode"`
	Month             string                    `json:"month"`
	RowsRead          int                       `json:"rows_read"`
	LossesRead        int                       `json:"losses_read"`
	Excluded          map[labels.SkipReason]int `json:"excluded"`
	EligibleLosses    int                       `json:"eligible_losses"`
	Selected          int                       `json:"selected"`
	Labelled          int                       `json:"labelled"`
	Skipped           map[labels.SkipReason]int `json:"skipped"`
	Positions         int                       `json:"positions_evaluated"`
	Shards            int                       `json:"shards"`
	ShardsResumed     int                       `json:"shards_resumed"`
	ShardSize         int                       `json:"shard_size_k"`
	PlanHash          string                    `json:"plan_hash"`
	SelectInvocations int                       `json:"select_invocations"`
	LabelInvocations  int                       `json:"label_invocations"`
	ColdStarts        int                       `json:"cold_starts"`
	InitSeconds       float64                   `json:"init_s_total"`
	SelectGBs         float64                   `json:"select_billed_gb_s"`
	LabelGBs          float64                   `json:"label_billed_gb_s"`
	MonthGBs          float64                   `json:"month_billed_gb_s_recorded"`
	MeanSeconds       float64                   `json:"mean_s_per_labelled_loss"`
	P95Seconds        float64                   `json:"p95_s_per_labelled_loss"`
	P99Seconds        float64                   `json:"p99_s_per_labelled_loss"`
	MeanGBs           float64                   `json:"mean_gb_s_per_labelled_loss"`
	P95GBs            float64                   `json:"p95_gb_s_per_labelled_loss"`
	P99GBs            float64                   `json:"p99_gb_s_per_labelled_loss"`
	MaxMemUsedMB      int                       `json:"max_memory_used_mb"`
	MemoryMB          int                       `json:"memory_mb"`
	Concurrency       int                       `json:"concurrency"`
	Sample            *SampleInputs             `json:"sample_size,omitempty"`
	Golden            string                    `json:"golden,omitempty"` // check: match or MISMATCH
	LabelsSHA256      string                    `json:"labels_parquet_sha256,omitempty"`
	Engine            string                    `json:"engine"`
	Depth             int                       `json:"depth"`
}

// TotalGBs is this mode's select plus label billed GB-s.
func (s Stats) TotalGBs() float64 { return s.SelectGBs + s.LabelGBs }

// SkippedTotal sums the skip reasons.
func (s Stats) SkippedTotal() int {
	n := 0
	for _, v := range s.Skipped {
		n += v
	}
	return n
}

// selection is <mode>/select.json: the chosen losses in sample order and the
// select phase's counts and billing, so a rerun does not select again.
type selection struct {
	Mode        Mode                      `json:"mode"`
	Month       string                    `json:"month"`
	Size        int                       `json:"size"`
	RowsRead    int                       `json:"rows_read"`
	LossesRead  int                       `json:"losses_read"`
	Excluded    map[labels.SkipReason]int `json:"excluded"`
	Eligible    int                       `json:"eligible"`
	Invocations int                       `json:"invocations"`
	Billing     []Billing                 `json:"billing"`
	Losses      []Loss                    `json:"losses"`
}

// shardFile is <mode>/shards/<n>.json.
type shardFile struct {
	PlanHash string    `json:"plan_hash"`
	Shard    int       `json:"shard"`
	Losses   int       `json:"losses"`
	Engine   string    `json:"engine"`
	Billing  Billing   `json:"billing"`
	Outcomes []Outcome `json:"outcomes"`
}

type dispatcher struct {
	opts    Options
	ledger  *ledger
	retryMu sync.Mutex // one throttled invocation retries at a time
	logMu   sync.Mutex
}

func (d *dispatcher) logf(format string, args ...any) {
	if d.opts.Log == nil {
		return
	}
	d.logMu.Lock()
	defer d.logMu.Unlock()
	fmt.Fprintf(d.opts.Log, format+"\n", args...)
}

// Run does one mode for one month and writes <mode>/_engine_stats.json; a
// sample also writes the labels Parquet. Finished shards are kept on any
// error, so a rerun resumes (probe, sample).
func Run(ctx context.Context, opts Options) (Stats, error) {
	if err := validate(&opts); err != nil {
		return Stats{}, err
	}
	st := Stats{Mode: opts.Mode, Month: opts.Month, Concurrency: opts.Concurrency, MemoryMB: MemoryMB, Depth: labels.Depth,
		Excluded: map[labels.SkipReason]int{}, Skipped: map[labels.SkipReason]int{}}

	unreserved, err := opts.Invoker.UnreservedConcurrency(ctx)
	if err != nil {
		return st, fmt.Errorf("read account concurrency: %w", err)
	}
	if unreserved < opts.Concurrency+2 {
		return st, fmt.Errorf("the account's unreserved concurrency is %d, below concurrency %d + 2; lower -concurrency", unreserved, opts.Concurrency)
	}
	recorded, err := recordedGBs(ctx, opts.Engine)
	if err != nil {
		return st, err
	}
	d := &dispatcher{opts: opts, ledger: &ledger{spent: recorded, cap: opts.CapGBs}}
	d.logf("engine-run mode=%s month=%s concurrency=%d month_gb_s_recorded=%.1f cap_gb_s=%.0f", opts.Mode, opts.Month, opts.Concurrency, recorded, opts.CapGBs)

	var size int
	switch opts.Mode {
	case ModeProbe:
		size = ProbeSize
		st.ShardSize = 1
	case ModeSample:
		probes := opts.Engine
		if opts.Holdout {
			probes = opts.Discovery
		}
		in, err := readProbe(ctx, probes)
		if err != nil {
			return st, err
		}
		if opts.Holdout {
			in.NSourceMonth = DiscoveryMonth
		}
		size, st.ShardSize, st.Sample = in.N, in.ShardSize, &in
	case ModeCheck:
		st.ShardSize = 1
	}

	sel, err := d.selectLosses(ctx, size)
	if sel != nil {
		st.RowsRead, st.LossesRead, st.EligibleLosses = sel.RowsRead, sel.LossesRead, sel.Eligible
		maps(st.Excluded, sel.Excluded)
		st.SelectInvocations = sel.Invocations
		for _, b := range sel.Billing {
			st.SelectGBs += b.GBSeconds()
			addBilling(&st, b)
		}
	}
	if err != nil {
		return st, err
	}
	if opts.Mode == ModeSample && st.EligibleLosses < size+ProbeSize {
		return st, fmt.Errorf("the month has %d eligible losses: a sample of %d would overlap the probe's %d", st.EligibleLosses, size, ProbeSize)
	}
	st.Selected = len(sel.Losses)

	shards := planShards(sel.Losses, st.ShardSize)
	st.Shards = len(shards)
	st.PlanHash = planHash(opts.Mode, opts.Month, st.ShardSize, sel.Losses)
	files, err := d.label(ctx, shards, st.PlanHash, &st)
	if err != nil {
		return st, err
	}

	rows, seconds := summarize(&st, files)
	st.MeanSeconds, st.P95Seconds, st.P99Seconds = meanNearestRank(seconds, st.Labelled, st.LabelGBs)
	gbs := float64(MemoryMB) / 1024
	st.MeanGBs, st.P95GBs, st.P99GBs = st.MeanSeconds*gbs, st.P95Seconds*gbs, st.P99Seconds*gbs
	if st.Labelled > 0 {
		st.MeanGBs = st.LabelGBs / float64(st.Labelled)
	}
	st.MonthGBs = d.ledger.total()

	switch opts.Mode {
	case ModeCheck:
		st.Golden = "MISMATCH"
		if got, err := json.MarshalIndent(rows, "", "  "); err == nil && bytes.Equal(append(got, '\n'), opts.Golden) {
			st.Golden = "match"
		}
	case ModeProbe:
		in := SampleInputs{
			PerLossGBs: st.MeanGBs, SelectGBs: st.SelectGBs, P99Seconds: st.P99Seconds,
			BudgetGBs: SampleBudgetGBs, Margin: SampleMargin, ProbeLosses: st.Labelled, FromProbeRun: st.PlanHash,
		}
		in.N = SampleSize(in.SelectGBs, in.PerLossGBs)
		in.ShardSize = ShardSize(in.P99Seconds)
		st.Sample = &in
	case ModeSample:
		sum, err := d.writeLabels(ctx, rows)
		if err != nil {
			return st, err
		}
		st.LabelsSHA256 = sum
	}
	if err := writeJSON(ctx, opts.Engine, string(opts.Mode)+"/"+StatsFile, st); err != nil {
		return st, err
	}
	return st, nil
}

func validate(opts *Options) error {
	switch opts.Mode {
	case ModeCheck, ModeProbe, ModeSample:
	default:
		return fmt.Errorf("mode must be check, probe or sample, not %q", opts.Mode)
	}
	if _, err := time.Parse("2006-01", opts.Month); err != nil || len(opts.Month) != 7 {
		return fmt.Errorf("month must be YYYY-MM")
	}
	if opts.Month == HoldoutMonth && !opts.Holdout {
		return fmt.Errorf("%s is the holdout month (D23)", HoldoutMonth)
	}
	if opts.Holdout && (opts.Month != HoldoutMonth || opts.Mode != ModeSample) {
		return fmt.Errorf("the holdout flag is for mode sample and month %s only (D77)", HoldoutMonth)
	}
	if opts.Concurrency <= 0 {
		opts.Concurrency = DefaultConcurrency
	}
	if opts.CapGBs <= 0 {
		opts.CapGBs = DefaultCapGBs
	}
	if opts.Backoff == nil {
		opts.Backoff = backoff
	}
	if opts.Invoker == nil || opts.Engine == nil {
		return errors.New("enginerun: Invoker and Engine are required")
	}
	switch {
	case opts.Mode == ModeCheck && opts.Golden == nil:
		return errors.New("check needs the golden labels")
	case opts.Mode != ModeCheck && opts.Parts == nil:
		return errors.New("probe and sample need the parsed parts")
	case opts.Mode == ModeSample && opts.Labels == nil:
		return errors.New("sample needs the labels store")
	case opts.Holdout && opts.Discovery == nil:
		return errors.New("the holdout sample needs the discovery month's engine store")
	}
	return nil
}

func maps[K comparable](dst, src map[K]int) {
	for k, v := range src {
		dst[k] += v
	}
}

// readProbe reads the probe's stats and the sample size it recorded (D66).
// Without them, or with N = 0, the sample refuses to run.
func readProbe(ctx context.Context, engine Store) (SampleInputs, error) {
	data, err := engine.Get(ctx, string(ModeProbe)+"/"+StatsFile)
	if errors.Is(err, s3sink.ErrNotFound) {
		return SampleInputs{}, errors.New("sample needs the probe's " + StatsFile + ": run mode probe first (D66)")
	}
	if err != nil {
		return SampleInputs{}, err
	}
	var probe Stats
	if err := json.Unmarshal(data, &probe); err != nil {
		return SampleInputs{}, fmt.Errorf("probe stats: %w", err)
	}
	if probe.Sample == nil {
		return SampleInputs{}, errors.New("probe stats carry no sample size")
	}
	in := *probe.Sample
	// Recompute from the recorded inputs, so the rule, not a stored number, decides.
	in.N = SampleSize(in.SelectGBs, in.PerLossGBs)
	in.ShardSize = ShardSize(in.P99Seconds)
	if in.N <= 0 {
		return in, fmt.Errorf("the sample size rule gives N = 0 (S = %.1f GB-s, g = %.3f GB-s): no sample fits the budget (D66)", in.SelectGBs, in.PerLossGBs)
	}
	if in.N > MaxRanks {
		return in, fmt.Errorf("N = %d is above the %d keys one ranks response can carry", in.N, MaxRanks)
	}
	return in, nil
}

// recordedGBs sums the billed GB-s already recorded under the month's engine
// prefix: every mode's select.json and shards.
func recordedGBs(ctx context.Context, engine Store) (float64, error) {
	names, err := engine.List(ctx, "")
	if err != nil {
		return 0, err
	}
	total := 0.0
	for _, name := range names {
		switch {
		case strings.HasSuffix(name, "/select.json"):
			var s selection
			if err := readJSON(ctx, engine, name, &s); err != nil {
				return 0, err
			}
			for _, b := range s.Billing {
				total += b.GBSeconds()
			}
		case strings.Contains(name, "/shards/"):
			var s shardFile
			if err := readJSON(ctx, engine, name, &s); err != nil {
				return 0, err
			}
			total += s.Billing.GBSeconds()
		}
	}
	return total, nil
}

// ---- select -----------------------------------------------------------------

func (d *dispatcher) selectLosses(ctx context.Context, size int) (*selection, error) {
	opts := d.opts
	if opts.Mode == ModeCheck {
		return checkSelection(opts), nil
	}
	name := string(opts.Mode) + "/select.json"
	var sel selection
	err := readJSON(ctx, opts.Engine, name, &sel)
	switch {
	case err == nil:
		if sel.Size != size || sel.Mode != opts.Mode || sel.Month != opts.Month {
			return nil, fmt.Errorf("%s is for size %d, not %d: delete engine/month=%s/%s/ to select again", name, sel.Size, size, opts.Month, opts.Mode)
		}
		d.logf("select: resumed from %s (%d losses)", name, len(sel.Losses))
		return &sel, nil
	case !errors.Is(err, s3sink.ErrNotFound):
		return nil, err
	}

	parts, err := listParts(ctx, opts.Parts, opts.Month)
	if err != nil {
		return nil, err
	}
	sel = selection{Mode: opts.Mode, Month: opts.Month, Size: size, Excluded: map[labels.SkipReason]int{}}
	probe := opts.Mode == ModeProbe
	var mu sync.Mutex
	record := func(b Billing) {
		mu.Lock()
		defer mu.Unlock()
		sel.Invocations++
		sel.Billing = append(sel.Billing, b)
	}

	// Pass 1: each part's `size` smallest keys.
	ranks := make([]Response, len(parts))
	err = forEach(ctx, len(parts), opts.Concurrency, func(stop context.Context, i int) error {
		res, b, err := d.invoke(stop, ctx, Request{Op: OpRanks, Part: parts[i], Probe: probe, Limit: size})
		if b != nil {
			record(*b)
		}
		ranks[i] = res
		return err
	})
	if err != nil {
		return &sel, fmt.Errorf("select ranks: %w", err)
	}
	var all []uint64
	for _, r := range ranks {
		if r.Counts == nil {
			return &sel, errors.New("select ranks: a response has no counts")
		}
		sel.RowsRead += r.Counts.Rows
		sel.LossesRead += r.Counts.Losses
		sel.Eligible += r.Counts.Eligible
		maps(sel.Excluded, r.Counts.Excluded)
		all = append(all, r.Keys...)
	}
	if sel.Eligible < size {
		return &sel, fmt.Errorf("the month has %d eligible losses, fewer than %d", sel.Eligible, size)
	}
	if opts.Mode == ModeSample && sel.Eligible < size+ProbeSize {
		return &sel, fmt.Errorf("the month has %d eligible losses: a sample of %d would overlap the probe's %d", sel.Eligible, size, ProbeSize)
	}
	slices.Sort(all)
	threshold := all[size-1]
	d.logf("select: parts=%d eligible=%d", len(parts), sel.Eligible)

	// Pass 2: the losses with key <= threshold, from the parts that have any.
	var need []int
	for i, r := range ranks {
		if len(r.Keys) > 0 && r.Keys[0] <= threshold {
			need = append(need, i)
		}
	}
	found := make([][]Loss, len(need))
	err = forEach(ctx, len(need), opts.Concurrency, func(stop context.Context, j int) error {
		req := Request{Op: OpRows, Part: parts[need[j]], Probe: probe, Max: threshold}
		for {
			res, b, err := d.invoke(stop, ctx, req)
			if b != nil {
				record(*b)
			}
			if err != nil {
				return err
			}
			found[j] = append(found[j], res.Losses...)
			if !res.More || len(res.Losses) == 0 {
				return nil
			}
			c := res.Losses[len(res.Losses)-1].cursor()
			req.After = &c
		}
	})
	if err != nil {
		return &sel, fmt.Errorf("select rows: %w", err)
	}
	var losses []Loss
	for _, f := range found {
		losses = append(losses, f...)
	}
	slices.SortFunc(losses, func(a, b Loss) int { return compareCursor(a.cursor(), b.cursor()) })
	if len(losses) < size {
		return &sel, fmt.Errorf("select rows returned %d losses, fewer than %d", len(losses), size)
	}
	sel.Losses = losses[:size] // ties at the threshold are cut by (game_id, color)
	if err := writeJSON(ctx, opts.Engine, name, sel); err != nil {
		return &sel, err
	}
	return &sel, nil
}

// checkSelection takes every eligible fixture loss in input order: the golden
// labels are in that order.
func checkSelection(opts Options) *selection {
	sel := &selection{Mode: ModeCheck, Month: opts.Month, Excluded: map[labels.SkipReason]int{}}
	for _, r := range opts.Fixtures {
		sel.RowsRead++
		if r.Score != 0 {
			continue
		}
		sel.LossesRead++
		if reason, ok := Excluded(r.Termination); ok {
			sel.Excluded[reason]++
			continue
		}
		sel.Eligible++
		sel.Losses = append(sel.Losses, Loss{
			Key: Rank(r.GameID, r.Color), GameID: r.GameID, Color: r.Color,
			Termination: r.Termination, Plies: r.Plies, MovesSAN: r.MovesSAN,
		})
	}
	sel.Size = len(sel.Losses)
	return sel
}

// listParts returns the month's part names relative to parquet/, and requires
// the parse's _SUCCESS marker (D45).
func listParts(ctx context.Context, parts Store, month string) ([]string, error) {
	names, err := parts.List(ctx, "")
	if err != nil {
		return nil, err
	}
	var out []string
	success := false
	for _, n := range names {
		switch {
		case n == "_SUCCESS":
			success = true
		case strings.HasPrefix(n, "part-") && strings.HasSuffix(n, ".parquet"):
			out = append(out, "month="+month+"/"+n)
		}
	}
	if !success {
		return nil, fmt.Errorf("parquet/month=%s/ has no _SUCCESS: the month parse did not finish (D45)", month)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("parquet/month=%s/ has no part files", month)
	}
	sort.Strings(out)
	return out, nil
}

// ---- label ------------------------------------------------------------------

// planShards cuts losses, in order, into shards of at most k losses and at
// most ShardBudgetBytes of JSON. The cut depends only on the losses and k.
func planShards(losses []Loss, k int) [][]Loss {
	var shards [][]Loss
	start, used := 0, 0
	for i, l := range losses {
		b, _ := json.Marshal(l)
		if i > start && (i-start >= k || used+len(b)+1 > ShardBudgetBytes) {
			shards = append(shards, losses[start:i])
			start, used = i, 0
		}
		used += len(b) + 1
	}
	if start < len(losses) {
		shards = append(shards, losses[start:])
	}
	return shards
}

// planHash identifies a shard plan, so a rerun never mixes shards of two plans.
func planHash(mode Mode, month string, k int, losses []Loss) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\n%s\n%d\n", mode, month, k)
	for _, l := range losses {
		fmt.Fprintf(h, "%s:%s\n", l.GameID, l.Color)
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

func shardName(mode Mode, n int) string { return fmt.Sprintf("%s/shards/%05d.json", mode, n) }

func (d *dispatcher) label(ctx context.Context, shards [][]Loss, plan string, st *Stats) ([]shardFile, error) {
	opts := d.opts
	files := make([]shardFile, len(shards))
	done := make([]bool, len(shards))
	if opts.Mode != ModeCheck { // a check always runs the current image
		names, err := opts.Engine.List(ctx, string(opts.Mode)+"/shards/")
		if err != nil {
			return nil, err
		}
		for _, name := range names {
			var f shardFile
			if err := readJSON(ctx, opts.Engine, name, &f); err != nil {
				return nil, err
			}
			if f.PlanHash != plan {
				return nil, fmt.Errorf("%s belongs to another shard plan: delete engine/month=%s/%s/ to start over", name, opts.Month, opts.Mode)
			}
			if f.Shard < 0 || f.Shard >= len(shards) || name != shardName(opts.Mode, f.Shard) || f.Losses != len(shards[f.Shard]) {
				return nil, fmt.Errorf("%s does not match the shard plan", name)
			}
			files[f.Shard], done[f.Shard] = f, true
			st.ShardsResumed++
		}
	}
	var todo []int
	for i := range shards {
		if !done[i] {
			todo = append(todo, i)
		}
	}
	d.logf("label: shards=%d resumed=%d to_run=%d k=%d", len(shards), st.ShardsResumed, len(todo), st.ShardSize)

	var mu sync.Mutex
	finished := 0
	err := forEach(ctx, len(todo), opts.Concurrency, func(stop context.Context, j int) error {
		n := todo[j]
		res, b, err := d.invoke(stop, ctx, Request{Op: OpLabel, Losses: shards[n], TimingOnly: opts.Mode == ModeProbe})
		if err != nil {
			return fmt.Errorf("shard %d: %w", n, err)
		}
		if len(res.Outcomes) != len(shards[n]) {
			return fmt.Errorf("shard %d: %d outcomes for %d losses", n, len(res.Outcomes), len(shards[n]))
		}
		f := shardFile{PlanHash: plan, Shard: n, Losses: len(shards[n]), Engine: res.Engine, Billing: *b, Outcomes: res.Outcomes}
		if err := writeJSON(ctx, opts.Engine, shardName(opts.Mode, n), f); err != nil {
			return err
		}
		mu.Lock()
		files[n] = f
		finished++
		if finished%50 == 0 || finished == len(todo) {
			d.logf("label: %d/%d shards done month_gb_s=%.1f", finished, len(todo), d.ledger.total())
		}
		mu.Unlock()
		return nil
	})
	if err != nil {
		return nil, err
	}
	return files, nil
}

// summarize folds the shards, in shard order, into st and returns the labels
// in sample order and each labelled loss's billed seconds (its shard's billed
// seconds over the shard's labelled losses).
func summarize(st *Stats, files []shardFile) ([]labels.Row, []float64) {
	var rows []labels.Row
	var seconds []float64
	for _, f := range files {
		st.LabelInvocations++
		st.LabelGBs += f.Billing.GBSeconds()
		addBilling(st, f.Billing)
		if f.Engine != "" {
			st.Engine = f.Engine
		}
		labelled := 0
		for _, o := range f.Outcomes {
			st.Positions += o.Positions
			if !o.Labelled {
				st.Skipped[o.Skip]++
				continue
			}
			labelled++
			if o.Label != nil {
				rows = append(rows, *o.Label)
			}
		}
		st.Labelled += labelled
		for range labelled {
			seconds = append(seconds, f.Billing.Seconds()/float64(labelled))
		}
	}
	return rows, seconds
}

func addBilling(st *Stats, b Billing) {
	if b.Cold {
		st.ColdStarts++
		st.InitSeconds += b.InitMs / 1000
	}
	st.MaxMemUsedMB = max(st.MaxMemUsedMB, b.MaxMemUsedMB)
}

// meanNearestRank: the mean is all label-phase billed seconds over labelled
// losses (skipped losses' time included, so g never understates the cost);
// p95 and p99 are nearest-rank over per-loss seconds.
func meanNearestRank(xs []float64, labelled int, labelGBs float64) (mean, p95, p99 float64) {
	if len(xs) == 0 || labelled == 0 {
		return 0, 0, 0
	}
	s := slices.Clone(xs)
	slices.Sort(s)
	rank := func(p float64) float64 { return s[int(math.Ceil(p*float64(len(s))))-1] }
	mean = labelGBs / (float64(MemoryMB) / 1024) / float64(labelled)
	return mean, rank(0.95), rank(0.99)
}

// writeLabels writes the sample's labels (D60 schema) in sample order to
// one local Parquet directory, replaces the labels prefix with it, and returns
// the SHA-256 of the part files in order.
func (d *dispatcher) writeLabels(ctx context.Context, rows []labels.Row) (string, error) {
	dir, err := os.MkdirTemp(d.opts.TempDir, "zz-labels-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	w, err := parquetout.New[labels.Row](dir, 0)
	if err != nil {
		return "", err
	}
	defer w.Abort()
	if err := w.Write(rows); err != nil {
		return "", err
	}
	if err := w.Commit(); err != nil {
		return "", err
	}
	paths, err := filepath.Glob(filepath.Join(dir, "part-*.parquet"))
	if err != nil {
		return "", err
	}
	sort.Strings(paths)
	if _, err := d.opts.Labels.Clear(ctx); err != nil {
		return "", err
	}
	h := sha256.New()
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			return "", err
		}
		h.Write(data)
		if err := d.opts.Labels.Put(ctx, filepath.Base(p), bytes.NewReader(data)); err != nil {
			return "", err
		}
	}
	if err := d.opts.Labels.Put(ctx, "_SUCCESS", bytes.NewReader(nil)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ---- invoke, breaker, pool ----------------------------------------------------

// ledger is the circuit breaker: an invocation starts only if the billed GB-s
// recorded so far, plus the worst case of every invocation in flight and of
// this one, stays within the cap. So the month's total never passes the cap,
// whatever the invocations in flight bill.
type ledger struct {
	mu       sync.Mutex
	spent    float64
	inFlight int
	cap      float64
}

func (l *ledger) reserve() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.spent+float64(l.inFlight+1)*MaxInvocationGBs > l.cap {
		return fmt.Errorf("%w: %.1f GB-s billed for the month and %d invocations in flight; one more could pass the %.0f GB-s cap", ErrBudget, l.spent, l.inFlight, l.cap)
	}
	l.inFlight++
	return nil
}

// settle ends a reservation with what the invocation billed.
func (l *ledger) settle(gbs float64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.inFlight--
	l.spent += gbs
}

func (l *ledger) total() float64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.spent
}

// invoke sends one request and returns its response and billing. A throttle
// is retried, with backoff, by one invocation at a time across the run.
//
// Two contexts: stop ends when any worker fails (forEach's group context) and
// only prevents new invocations and retries; ctx is the run's own context and
// is the only one that aborts an invocation in flight. On Lambda an aborted
// call keeps running and billing, so after a sibling's error (the breaker,
// say) the invocations in flight finish and their shards are kept.
func (d *dispatcher) invoke(stop, ctx context.Context, req Request) (Response, *Billing, error) {
	payload, err := json.Marshal(req)
	if err != nil {
		return Response{}, nil, err
	}
	if len(payload) > MaxPayloadBytes {
		return Response{}, nil, fmt.Errorf("request of %d bytes is over the %d-byte limit", len(payload), MaxPayloadBytes)
	}
	res, b, err := d.invokeOnce(stop, ctx, payload)
	if errors.Is(err, ErrThrottled) {
		d.retryMu.Lock()
		defer d.retryMu.Unlock()
		for attempt := 1; errors.Is(err, ErrThrottled); attempt++ {
			if attempt > maxThrottleRetries {
				return Response{}, nil, fmt.Errorf("still throttled after %d retries: %w", maxThrottleRetries, err)
			}
			d.logf("throttled: retry %d", attempt)
			if err := sleep(stop, d.opts.Backoff(attempt)); err != nil {
				return Response{}, nil, err
			}
			res, b, err = d.invokeOnce(stop, ctx, payload)
		}
	}
	return res, b, err
}

func (d *dispatcher) invokeOnce(stop, ctx context.Context, payload []byte) (Response, *Billing, error) {
	if err := context.Cause(stop); err != nil {
		return Response{}, nil, err
	}
	if err := d.ledger.reserve(); err != nil {
		return Response{}, nil, err
	}
	out, err := d.opts.Invoker.Invoke(ctx, payload)
	if err != nil {
		// Throttled or never sent: nothing billed. A transport error after
		// the function ran is charged at the worst case, as is a missing REPORT.
		if errors.Is(err, ErrThrottled) {
			d.ledger.settle(0)
		} else {
			d.ledger.settle(MaxInvocationGBs)
		}
		return Response{}, nil, err
	}
	b, err := ParseReport(out.LogTail)
	if err != nil {
		d.ledger.settle(MaxInvocationGBs)
		return Response{}, nil, err
	}
	d.ledger.settle(b.GBSeconds())
	if out.FunctionError != "" {
		return Response{}, &b, fmt.Errorf("function error (%s): %s", out.FunctionError, errorMessage(out.Payload))
	}
	var res Response
	if err := json.Unmarshal(out.Payload, &res); err != nil {
		return Response{}, &b, fmt.Errorf("decode response: %w", err)
	}
	return res, &b, nil
}

// errorMessage pulls errorMessage out of Lambda's error payload.
func errorMessage(payload []byte) string {
	var e struct {
		ErrorMessage string `json:"errorMessage"`
	}
	if json.Unmarshal(payload, &e) == nil && e.ErrorMessage != "" {
		return e.ErrorMessage
	}
	return "no message"
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}

// forEach runs fn(stop, i) for i in [0, n) on at most workers goroutines. The
// first error cancels stop, so no new item starts; forEach returns after
// every goroutine has exited.
func forEach(ctx context.Context, n, workers int, fn func(ctx context.Context, i int) error) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	next := make(chan int)
	var wg sync.WaitGroup
	for range max(1, min(workers, n)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				if ctx.Err() != nil {
					return
				}
				if err := fn(ctx, i); err != nil {
					cancel(err)
					return
				}
			}
		}()
	}
feed:
	for i := range n {
		select {
		case next <- i:
		case <-ctx.Done():
			break feed
		}
	}
	close(next)
	wg.Wait()
	return context.Cause(ctx)
}

// ---- JSON objects -------------------------------------------------------------

func readJSON(ctx context.Context, st Store, name string, v any) error {
	data, err := st.Get(ctx, name)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

func writeJSON(ctx context.Context, st Store, name string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return st.Put(ctx, name, bytes.NewReader(append(data, '\n')))
}
