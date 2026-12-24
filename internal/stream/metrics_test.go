package stream

import (
	"bytes"
	"math"
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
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
	if err := m.WritePrometheus(&out, Counts{Scored: 1, Rejected: 2}); err != nil {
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
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in:\n%s", want, &out)
		}
	}
}
