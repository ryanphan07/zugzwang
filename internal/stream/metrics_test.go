package stream

import (
	"bytes"
	"context"
	"math"
	"math/rand/v2"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/ryanphan07/zugzwang/internal/store/storetest"
)

// Quantiles come from logarithmic buckets: never below the exact value, and at
// most one bucket (2%) above it.
func TestMetricsQuantiles(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	m := NewMetrics()
	lags := make([]time.Duration, 10000)
	var records []*kgo.Record
	for i := range lags {
		lags[i] = time.Duration(1+r.ExpFloat64()*40) * time.Millisecond
		records = append(records, &kgo.Record{Timestamp: at.Add(-lags[i])})
	}
	m.committed(records, at)
	m.committed(nil, at.Add(time.Hour)) // a batch with nothing new changes nothing
	slices.Sort(lags)

	got := m.Report(Counts{Scored: 3})
	if got.Events != 10000 || got.Counts.Scored != 3 {
		t.Fatalf("%+v", got)
	}
	for q, v := range map[float64]float64{0.50: got.LagSeconds.P50, 0.95: got.LagSeconds.P95, 0.99: got.LagSeconds.P99} {
		exact := lags[int(math.Ceil(q*10000))-1].Seconds()
		if v < exact-1e-9 || v > exact*histGrowth+1e-9 {
			t.Errorf("p%g = %g, exact %g", q*100, v, exact)
		}
	}
	longest := lags[len(lags)-1].Seconds()
	if got.LagSeconds.Max != longest {
		t.Errorf("max %g, want %g", got.LagSeconds.Max, longest)
	}
	// The span runs from the first event produced to the last commit.
	if math.Abs(got.SpanSeconds-longest) > 1e-9 || math.Abs(got.EventsPerSecond-10000/longest) > 1e-6 {
		t.Errorf("span %g s, %g events/s", got.SpanSeconds, got.EventsPerSecond)
	}
}

func TestMetricsEmptyAndExtremes(t *testing.T) {
	m := NewMetrics()
	if r := m.Report(Counts{}); r.Events != 0 || r.EventsPerSecond != 0 || r.LagSeconds != (Quantiles{}) {
		t.Errorf("empty: %+v", r)
	}
	at := time.Now()
	// A producer's clock ahead of this one is no lag; a day is past the last bucket.
	m.committed([]*kgo.Record{{Timestamp: at.Add(time.Second)}}, at)
	if r := m.Report(Counts{}); r.LagSeconds.Max != 0 || r.LagSeconds.P99 != 0 {
		t.Errorf("from the future: %+v", r.LagSeconds)
	}
	m.committed([]*kgo.Record{{Timestamp: at.Add(-24 * time.Hour)}}, at)
	if r := m.Report(Counts{}); r.LagSeconds.Max != (24*time.Hour).Seconds() || r.LagSeconds.P99 > r.LagSeconds.Max {
		t.Errorf("a day late: %+v", r.LagSeconds)
	}
}

// A record stamped by Publish is measured by the monotonic clock, whatever the
// wall clock says about it.
func TestMetricsStampedLag(t *testing.T) {
	at := time.Now()
	r := &kgo.Record{Timestamp: at.Add(-time.Hour)} // as if the wall clock had been set
	stamp(r)
	time.Sleep(20 * time.Millisecond)
	m := NewMetrics()
	m.committed([]*kgo.Record{r}, time.Now())
	if got := m.Report(Counts{}).LagSeconds.Max; got < 0.020 || got > 10 {
		t.Errorf("lag %g s", got)
	}
}

func TestMetricsPrometheus(t *testing.T) {
	m := NewMetrics()
	at := time.Now()
	m.committed([]*kgo.Record{{Timestamp: at.Add(-time.Second)}, {Timestamp: at.Add(-3 * time.Second)}}, at)
	m.sample(at, 40)
	m.sample(at.Add(time.Second), 7)
	var out bytes.Buffer
	if err := m.WritePrometheus(&out, Counts{Scored: 1, Rejected: 2, Gone: 5}); err != nil {
		t.Fatal(err)
	}
	sample := regexp.MustCompile(`^[a-z_]+(\{[a-z]+="[^"]*"\})? -?[0-9.e+-]+$`)
	for _, line := range strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n") {
		if !strings.HasPrefix(line, "# HELP ") && !strings.HasPrefix(line, "# TYPE ") && !sample.MatchString(line) {
			t.Errorf("not a sample line: %q", line)
		}
	}
	for _, want := range []string{
		"zugzwang_tracker_events_total 2\n",
		`zugzwang_tracker_lag_seconds{quantile="0.99"} 3` + "\n",
		"zugzwang_tracker_lag_seconds_sum 4\n",
		"zugzwang_tracker_lag_seconds_count 2\n",
		"zugzwang_tracker_lag_max_seconds 3\n",
		"zugzwang_tracker_consumer_lag_messages 7\n",
		"zugzwang_tracker_consumer_lag_max_messages 40\n",
		`zugzwang_tracker_outcomes_total{outcome="scored"} 1` + "\n",
		`zugzwang_tracker_outcomes_total{outcome="rejected"} 2` + "\n",
		"zugzwang_tracker_departed_total 5\n",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in:\n%s", want, &out)
		}
	}
}

// A tracker that runs for months keeps no series, only the latest and largest.
func TestMetricsKeepSeries(t *testing.T) {
	for _, keep := range []bool{false, true} {
		m := NewMetrics()
		if keep {
			m.KeepSeries()
		}
		const n = 100_000
		for i := range n {
			m.sample(m.started.Add(time.Duration(i)*time.Second), int64(n-i))
		}
		want := 0
		if keep {
			want = n
		}
		r := m.Report(Counts{})
		if len(r.ConsumerLag) != want || len(m.series) != want || r.ConsumerLagMax != n {
			t.Errorf("keep %t: %d samples in the report, %d held, max %d", keep, len(r.ConsumerLag), len(m.series), r.ConsumerLagMax)
		}
		if keep && (r.ConsumerLag[0] != BacklogSample{0, n} || r.ConsumerLag[n-1] != BacklogSample{n - 1, 1}) {
			t.Errorf("first %+v, last %+v", r.ConsumerLag[0], r.ConsumerLag[n-1])
		}
		if got := gauge(t, m, "consumer_lag_messages"); got != 1 {
			t.Errorf("keep %t: latest %g, want 1", keep, got)
		}
	}
}

// gauge reads one of the tracker's metrics from the page.
func gauge(t *testing.T, m *Metrics, name string) float64 {
	t.Helper()
	var out bytes.Buffer
	if err := m.WritePrometheus(&out, Counts{}); err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(out.String(), "\nzugzwang_tracker_"+name+" ")
	value, _, _ := strings.Cut(rest, "\n")
	v, err := strconv.ParseFloat(value, 64)
	if !ok || err != nil {
		t.Fatalf("no %s in:\n%s", name, &out)
	}
	return v
}

// The age counts from the start until a sample succeeds, then from that sample.
// The times are moved back, so nothing sleeps.
func TestMetricsLagAge(t *testing.T) {
	const age = "consumer_lag_age_seconds"
	m := NewMetrics()
	m.started = m.started.Add(-time.Hour)
	if got := gauge(t, m, age); got < 3600 || got > 3660 {
		t.Errorf("no sample yet: %g s, want about an hour", got)
	}
	m.sample(time.Now(), 0)
	if got := gauge(t, m, age); got < 0 || got > 60 {
		t.Errorf("just sampled: %g s", got)
	}
	m.sampledAt = m.sampledAt.Add(-2 * time.Minute) // every sample since has failed
	if got := gauge(t, m, age); got < 120 || got > 180 {
		t.Errorf("two minutes without a sample: %g s", got)
	}
	m.sample(time.Now(), 0)
	if got := gauge(t, m, age); got > 60 {
		t.Errorf("sampled again: %g s", got)
	}
}

// With the database gone, the lag on the page stays at its last value and the
// age says how old that value is.
func TestMetricsDatabaseClosed(t *testing.T) {
	db, _ := storetest.New(t)
	db.Close()
	m := NewMetrics()
	m.sample(time.Now(), 0)
	m.sampledAt = m.sampledAt.Add(-time.Minute)
	before := gauge(t, m, "consumer_lag_age_seconds")

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	// The stored offsets are read first, so no broker is needed.
	m.SampleBacklog(ctx, []string{"127.0.0.1:1"}, "t", db, 10*time.Millisecond)

	if got := gauge(t, m, "consumer_lag_age_seconds"); got <= before {
		t.Errorf("age %g s after failed samples, %g s before", got, before)
	}
	if got := gauge(t, m, "consumer_lag_messages"); got != 0 {
		t.Errorf("lag %g, want the last sample's 0", got)
	}
}

// Events produced in the warm-up count as events and have no lag figures.
func TestMetricsWarmup(t *testing.T) {
	m := NewMetrics()
	m.SkipWarmup(10 * time.Second)
	start := time.Now()
	record := func(after time.Duration) []*kgo.Record { return []*kgo.Record{{Timestamp: start.Add(after)}} }
	m.committed(record(0), start.Add(30*time.Second)) // 30 s late, in the warm-up
	m.committed(record(9*time.Second), start.Add(29*time.Second))
	if got := m.Report(Counts{}); got.Events != 2 || got.MeasuredEvents != 0 || got.LagSeconds != (Quantiles{}) {
		t.Errorf("after the warm-up's events: %+v", got)
	}
	m.committed(record(10*time.Second), start.Add(11*time.Second))
	got := m.Report(Counts{})
	if got.Events != 3 || got.MeasuredEvents != 1 {
		t.Errorf("events %d, measured %d", got.Events, got.MeasuredEvents)
	}
	if want := (Quantiles{1, 1, 1, 1}); got.LagSeconds != want {
		t.Errorf("lag %+v", got.LagSeconds)
	}
	// The span and the rate cover the whole run.
	if got.SpanSeconds != 30 || got.EventsPerSecond != 0.1 {
		t.Errorf("span %g s, %g events/s", got.SpanSeconds, got.EventsPerSecond)
	}
}
