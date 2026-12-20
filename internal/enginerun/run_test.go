package enginerun

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/parquet-go/parquet-go"

	"github.com/ryanphan07/zugzwang/internal/features"
	"github.com/ryanphan07/zugzwang/internal/labels"
	"github.com/ryanphan07/zugzwang/internal/s3sink"
	"github.com/ryanphan07/zugzwang/internal/s3sink/fakes3"
	_ "github.com/ryanphan07/zugzwang/internal/testflag"
	"github.com/ryanphan07/zugzwang/internal/uci/ucitest"
)

func TestMain(m *testing.M) {
	ucitest.ServeIfEngine()
	os.Exit(m.Run())
}

const (
	flat     = "../../testdata/engine/flat.uci"
	fixtures = "../../testdata/parquet/fixtures"
	month    = "2026-10"
	bucket   = "zz-data-test"
)

// games that replay legally: SAN, plies, and the loser's color.
var games = []struct {
	san   string
	plies int32
	loser string
	term  string
}{
	{"f3 e5 g4 Qh4#", 4, "white", "Normal"},
	{"e4 e5 Qh5 Nc6 Bc4 Nf6 Qxf7#", 7, "black", "Normal"},
	{"e4 e5 Nf3 Nc6", 4, "white", "Time forfeit"},
	{"e4", 1, "black", "Time forfeit"}, // the loser never moved: no_moves
	{"e4 e5 Nf3", 3, "black", "Rules infraction"},
	{"d4 d5", 2, "white", "Unterminated"},
}

// genMonth makes parts of a synthetic month: two rows per game, as the parser
// writes them, with some draws.
func genMonth(parts, gamesPerPart int, seed uint64) [][]features.Row {
	rng := rand.New(rand.NewPCG(seed, 1))
	out := make([][]features.Row, parts)
	id := 0
	for p := range out {
		for range gamesPerPart {
			id++
			g := games[rng.IntN(len(games))]
			gid := fmt.Sprintf("g%07d", id)
			white := features.Row{GameID: gid, Color: "white", Termination: g.term, Plies: g.plies, MovesSAN: g.san}
			black := white
			black.Color = "black"
			switch {
			case rng.IntN(10) == 0:
				white.Score, black.Score = 0.5, 0.5
			case g.loser == "white":
				white.Score, black.Score = 0, 1
			default:
				white.Score, black.Score = 1, 0
			}
			out[p] = append(out[p], white, black)
		}
	}
	return out
}

func seedMonth(t *testing.T, fake *fakes3.Server, m string, parts [][]features.Row) {
	t.Helper()
	for i, rows := range parts {
		var buf bytes.Buffer
		if err := parquet.Write(&buf, rows); err != nil {
			t.Fatal(err)
		}
		fake.Seed(fmt.Sprintf("parquet/month=%s/part-%05d.parquet", m, i), buf.Bytes())
	}
	fake.Seed("parquet/month="+m+"/_parse_stats.json", []byte("{}"))
	fake.Seed("parquet/month="+m+"/_SUCCESS", nil)
}

func store(t *testing.T, fake *fakes3.Server, prefix string) *s3sink.S3 {
	t.Helper()
	st, err := s3sink.New(context.Background(), "s3://"+fake.Bucket+"/"+prefix, s3sink.Options{Region: "us-east-2", Endpoint: fake.URL})
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// fakeLambda runs Handlers in-process, one per concurrent invocation, as
// Lambda runs one container per concurrent invocation: a new container is a
// cold start. Billing is fixed per op so GB-s are predictable.
type fakeLambda struct {
	t          *testing.T
	parts      Getter
	engine     string
	selectMs   int64
	perLossMs  int64
	unreserved int
	// hook, if set, runs before each invocation; an error is returned as the
	// invocation's error.
	hook func(ctx context.Context, req Request, call int) error

	mu       sync.Mutex
	idle     []*Handler
	all      []*Handler
	calls    int
	ops      map[Op]int
	inFlight atomic.Int32
	maxIn    atomic.Int32
}

func newFakeLambda(t *testing.T, parts Getter) *fakeLambda {
	f := &fakeLambda{t: t, parts: parts, engine: ucitest.Engine(t, flat), selectMs: 1000, perLossMs: 2000, unreserved: 10, ops: map[Op]int{}}
	t.Cleanup(func() {
		for _, h := range f.all {
			h.Close()
		}
	})
	return f
}

func (f *fakeLambda) UnreservedConcurrency(context.Context) (int, error) { return f.unreserved, nil }

func (f *fakeLambda) Invoke(ctx context.Context, payload []byte) (InvokeResult, error) {
	var req Request
	if err := json.Unmarshal(payload, &req); err != nil {
		return InvokeResult{}, err
	}
	f.mu.Lock()
	f.calls++
	call := f.calls
	f.ops[req.Op]++
	cold := len(f.idle) == 0
	var h *Handler
	if cold {
		h = &Handler{Parts: f.parts, EnginePath: f.engine}
		f.all = append(f.all, h)
	} else {
		h, f.idle = f.idle[len(f.idle)-1], f.idle[:len(f.idle)-1]
	}
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.idle = append(f.idle, h)
		f.mu.Unlock()
	}()
	n := f.inFlight.Add(1)
	defer f.inFlight.Add(-1)
	for {
		m := f.maxIn.Load()
		if n <= m || f.maxIn.CompareAndSwap(m, n) {
			break
		}
	}
	if f.hook != nil {
		if err := f.hook(ctx, req, call); err != nil {
			return InvokeResult{}, err
		}
	}

	billed := f.selectMs
	if req.Op == OpLabel {
		billed = f.perLossMs * int64(len(req.Losses))
	}
	report := fmt.Sprintf("REPORT RequestId: r%d\tDuration: %d.00 ms\tBilled Duration: %d ms\tMemory Size: 1769 MB\tMax Memory Used: 100 MB\t", call, billed, billed)
	if cold {
		report += "Init Duration: 500.00 ms\t"
	}
	res, err := h.Handle(ctx, req)
	if err != nil {
		body, _ := json.Marshal(map[string]string{"errorMessage": err.Error(), "errorType": "errorString"})
		return InvokeResult{Payload: body, FunctionError: "Unhandled", LogTail: report + "\n"}, nil
	}
	body, err := json.Marshal(res)
	if err != nil {
		return InvokeResult{}, err
	}
	if len(body) > MaxPayloadBytes {
		f.t.Errorf("response of %d bytes", len(body))
	}
	return InvokeResult{Payload: body, LogTail: "START RequestId: x\nEND RequestId: x\n" + report + "\n"}, nil
}

func (f *fakeLambda) count(op Op) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ops[op]
}

type env struct {
	fake   *fakes3.Server
	lambda *fakeLambda
}

func newEnv(t *testing.T, parts [][]features.Row) env {
	fake := fakes3.New(t, bucket)
	fake.PageSize = 7 // exercise list paging
	if parts != nil {
		seedMonth(t, fake, month, parts)
	}
	return env{fake: fake, lambda: newFakeLambda(t, store(t, fake, "parquet"))}
}

func (e env) opts(t *testing.T, mode Mode, conc int) Options {
	return Options{
		Mode: mode, Month: month, Concurrency: conc, Invoker: e.lambda,
		Engine: store(t, e.fake, "engine/month="+month),
		Parts:  store(t, e.fake, "parquet/month="+month),
		Labels: store(t, e.fake, "engine/month="+month+"/labels"),
		CapGBs: 1e12, Backoff: func(int) time.Duration { return time.Millisecond },
		TempDir: t.TempDir(),
	}
}

// bruteForce is the sample rule written the slow way: every eligible loss,
// sorted by (key, game_id, color), the first n.
func bruteForce(parts [][]features.Row, n int, probe bool) []string {
	type k struct {
		key      uint64
		id, side string
	}
	var all []k
	for _, rows := range parts {
		for _, r := range rows {
			if r.Score == 0 && r.Termination != "Rules infraction" && r.Termination != "Unterminated" {
				all = append(all, k{Key(r.GameID, r.Color, probe), r.GameID, r.Color})
			}
		}
	}
	slices.SortFunc(all, func(a, b k) int {
		return cmp.Or(cmp.Compare(a.key, b.key), cmp.Compare(a.id, b.id), cmp.Compare(a.side, b.side))
	})
	out := make([]string, n)
	for i := range n {
		out[i] = all[i].id + ":" + all[i].side
	}
	return out
}

func lossIDs(losses []Loss) []string {
	out := make([]string, len(losses))
	for i, l := range losses {
		out[i] = l.GameID + ":" + l.Color
	}
	return out
}

func TestSelectMatchesBruteForceAndProbeIsDisjoint(t *testing.T) {
	parts := genMonth(4, 400, 7)
	e := newEnv(t, parts)
	old := rowsBudget
	rowsBudget = 2_000 // several pages per part
	t.Cleanup(func() { rowsBudget = old })

	for _, tt := range []struct {
		mode Mode
		size int
	}{{ModeSample, 300}, {ModeProbe, ProbeSize}} {
		d := &dispatcher{opts: e.opts(t, tt.mode, 3), ledger: &ledger{cap: 1e12}}
		if err := validate(&d.opts); err != nil {
			t.Fatal(err)
		}
		sel, err := d.selectLosses(context.Background(), tt.size)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := lossIDs(sel.Losses), bruteForce(parts, tt.size, tt.mode == ModeProbe); !slices.Equal(got, want) {
			t.Errorf("%s: selection differs from the brute-force sort", tt.mode)
		}
	}
	sample := bruteForce(parts, 300, false)
	for _, p := range bruteForce(parts, ProbeSize, true) {
		if slices.Contains(sample, p) {
			t.Fatalf("probe loss %s is also in the sample", p)
		}
	}
}

func TestProbeThenSampleEndToEnd(t *testing.T) {
	parts := genMonth(3, 1000, 11)
	e := newEnv(t, parts)
	// 69.5 s per loss: g is about 120 GB-s, so N is about 1,000.
	e.lambda.perLossMs = 69_500

	probe, err := Run(context.Background(), e.opts(t, ModeProbe, 4))
	if err != nil {
		t.Fatal(err)
	}
	if probe.Selected != ProbeSize || probe.Labelled+probe.SkippedTotal() != ProbeSize {
		t.Fatalf("probe selected %d, labelled %d, skipped %d", probe.Selected, probe.Labelled, probe.SkippedTotal())
	}
	in := probe.Sample
	if in == nil || in.N != SampleSize(in.SelectGBs, in.PerLossGBs) || in.N <= 0 || in.N%100 != 0 {
		t.Fatalf("probe sample size %+v", in)
	}
	if in.ShardSize != ShardSize(in.P99Seconds) || in.P99Seconds != 69.5 {
		t.Errorf("shard size %d from p99 %v", in.ShardSize, in.P99Seconds)
	}
	// Timing only: no label leaves the function in a probe.
	for _, k := range e.fake.Keys() {
		if strings.Contains(k, "/probe/shards/") {
			body, _ := e.fake.Object(k)
			if bytes.Contains(body, []byte(`"blunder"`)) || bytes.Contains(body, []byte(`"label"`)) {
				t.Fatalf("%s carries labels", k)
			}
		}
		if strings.Contains(k, "/labels/") {
			t.Fatalf("probe wrote %s", k)
		}
	}

	sample, err := Run(context.Background(), e.opts(t, ModeSample, 8))
	if err != nil {
		t.Fatal(err)
	}
	if sample.Selected != in.N || sample.ShardSize != in.ShardSize {
		t.Errorf("sample selected %d with k %d, want %d and %d", sample.Selected, sample.ShardSize, in.N, in.ShardSize)
	}
	if sample.Labelled+sample.SkippedTotal() != in.N || sample.Skipped[labels.SkipNoMoves] == 0 {
		t.Errorf("labelled %d skipped %v", sample.Labelled, sample.Skipped)
	}
	if sample.Excluded[labels.SkipRulesInfraction] == 0 || sample.Excluded[labels.SkipUnterminated] == 0 {
		t.Errorf("excluded %v", sample.Excluded)
	}
	if sample.ColdStarts > 8 {
		t.Errorf("cold starts %d", sample.ColdStarts)
	}
	got := readLabelsParquet(t, e.fake)
	want := bruteForce(parts, in.N, false)
	var labelled []string
	for _, r := range got {
		labelled = append(labelled, r.GameID+":"+r.Color)
	}
	j := 0
	for _, id := range want { // the labels are the sample, in sample order, minus skips
		if j < len(labelled) && labelled[j] == id {
			j++
		}
	}
	if j != len(labelled) || len(labelled) != sample.Labelled {
		t.Errorf("labels Parquet is not the sample in sample order (%d of %d matched)", j, len(labelled))
	}
	if _, ok := e.fake.Object("engine/month=" + month + "/sample/" + StatsFile); !ok {
		t.Error("no sample stats")
	}
	// The month's total includes the probe.
	if sample.MonthGBs < probe.TotalGBs()+sample.TotalGBs()-1e-6 {
		t.Errorf("month total %v below probe %v + sample %v", sample.MonthGBs, probe.TotalGBs(), sample.TotalGBs())
	}
}

func readLabelsParquet(t *testing.T, fake *fakes3.Server) []labels.Row {
	t.Helper()
	body, ok := fake.Object("engine/month=" + month + "/labels/part-00000.parquet")
	if !ok {
		t.Fatal("no labels part")
	}
	rows, err := parquet.Read[labels.Row](bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// seedProbe writes probe stats whose rule gives n losses with shard size k.
func seedProbe(t *testing.T, fake *fakes3.Server, s, g, p99 float64) {
	t.Helper()
	st := Stats{Mode: ModeProbe, Sample: &SampleInputs{SelectGBs: s, PerLossGBs: g, P99Seconds: p99}}
	b, _ := json.Marshal(st)
	fake.Seed("engine/month="+month+"/probe/"+StatsFile, b)
}

func TestSampleIdenticalAcrossConcurrencyAndResume(t *testing.T) {
	parts := genMonth(3, 500, 5)
	// g = 120,000 / 400 GB-s: N = 400; p99 90 s: k = 5.
	g := (SampleBudgetGBs - 0) / SampleMargin / 400

	run := func(conc int, setup func(e env)) ([]byte, Stats, env) {
		e := newEnv(t, parts)
		seedProbe(t, e.fake, 0, g, 90)
		if setup != nil {
			setup(e)
		}
		st, err := Run(context.Background(), e.opts(t, ModeSample, conc))
		if err != nil {
			t.Fatal(err)
		}
		body, _ := e.fake.Object("engine/month=" + month + "/labels/part-00000.parquet")
		return body, st, e
	}
	one, st1, _ := run(1, nil)
	eight, st8, _ := run(8, nil)
	if st1.Selected != 400 || st1.ShardSize != 5 || st1.Shards != 80 {
		t.Fatalf("selected %d k %d shards %d", st1.Selected, st1.ShardSize, st1.Shards)
	}
	if !bytes.Equal(one, eight) || st1.LabelsSHA256 != st8.LabelsSHA256 {
		t.Error("labels differ between concurrency 1 and 8")
	}

	// Interrupted: label invocations fail after 30; the rerun resumes.
	e := newEnv(t, parts)
	seedProbe(t, e.fake, 0, g, 90)
	var labelCalls atomic.Int32
	e.lambda.hook = func(_ context.Context, req Request, _ int) error {
		if req.Op == OpLabel && labelCalls.Add(1) > 30 {
			return errors.New("network down")
		}
		return nil
	}
	if _, err := Run(context.Background(), e.opts(t, ModeSample, 4)); err == nil {
		t.Fatal("the interrupted run passed")
	}
	selects := e.lambda.count(OpRanks) + e.lambda.count(OpRows)
	e.lambda.hook = nil
	st, err := Run(context.Background(), e.opts(t, ModeSample, 4))
	if err != nil {
		t.Fatal(err)
	}
	if st.ShardsResumed < 20 || st.ShardsResumed > 30 {
		t.Errorf("resumed %d shards, want the ~30 finished before the failure", st.ShardsResumed)
	}
	if e.lambda.count(OpRanks)+e.lambda.count(OpRows) != selects {
		t.Error("the rerun selected again instead of reading select.json")
	}
	body, _ := e.fake.Object("engine/month=" + month + "/labels/part-00000.parquet")
	if !bytes.Equal(body, one) {
		t.Error("resumed labels differ from an uninterrupted run")
	}
	if st.Labelled != st1.Labelled || st.LabelInvocations != st1.LabelInvocations {
		t.Errorf("resumed stats labelled %d invocations %d, want %d and %d", st.Labelled, st.LabelInvocations, st1.Labelled, st1.LabelInvocations)
	}
}

func TestSampleRefusesWithoutProbeOrWithZeroN(t *testing.T) {
	e := newEnv(t, genMonth(1, 300, 1))
	if _, err := Run(context.Background(), e.opts(t, ModeSample, 2)); err == nil || !strings.Contains(err.Error(), "probe") {
		t.Errorf("no probe stats: err = %v", err)
	}
	seedProbe(t, e.fake, 150_000, 1, 3)
	if _, err := Run(context.Background(), e.opts(t, ModeSample, 2)); err == nil || !strings.Contains(err.Error(), "N = 0") {
		t.Errorf("S at the budget: err = %v", err)
	}
	// N larger than the month allows next to the probe.
	seedProbe(t, e.fake, 0, SampleBudgetGBs/SampleMargin/100, 3)
	if _, err := Run(context.Background(), e.opts(t, ModeSample, 2)); err == nil || !strings.Contains(err.Error(), "overlap the probe") {
		t.Errorf("too few losses: err = %v", err)
	}
	if e.lambda.count(OpLabel) != 0 {
		t.Error("a refused sample labelled losses")
	}
}

// holdoutOpts is the holdout sample over parts seeded under the holdout month (D77).
func (e env) holdoutOpts(t *testing.T) Options {
	opts := e.opts(t, ModeSample, 4)
	opts.Month, opts.Holdout = HoldoutMonth, true
	opts.Engine = store(t, e.fake, "engine/month="+HoldoutMonth)
	opts.Parts = store(t, e.fake, "parquet/month="+HoldoutMonth)
	opts.Labels = store(t, e.fake, "engine/month="+HoldoutMonth+"/labels")
	opts.Discovery = store(t, e.fake, "engine/month="+DiscoveryMonth)
	return opts
}

func TestHoldoutFlagValidation(t *testing.T) {
	tests := []struct {
		name  string
		mode  Mode
		month string
		flag  bool
		want  string // "" means accepted
	}{
		{"sample of the holdout month", ModeSample, HoldoutMonth, true, ""},
		{"holdout month without the flag", ModeSample, HoldoutMonth, false, "is the holdout month"},
		{"probe of the holdout month", ModeProbe, HoldoutMonth, true, "mode sample and month 2026-11 only"},
		{"check with the flag", ModeCheck, HoldoutMonth, true, "mode sample and month 2026-11 only"},
		{"flag on the discovery month", ModeSample, DiscoveryMonth, true, "mode sample and month 2026-11 only"},
		{"flag on another month", ModeSample, "2026-12", true, "mode sample and month 2026-11 only"},
	}
	e := newEnv(t, nil)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := e.holdoutOpts(t)
			opts.Mode, opts.Month, opts.Holdout = tt.mode, tt.month, tt.flag
			err := validate(&opts)
			if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
				t.Errorf("err = %v, want %q", err, tt.want)
			}
		})
	}
	opts := e.holdoutOpts(t)
	opts.Discovery = nil
	if err := validate(&opts); err == nil || !strings.Contains(err.Error(), "discovery month's engine store") {
		t.Errorf("no discovery store: err = %v", err)
	}
}

// The holdout sample takes N and K from the 2026-10 probe, never from a probe
// of its own month, and records where they came from (D77).
func TestHoldoutSampleUsesTheDiscoveryProbe(t *testing.T) {
	parts := genMonth(3, 500, 21)
	e := newEnv(t, nil)
	seedMonth(t, e.fake, HoldoutMonth, parts)

	// A probe under the holdout month (N = 100) must not be read.
	decoy, _ := json.Marshal(Stats{Sample: &SampleInputs{PerLossGBs: SampleBudgetGBs / SampleMargin / 100, P99Seconds: 3}})
	e.fake.Seed("engine/month="+HoldoutMonth+"/probe/"+StatsFile, decoy)
	if _, err := Run(context.Background(), e.holdoutOpts(t)); err == nil || !strings.Contains(err.Error(), "probe") {
		t.Fatalf("no 2026-10 probe stats: err = %v", err)
	}

	g := SampleBudgetGBs / SampleMargin / 400 // N = 400; p99 90 s: k = 5
	probe, _ := json.Marshal(Stats{Mode: ModeProbe, Sample: &SampleInputs{PerLossGBs: g, P99Seconds: 90, FromProbeRun: "abc"}})
	e.fake.Seed("engine/month="+DiscoveryMonth+"/probe/"+StatsFile, probe)
	st, err := Run(context.Background(), e.holdoutOpts(t))
	if err != nil {
		t.Fatal(err)
	}
	if st.Month != HoldoutMonth || st.Selected != 400 || st.ShardSize != 5 {
		t.Errorf("month %s selected %d k %d, want %s, 400 and 5", st.Month, st.Selected, st.ShardSize, HoldoutMonth)
	}
	body, ok := e.fake.Object("engine/month=" + HoldoutMonth + "/sample/" + StatsFile)
	if !ok {
		t.Fatal("no sample stats under the holdout month")
	}
	var saved Stats
	if err := json.Unmarshal(body, &saved); err != nil {
		t.Fatal(err)
	}
	if in := saved.Sample; in == nil || in.NSourceMonth != "2026-10" || in.N != 400 || in.PerLossGBs != g || in.FromProbeRun != "abc" {
		t.Errorf("recorded sample inputs %+v", saved.Sample)
	}
	for _, k := range e.fake.Keys() {
		if strings.HasPrefix(k, "engine/month="+DiscoveryMonth+"/") && !strings.HasSuffix(k, "/probe/"+StatsFile) {
			t.Errorf("the holdout run wrote %s", k)
		}
	}
}

func TestThrottleRetriesOneShardAtATime(t *testing.T) {
	e := newEnv(t, genMonth(1, 500, 3))
	var throttled sync.Map // payload -> times throttled
	e.lambda.hook = func(_ context.Context, req Request, _ int) error {
		if req.Op != OpLabel {
			return nil
		}
		key := req.Losses[0].GameID + req.Losses[0].Color
		n, _ := throttled.LoadOrStore(key, new(atomic.Int32))
		if n.(*atomic.Int32).Add(1) <= 2 {
			return fmt.Errorf("%w: TooManyRequestsException", ErrThrottled)
		}
		return nil
	}
	var inBackoff, maxBackoff atomic.Int32
	opts := e.opts(t, ModeProbe, 6)
	opts.Backoff = func(int) time.Duration {
		n := inBackoff.Add(1)
		defer inBackoff.Add(-1)
		for {
			m := maxBackoff.Load()
			if n <= m || maxBackoff.CompareAndSwap(m, n) {
				break
			}
		}
		time.Sleep(200 * time.Microsecond)
		return time.Microsecond
	}
	st, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if st.Labelled+st.SkippedTotal() != ProbeSize {
		t.Errorf("labelled %d skipped %d", st.Labelled, st.SkippedTotal())
	}
	if got := e.lambda.count(OpLabel); got != 3*ProbeSize {
		t.Errorf("%d label calls, want 3 per shard (2 throttled)", got)
	}
	if maxBackoff.Load() != 1 {
		t.Errorf("%d throttled shards backed off at once, want 1", maxBackoff.Load())
	}
}

func TestCircuitBreakerStopsBeforeTheCap(t *testing.T) {
	e := newEnv(t, nil)
	e.lambda.perLossMs = 1000
	opts := checkOpts(t, e, 1)
	per := 1.0 * MemoryMB / 1024 // GB-s per 1-loss shard
	opts.CapGBs = MaxInvocationGBs + 3*per + 0.01
	_, err := Run(context.Background(), opts)
	if !errors.Is(err, ErrBudget) {
		t.Fatalf("err = %v, want ErrBudget", err)
	}
	if got := e.lambda.count(OpLabel); got != 4 {
		t.Errorf("%d invocations before the breaker, want 4", got)
	}
	shards := 0
	for _, k := range e.fake.Keys() {
		if strings.Contains(k, "/check/shards/") {
			shards++
		}
	}
	if shards != 4 {
		t.Errorf("%d shard objects kept, want 4", shards)
	}
}

func TestCancellationStopsAllWorkers(t *testing.T) {
	e := newEnv(t, genMonth(1, 500, 9))
	ctx, cancel := context.WithCancel(context.Background())
	var started atomic.Int32
	e.lambda.hook = func(ctx context.Context, req Request, _ int) error {
		if req.Op != OpLabel {
			return nil
		}
		if started.Add(1) == 4 {
			cancel()
		}
		<-ctx.Done()
		return ctx.Err()
	}
	done := make(chan error)
	go func() {
		_, err := Run(ctx, e.opts(t, ModeProbe, 4))
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, want context.Canceled", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
	if n := e.lambda.inFlight.Load(); n != 0 {
		t.Errorf("%d invocations still running after Run returned", n)
	}
	if got := e.lambda.count(OpLabel); got > 4 {
		t.Errorf("%d label invocations started, want at most the 4 in flight", got)
	}
}

func TestRunRefusals(t *testing.T) {
	e := newEnv(t, genMonth(1, 20, 2))
	e.lambda.unreserved = 9
	if _, err := Run(context.Background(), e.opts(t, ModeProbe, 8)); err == nil || !strings.Contains(err.Error(), "unreserved concurrency is 9") {
		t.Errorf("low concurrency: err = %v", err)
	}
	opts := e.opts(t, ModeProbe, 1)
	opts.Month = HoldoutMonth
	if _, err := Run(context.Background(), opts); err == nil || !strings.Contains(err.Error(), "holdout") {
		t.Errorf("holdout: err = %v", err)
	}
	e2 := newEnv(t, nil)
	e2.fake.Seed("parquet/month="+month+"/part-00000.parquet", []byte("x"))
	if _, err := Run(context.Background(), e2.opts(t, ModeProbe, 1)); err == nil || !strings.Contains(err.Error(), "_SUCCESS") {
		t.Errorf("no _SUCCESS: err = %v", err)
	}
	if e.lambda.calls+e2.lambda.calls != 0 {
		t.Error("a refused run invoked the function")
	}
}

// labelsDir labels the fixture month with the fake engine through labels.Dir,
// the local path S4a built: the reference the Lambda handler must equal.
func labelsDir(t *testing.T) []labels.Row {
	t.Helper()
	out := t.TempDir()
	if _, err := labels.Dir(context.Background(), fixtures, out, labels.Options{EnginePath: ucitest.Engine(t, flat), Workers: 2}); err != nil {
		t.Fatal(err)
	}
	rows, err := parquet.ReadFile[labels.Row](filepath.Join(out, "part-00000.parquet"))
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func readFixtures(t *testing.T) []features.Row {
	t.Helper()
	rows, err := parquet.ReadFile[features.Row](filepath.Join(fixtures, "part-00000.parquet"))
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func checkOpts(t *testing.T, e env, conc int) Options {
	golden, err := json.MarshalIndent(labelsDir(t), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	opts := e.opts(t, ModeCheck, conc)
	opts.Parts, opts.Labels = nil, nil
	opts.Fixtures, opts.Golden = readFixtures(t), append(golden, '\n')
	return opts
}

func TestHandlerLabelsLikeLabelOne(t *testing.T) {
	want := labelsDir(t)
	h := &Handler{EnginePath: ucitest.Engine(t, flat)}
	defer h.Close()
	sel := checkSelection(Options{Fixtures: readFixtures(t)})
	res, err := h.Handle(context.Background(), Request{Op: OpLabel, Losses: sel.Losses})
	if err != nil {
		t.Fatal(err)
	}
	var got []labels.Row
	for _, o := range res.Outcomes {
		if o.Label != nil {
			got = append(got, *o.Label)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("handler labels differ from labels.Dir:\n got %+v\nwant %+v", got, want)
	}
	// The engine is reused across invocations: a second request on the same
	// handler gives the same labels.
	res2, err := h.Handle(context.Background(), Request{Op: OpLabel, Losses: sel.Losses})
	if err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(res.Outcomes)
	b, _ := json.Marshal(res2.Outcomes)
	if !bytes.Equal(dropSeconds(a), dropSeconds(b)) {
		t.Error("a warm handler labelled differently")
	}
}

func dropSeconds(b []byte) []byte {
	var outs []Outcome
	_ = json.Unmarshal(b, &outs)
	for i := range outs {
		outs[i].Seconds = 0
	}
	out, _ := json.Marshal(outs)
	return out
}

func TestCheckModeGolden(t *testing.T) {
	e := newEnv(t, nil)
	opts := checkOpts(t, e, 3)
	st, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if st.Golden != "match" || st.Labelled == 0 {
		t.Errorf("golden %s labelled %d", st.Golden, st.Labelled)
	}
	opts.Golden = []byte("[]\n")
	st, err = Run(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if st.Golden != "MISMATCH" {
		t.Errorf("golden %s, want MISMATCH", st.Golden)
	}
}

func TestHandlerRefusesBadRequests(t *testing.T) {
	h := &Handler{}
	for _, req := range []Request{
		{Op: "nope"},
		{Op: OpRanks, Part: "../secrets", Limit: 1},
		{Op: OpRanks, Part: "month=2026-10/part-00000.parquet", Limit: MaxRanks + 1},
		{Op: OpLabel},
	} {
		if _, err := h.Handle(context.Background(), req); err == nil {
			t.Errorf("%+v was accepted", req)
		}
	}
}

// The handler's column projections read a part as the parser writes it.
func TestHandlerReadsParserParts(t *testing.T) {
	fake := fakes3.New(t, bucket)
	body, err := os.ReadFile(filepath.Join(fixtures, "part-00000.parquet"))
	if err != nil {
		t.Fatal(err)
	}
	fake.Seed("parquet/month="+month+"/part-00000.parquet", body)
	h := &Handler{Parts: store(t, fake, "parquet")}
	rows := readFixtures(t)
	sel := checkSelection(Options{Fixtures: rows})

	res, err := h.Handle(context.Background(), Request{Op: OpRanks, Part: "month=" + month + "/part-00000.parquet", Limit: MaxRanks})
	if err != nil {
		t.Fatal(err)
	}
	if res.Counts.Rows != len(rows) || res.Counts.Eligible != len(sel.Losses) || len(res.Keys) != len(sel.Losses) {
		t.Fatalf("counts %+v, keys %d; want %d rows and %d eligible", *res.Counts, len(res.Keys), len(rows), len(sel.Losses))
	}
	res, err = h.Handle(context.Background(), Request{Op: OpRows, Part: "month=" + month + "/part-00000.parquet", Max: ^uint64(0)})
	if err != nil {
		t.Fatal(err)
	}
	want := slices.Clone(sel.Losses)
	slices.SortFunc(want, func(a, b Loss) int { return compareCursor(a.cursor(), b.cursor()) })
	if !slices.Equal(res.Losses, want) || res.More {
		t.Errorf("rows from the parser's part differ from the fixture losses")
	}
}

// When the breaker trips with invocations in flight, they finish and their
// shards are kept: on Lambda an aborted call would still run and bill.
func TestBreakerKeepsShardsInFlight(t *testing.T) {
	e := newEnv(t, nil)
	e.lambda.perLossMs = 1000
	e.lambda.hook = func(ctx context.Context, req Request, call int) error {
		if req.Op != OpLabel {
			return nil
		}
		wait := 20 * time.Millisecond
		if call > 1 {
			wait = 150 * time.Millisecond // still running when the first one trips the breaker
		}
		select {
		case <-time.After(wait):
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	opts := checkOpts(t, e, 3)
	per := 1.0 * MemoryMB / 1024
	opts.CapGBs = 3*MaxInvocationGBs + 0.5*per
	if _, err := Run(context.Background(), opts); !errors.Is(err, ErrBudget) {
		t.Fatalf("err = %v, want ErrBudget", err)
	}
	shards := 0
	for _, k := range e.fake.Keys() {
		if strings.Contains(k, "/check/shards/") {
			shards++
		}
	}
	if calls := e.lambda.count(OpLabel); calls != 3 || shards != 3 {
		t.Errorf("%d invocations, %d shards kept; want 3 and 3", calls, shards)
	}
}
