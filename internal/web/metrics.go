package web

import (
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/ryanphan07/zugzwang/internal/follow"
	"github.com/ryanphan07/zugzwang/internal/importer"
	"github.com/ryanphan07/zugzwang/internal/store"
)

// durationBuckets are the upper bounds in seconds of the time-per-page
// histogram. A page answers in milliseconds; only the sign-in callback, which
// waits for Lichess, takes more than pageWait.
var durationBuckets = [...]float64{0.005, 0.025, 0.1, 0.25, 1, 2.5, 5, 15, 60}

// Metrics is what the site counts about itself. Its only labels are a route's
// pattern, one of the fixed strings New registers, and an HTTP status: never a
// path, a name or an ID. A nil *Metrics counts nothing.
type Metrics struct {
	mu       sync.Mutex
	requests map[requestKey]int64
	pages    map[string]*histogram
	started  int64 // sign-ins sent to Lichess
	finished int64 // sign-ins stored
}

type requestKey struct {
	page   string
	status int
}

type histogram struct {
	buckets [len(durationBuckets)]int64 // each only its own range; Write adds them up
	count   int64
	sum     float64
}

// NewMetrics returns empty Metrics; give it to New in Options.
func NewMetrics() *Metrics {
	return &Metrics{requests: map[requestKey]int64{}, pages: map[string]*histogram{}}
}

// request counts one answered request. pattern is the ServeMux pattern that
// matched, empty when the request was refused before routing.
func (m *Metrics) request(pattern string, status int, took time.Duration) {
	if m == nil {
		return
	}
	if pattern == "" {
		pattern = "other"
	}
	seconds := took.Seconds()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requests[requestKey{pattern, status}]++
	h := m.pages[pattern]
	if h == nil {
		h = &histogram{}
		m.pages[pattern] = h
	}
	if i, _ := slices.BinarySearch(durationBuckets[:], seconds); i < len(durationBuckets) {
		h.buckets[i]++
	}
	h.count++
	h.sum += seconds
}

func (m *Metrics) signInStarted() {
	if m != nil {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.started++
	}
}

func (m *Metrics) signInFinished() {
	if m != nil {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.finished++
	}
}

// Gauges is what the rest of the serve process knows at the moment of a scrape.
// All are counts.
type Gauges struct {
	Imports importer.Stats
	Streams int // open Lichess event streams
	Follow  follow.Counts
	// Following is the number of players with following on, nil when the
	// database did not answer.
	Following *int64
	Pool      store.PoolStats
	// Players is the number of accounts, nil when the database did not answer.
	Players *int64
}

// Write writes the counts and g in Prometheus's text format, by hand like the
// tracker's (D94).
func (m *Metrics) Write(w io.Writer, g Gauges) error {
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

	m.mu.Lock()
	requests := maps.Clone(m.requests)
	pages := map[string]histogram{}
	for page, h := range m.pages {
		pages[page] = *h
	}
	started, finished := m.started, m.finished
	m.mu.Unlock()

	const total = "zugzwang_site_requests_total"
	metric(total, "counter", "Requests answered, by route and status.")
	keys := slices.SortedFunc(maps.Keys(requests), func(a, b requestKey) int {
		if a.page != b.page {
			if a.page < b.page {
				return -1
			}
			return 1
		}
		return a.status - b.status
	})
	for _, k := range keys {
		line("%s{page=%q,status=\"%d\"} %d", total, k.page, k.status, requests[k])
	}

	const took = "zugzwang_site_request_duration_seconds"
	metric(took, "histogram", "Time to answer a request, by route.")
	for _, page := range slices.Sorted(maps.Keys(pages)) {
		h := pages[page]
		var seen int64
		for i, bound := range durationBuckets {
			seen += h.buckets[i]
			line("%s_bucket{page=%q,le=%q} %d", took, page, strconv.FormatFloat(bound, 'g', -1, 64), seen)
		}
		line("%s_bucket{page=%q,le=\"+Inf\"} %d", took, page, h.count)
		line("%s_sum{page=%q} %g", took, page, h.sum)
		line("%s_count{page=%q} %d", took, page, h.count)
	}

	value("zugzwang_site_signins_started_total", "counter", "Sign-ins sent to Lichess.", float64(started))
	value("zugzwang_site_signins_finished_total", "counter", "Sign-ins confirmed and stored.", float64(finished))
	value("zugzwang_site_imports_waiting", "gauge", "Players whose import waits for the worker.", float64(g.Imports.Waiting))
	value("zugzwang_site_imports_running", "gauge", "Players whose import is running.", float64(g.Imports.Running))
	value("zugzwang_site_imports_failed_total", "counter", "Imports of one site that ended in an error.", float64(g.Imports.Failed))
	value("zugzwang_site_import_idle_seconds", "gauge", "Seconds since an import last made progress; 0 with none waiting or running.", g.Imports.Idle.Seconds())
	value("zugzwang_site_lichess_streams", "gauge", "Open Lichess event streams.", float64(g.Streams))

	const send = "zugzwang_site_game_send_seconds"
	metric(send, "histogram", "Time from Lichess's game finished event to the game being in Kafka.")
	var within int64
	for i, bound := range follow.SendBounds {
		within += g.Follow.Buckets[i]
		line("%s_bucket{le=%q} %d", send, strconv.FormatFloat(bound, 'g', -1, 64), within)
	}
	line("%s_bucket{le=\"+Inf\"} %d", send, g.Follow.Events)
	line("%s_sum %g", send, g.Follow.Seconds)
	line("%s_count %d", send, g.Follow.Events)
	const sentGames = "zugzwang_site_games_sent_total"
	metric(sentGames, "counter", "Followed players' games sent to Kafka, after an event or while catching up.")
	line("%s{how=\"event\"} %d", sentGames, g.Follow.Events)
	line("%s{how=\"catchup\"} %d", sentGames, g.Follow.CatchUp)
	value("zugzwang_site_follow_interruptions_total", "counter", "Connections to follow a player that were given up and tried again.", float64(g.Follow.Interruptions))
	if g.Following != nil {
		value("zugzwang_site_players_following", "gauge", "Players with following turned on.", float64(*g.Following))
	}

	const conns = "zugzwang_site_db_connections"
	metric(conns, "gauge", "Database pool connections by state.")
	line("%s{state=\"in_use\"} %d", conns, g.Pool.InUse)
	line("%s{state=\"idle\"} %d", conns, g.Pool.Idle)
	value("zugzwang_site_db_connections_max", "gauge", "Most connections the pool opens.", float64(g.Pool.Max))
	value("zugzwang_site_db_acquire_waits_total", "counter", "Queries that had to wait for a connection.", float64(g.Pool.Waits))

	if g.Players != nil {
		value("zugzwang_site_players", "gauge", "Accounts that have signed in and not deleted their data.", float64(*g.Players))
	}
	return err
}

// MetricsHandler serves GET /metrics and nothing else. It belongs on a listener
// of its own on 127.0.0.1; the site's handler has no such route.
func MetricsHandler(m *Metrics, gauges func(*http.Request) Gauges) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		if err := m.Write(w, gauges(r)); err != nil {
			slog.Warn("metrics not sent", "error", err)
		}
	})
	return mux
}
