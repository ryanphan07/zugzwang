package stream

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/ryanphan07/zugzwang/internal/store"
)

// The latency histogram has logarithmic buckets: each upper bound is 2% above
// the one before, from 100 µs to over an hour. A quantile is read as its
// bucket's upper bound, so it is never low and at most 2% high, and the memory
// used does not grow with the number of events.
const (
	histMin     = 100 * time.Microsecond
	histGrowth  = 1.02
	histBuckets = 900
)

var logGrowth = math.Log(histGrowth)

func bucketOf(d time.Duration) int {
	if d <= histMin {
		return 0
	}
	return min(int(math.Ceil(math.Log(float64(d)/float64(histMin))/logGrowth)), histBuckets-1)
}

func bucketBound(i int) time.Duration {
	return time.Duration(float64(histMin) * math.Pow(histGrowth, float64(i)))
}

// Metrics is what one tracker measures about itself. An event is one message,
// counted once, when the transaction that applied it has committed. Its lag runs
// from when it was produced to that commit (see age). Events produced during a
// warm-up are counted as events but left out of every lag figure.
type Metrics struct {
	mu          sync.Mutex
	buckets     [histBuckets]int64
	events      int64
	warmup      time.Duration // from the first event produced; its events have no lag figures
	measured    int64         // events in the lag figures
	lagSum      time.Duration
	lagMax      time.Duration
	first, last time.Time // the earliest event produced and the latest committed

	// The consumer lag. A tracker runs for months, so the latest and the
	// largest sample are fixed fields; only a report needs every sample.
	started    time.Time
	sampledAt  time.Time // the last successful sample; zero before the first
	backlog    int64
	backlogMax int64
	keep       bool
	series     []BacklogSample
}

// NewMetrics returns empty Metrics; give it to a Tracker in Options.
func NewMetrics() *Metrics { return &Metrics{started: time.Now()} }

// SkipWarmup leaves events produced in the first d, counted from the earliest
// one, out of the lag figures. Call it before the first commit.
func (m *Metrics) SkipWarmup(d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.warmup = d
}

// KeepSeries keeps every later consumer lag sample for Report. The series grows
// for as long as the tracker runs, so call it only when a report will be written.
func (m *Metrics) KeepSeries() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.keep = true
}

func (m *Metrics) committed(records []*kgo.Record, at time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range records {
		lag := age(r, at)
		// Counted back from the commit, so that the span between two of this
		// process's time.Now() readings does not move with the wall clock.
		if produced := at.Add(-lag); m.events == 0 || produced.Before(m.first) {
			m.first = produced
		}
		m.events++
		if at.Add(-lag).Sub(m.first) < m.warmup {
			continue
		}
		m.measured++
		m.buckets[bucketOf(lag)]++
		m.lagSum += lag
		m.lagMax = max(m.lagMax, lag)
	}
	if len(records) > 0 && at.After(m.last) {
		m.last = at
	}
}

// quantile is the lag that a share q of the events did not exceed. The caller
// holds mu.
func (m *Metrics) quantile(q float64) time.Duration {
	if m.measured == 0 {
		return 0
	}
	rank := max(int64(math.Ceil(q*float64(m.measured))), 1)
	var seen int64
	for i, n := range m.buckets {
		if seen += n; seen >= rank {
			return min(bucketBound(i), m.lagMax)
		}
	}
	return m.lagMax
}

// BacklogSample is the consumer group's lag at one moment: messages in the topic
// that no committed transaction has applied yet.
type BacklogSample struct {
	Seconds  float64 `json:"t_s"` // since the tracker started
	Messages int64   `json:"messages"`
}

func (m *Metrics) sample(at time.Time, messages int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sampledAt, m.backlog = at, messages
	if m.keep {
		m.series = append(m.series, BacklogSample{at.Sub(m.started).Seconds(), messages})
	}
	m.backlogMax = max(m.backlogMax, messages)
}

// SampleBacklog records the group's lag every interval until ctx ends. Kafka's
// committed offsets are unused, so the lag is the topic's end minus
// stream_offsets, for all partitions, whichever tracker holds them. A failed
// read is a missing sample, not an error; the age of the last one shows it.
func (m *Metrics) SampleBacklog(ctx context.Context, brokers []string, topic string, db *store.Store, every time.Duration) {
	cl, err := kgo.NewClient(kgo.SeedBrokers(brokers...))
	if err != nil {
		slog.Warn("no consumer lag samples", "error", err)
		return
	}
	defer cl.Close()
	adm := kadm.NewClient(cl)
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		n, err := backlog(ctx, adm, topic, db)
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			slog.Warn("consumer lag sample missed", "error", err)
		default:
			m.sample(time.Now(), n)
		}
	}
}

func backlog(ctx context.Context, adm *kadm.Client, topic string, db *store.Store) (int64, error) {
	// The stored offsets first: read after the ends, they could be past them.
	next, err := db.StreamOffsets(ctx, topic)
	if err != nil {
		return 0, err
	}
	ends, err := adm.ListEndOffsets(ctx, topic)
	if err != nil {
		return 0, err
	}
	if err := ends.Error(); err != nil {
		return 0, err
	}
	var n int64
	for id, end := range ends[topic] {
		n += max(end.Offset-next[id], 0)
	}
	return n, nil
}

// Quantiles are end-to-end lag in seconds.
type Quantiles struct {
	P50 float64 `json:"p50"`
	P95 float64 `json:"p95"`
	P99 float64 `json:"p99"`
	Max float64 `json:"max"`
}

// Report is what a tracker writes when it ends. The /metrics page has the same
// numbers.
type Report struct {
	Events int64 `json:"events"`
	// MeasuredEvents are those in LagSeconds: all but the warm-up's.
	MeasuredEvents int64 `json:"measured_events"`
	// EventsPerSecond is Events over SpanSeconds, which runs from the first
	// event's produce time to the last commit; both include any warm-up.
	EventsPerSecond float64         `json:"events_per_second"`
	SpanSeconds     float64         `json:"span_seconds"`
	LagSeconds      Quantiles       `json:"lag_seconds"`
	ConsumerLagMax  int64           `json:"consumer_lag_max"`
	ConsumerLag     []BacklogSample `json:"consumer_lag"`
	Counts          Counts          `json:"counts"`
}

// Report returns the measurements so far, with the tracker's counts.
func (m *Metrics) Report(counts Counts) Report {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.totals(counts)
	r.ConsumerLag = slices.Clone(m.series)
	return r
}

// totals is a Report without the series. The caller holds mu.
func (m *Metrics) totals(counts Counts) Report {
	r := Report{
		Events: m.events, MeasuredEvents: m.measured,
		LagSeconds: Quantiles{
			m.quantile(0.50).Seconds(), m.quantile(0.95).Seconds(), m.quantile(0.99).Seconds(), m.lagMax.Seconds(),
		},
		ConsumerLagMax: m.backlogMax,
		Counts:         counts,
	}
	if span := m.last.Sub(m.first).Seconds(); m.events > 0 && span > 0 {
		r.SpanSeconds, r.EventsPerSecond = span, float64(m.events)/span
	}
	return r
}

// WritePrometheus writes the measurements in Prometheus's text format. It is
// written by hand: a dozen lines of text do not need the client library.
func (m *Metrics) WritePrometheus(w io.Writer, counts Counts) error {
	m.mu.Lock()
	r := m.totals(counts)
	sum := m.lagSum.Seconds()
	current := m.backlog
	// time.Since reads the monotonic clock, so setting the wall clock does not
	// move the age.
	since := m.sampledAt
	if since.IsZero() {
		since = m.started
	}
	age := time.Since(since).Seconds()
	m.mu.Unlock()

	var err error
	line := func(format string, args ...any) {
		if err == nil {
			_, err = fmt.Fprintf(w, format+"\n", args...)
		}
	}
	metric := func(name, kind, help string) {
		line("# HELP %s %s", name, help)
		line("# TYPE %s %s", name, kind)
	}
	value := func(name, kind, help string, v float64) {
		metric(name, kind, help)
		line("%s %g", name, v)
	}

	value("zugzwang_tracker_events_total", "counter", "Messages applied and committed.", float64(r.Events))
	value("zugzwang_tracker_events_per_second", "gauge", "Events over the time from the first one produced to the last committed.", r.EventsPerSecond)
	const lag = "zugzwang_tracker_lag_seconds"
	metric(lag, "summary", "Time from produced to committed in Postgres.")
	line("%s{quantile=\"0.5\"} %g", lag, r.LagSeconds.P50)
	line("%s{quantile=\"0.95\"} %g", lag, r.LagSeconds.P95)
	line("%s{quantile=\"0.99\"} %g", lag, r.LagSeconds.P99)
	line("%s_sum %g", lag, sum)
	line("%s_count %d", lag, r.MeasuredEvents)
	value("zugzwang_tracker_lag_max_seconds", "gauge", "Largest time from produced to committed.", r.LagSeconds.Max)
	value("zugzwang_tracker_consumer_lag_messages", "gauge", "Messages in the topic not yet applied, at the last sample.", float64(current))
	value("zugzwang_tracker_consumer_lag_age_seconds", "gauge", "Seconds since the last successful sample of the consumer lag, or since the start.", age)
	value("zugzwang_tracker_consumer_lag_max_messages", "gauge", "Largest sample of the consumer lag.", float64(r.ConsumerLagMax))

	const outcomes = "zugzwang_tracker_outcomes_total"
	metric(outcomes, "counter", "Games by what became of them; rejected counts messages.")
	for _, o := range []struct {
		name string
		n    int64
	}{
		{"scored", counts.Scored}, {"excluded", counts.Excluded}, {"duplicate", counts.Duplicate},
		{"late", counts.Late}, {"unpaired", counts.Unpaired}, {"rejected", counts.Rejected},
	} {
		line("%s{outcome=%q} %d", outcomes, o.name, o.n)
	}
	// Apart from the outcomes: a player leaving is no fault of a message (D109).
	value("zugzwang_tracker_departed_total", "counter", "Messages from players who deleted their account.", float64(counts.Gone))
	return err
}
