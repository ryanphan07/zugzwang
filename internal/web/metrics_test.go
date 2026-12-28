package web

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ryanphan07/zugzwang/internal/follow"
	"github.com/ryanphan07/zugzwang/internal/importer"
	"github.com/ryanphan07/zugzwang/internal/store"
)

func scrape(t *testing.T, h http.Handler, path string) (int, string) {
	t.Helper()
	rw := httptest.NewRecorder()
	h.ServeHTTP(rw, httptest.NewRequest(http.MethodGet, path, nil))
	return rw.Code, rw.Body.String()
}

// The site's own handler has no metrics page, whatever it is counting.
func TestSiteHandlerHasNoMetrics(t *testing.T) {
	m := NewMetrics()
	site, err := New(Options{BaseURL: "http://localhost:8080", Metrics: m})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/metrics", "/debug/pprof/", "/Metrics"} {
		rw := httptest.NewRecorder()
		site.ServeHTTP(rw, httptest.NewRequest(http.MethodGet, path, nil))
		if rw.Code != http.StatusNotFound || strings.Contains(rw.Body.String(), "zugzwang_site_") {
			t.Errorf("%s = %d", path, rw.Code)
		}
	}
}

func TestLabelsNeverHoldThePath(t *testing.T) {
	m := NewMetrics()
	site, err := New(Options{BaseURL: "http://localhost:8080", Metrics: m, BehindCloudFront: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/player/ZZFX_secret", "/game/abcd1234?code=liu_x", "/static/ZZFX_secret.css"} {
		site.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))
	}
	// Refused before routing, so no pattern matched.
	old := httptest.NewRequest(http.MethodGet, "/ZZFX_secret", nil)
	old.Header.Set("CloudFront-Viewer-TLS", "TLSv1:x")
	site.ServeHTTP(httptest.NewRecorder(), old)

	_, text := scrape(t, MetricsHandler(m, func(*http.Request) Gauges { return Gauges{} }), "/metrics")
	for _, secret := range []string{"ZZFX", "abcd1234", "liu_x"} {
		if strings.Contains(text, secret) {
			t.Errorf("the metrics hold %q:\n%s", secret, text)
		}
	}
	var pages []string
	for _, match := range regexp.MustCompile(`zugzwang_site_requests_total\{page="([^"]*)",status="(\d+)"\} (\d+)`).FindAllStringSubmatch(text, -1) {
		pages = append(pages, strings.Join(match[1:], " "))
	}
	if got, want := strings.Join(pages, ", "), "/ 404 2, GET /static/ 404 1, other 403 1"; got != want {
		t.Errorf("requests = %q, want %q", got, want)
	}
}

func TestMetricsText(t *testing.T) {
	m := NewMetrics()
	m.request("GET /about", 200, 3*time.Millisecond)
	m.request("GET /about", 200, 5*time.Millisecond) // on a bound: inside it
	m.request("GET /about", 500, 2*time.Minute)      // above every bound
	m.signInStarted()
	m.signInStarted()
	m.signInFinished()
	players := int64(7)
	h := MetricsHandler(m, func(*http.Request) Gauges {
		return Gauges{
			Imports: importer.Stats{Waiting: 2, Running: 1, Failed: 3, Idle: 90 * time.Second},
			Streams: 4, Following: &players,
			Follow: follow.Counts{Buckets: [len(follow.SendBounds)]int64{0, 2, 1}, Seconds: 404.5, Events: 4, CatchUp: 9, Interruptions: 3},
			Pool:   store.PoolStats{InUse: 5, Idle: 6, Max: 11, Waits: 8}, Players: &players,
		}
	})
	status, text := scrape(t, h, "/metrics")
	if status != http.StatusOK {
		t.Fatalf("metrics = %d", status)
	}
	for _, want := range []string{
		`zugzwang_site_requests_total{page="GET /about",status="200"} 2`,
		`zugzwang_site_requests_total{page="GET /about",status="500"} 1`,
		`zugzwang_site_request_duration_seconds_bucket{page="GET /about",le="0.005"} 2`,
		`zugzwang_site_request_duration_seconds_bucket{page="GET /about",le="60"} 2`,
		`zugzwang_site_request_duration_seconds_bucket{page="GET /about",le="+Inf"} 3`,
		`zugzwang_site_request_duration_seconds_count{page="GET /about"} 3`,
		"zugzwang_site_signins_started_total 2",
		"zugzwang_site_signins_finished_total 1",
		"zugzwang_site_imports_waiting 2",
		"zugzwang_site_imports_running 1",
		"zugzwang_site_imports_failed_total 3",
		"zugzwang_site_import_idle_seconds 90",
		"zugzwang_site_lichess_streams 4",
		`zugzwang_site_db_connections{state="in_use"} 5`,
		`zugzwang_site_db_connections{state="idle"} 6`,
		"zugzwang_site_db_connections_max 11",
		"zugzwang_site_db_acquire_waits_total 8",
		"zugzwang_site_players 7",
		"zugzwang_site_players_following 7",
		`zugzwang_site_game_send_seconds_bucket{le="0.5"} 0`,
		`zugzwang_site_game_send_seconds_bucket{le="1"} 2`,
		`zugzwang_site_game_send_seconds_bucket{le="2"} 3`,
		`zugzwang_site_game_send_seconds_bucket{le="300"} 3`,
		`zugzwang_site_game_send_seconds_bucket{le="+Inf"} 4`,
		"zugzwang_site_game_send_seconds_sum 404.5",
		"zugzwang_site_game_send_seconds_count 4",
		`zugzwang_site_games_sent_total{how="event"} 4`,
		`zugzwang_site_games_sent_total{how="catchup"} 9`,
		"zugzwang_site_follow_interruptions_total 3",
	} {
		if !strings.Contains(text, want+"\n") {
			t.Errorf("no line %q in:\n%s", want, text)
		}
	}
	_, empty := scrape(t, MetricsHandler(NewMetrics(), func(*http.Request) Gauges { return Gauges{} }), "/metrics")
	if strings.Contains(empty, "zugzwang_site_players") {
		t.Error("an unknown number of players is shown")
	}
	for _, want := range []string{
		`zugzwang_site_game_send_seconds_bucket{le="+Inf"} 0`,
		"zugzwang_site_game_send_seconds_count 0",
		`zugzwang_site_games_sent_total{how="event"} 0`,
		`zugzwang_site_games_sent_total{how="catchup"} 0`,
		"zugzwang_site_follow_interruptions_total 0",
	} {
		if !strings.Contains(empty, want+"\n") {
			t.Errorf("no line %q with nothing counted", want)
		}
	}
	if status, _ := scrape(t, h, "/debug/pprof/"); status != http.StatusNotFound {
		t.Errorf("the metrics handler serves pprof: %d", status)
	}
}

func TestNilMetricsCountNothing(t *testing.T) {
	var m *Metrics
	m.request("GET /about", 200, time.Millisecond)
	m.signInStarted()
	m.signInFinished()
}
