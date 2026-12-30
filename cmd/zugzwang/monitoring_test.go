package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ryanphan07/zugzwang/internal/backup"
	"github.com/ryanphan07/zugzwang/internal/stream"
	"github.com/ryanphan07/zugzwang/internal/web"
)

// hostMetrics are the series of node_exporter that monitoring/ may read, with
// the collectors live_monitoring.tf turns on, and Prometheus's own "up".
var hostMetrics = []string{
	"up",
	"node_cpu_seconds_total",
	"node_filesystem_avail_bytes",
	"node_filesystem_size_bytes",
	"node_memory_MemAvailable_bytes",
	"node_memory_MemTotal_bytes",
	"node_memory_SwapFree_bytes",
	"node_memory_SwapTotal_bytes",
}

// exported is every series name the code writes: the site's page, the
// tracker's and the backup's file.
func exported(t *testing.T) []string {
	t.Helper()
	var text bytes.Buffer
	siteMetrics := web.NewMetrics()
	site, err := web.New(web.Options{BaseURL: "http://localhost:8080", Metrics: siteMetrics})
	if err != nil {
		t.Fatal(err)
	}
	// One request, so that the per-page series exist.
	site.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/nothing", nil))
	players := int64(0)
	if err := siteMetrics.Write(&text, web.Gauges{Players: &players, Following: &players}); err != nil {
		t.Fatal(err)
	}
	if err := stream.NewMetrics().WritePrometheus(&text, stream.Counts{}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := backup.RecordSuccess(dir, time.Now()); err != nil {
		t.Fatal(err)
	}
	file, err := os.ReadFile(filepath.Join(dir, backup.TextfileName))
	if err != nil {
		t.Fatal(err)
	}
	text.Write(file)

	names := slices.Clone(hostMetrics)
	for line := range strings.Lines(text.String()) {
		if !strings.HasPrefix(line, "#") {
			names = append(names, line[:strings.IndexAny(line, "{ ")])
		}
	}
	return names
}

var (
	// What in a query is not a metric name: label matchers, ranges, strings and
	// the label lists of by and without.
	notNames = regexp.MustCompile(`"[^"]*"|\{[^}]*\}|\[[^\]]*\]|\b(by|without|on|ignoring)\s*\([^)]*\)`)
	// A word, and whether a "(" follows it, which makes it a function.
	word     = regexp.MustCompile(`\b([A-Za-z_:][A-Za-z0-9_:]*)\b(\s*\()?`)
	keywords = []string{"and", "or", "unless", "bool", "offset", "by", "without"}
)

func queried(expr string) []string {
	var names []string
	for _, m := range word.FindAllStringSubmatch(notNames.ReplaceAllString(expr, " "), -1) {
		if m[2] == "" && !slices.Contains(keywords, m[1]) {
			names = append(names, m[1])
		}
	}
	return names
}

func TestQueried(t *testing.T) {
	got := queried(`sum by (le, page) (rate(a_total{status=~"5..",x="y"}[5m])) / clamp_min(b, 0.001) > 26 * 3600 or absent(c)`)
	if want := []string{"a_total", "b", "c"}; !slices.Equal(got, want) {
		t.Errorf("queried = %v, want %v", got, want)
	}
}

func check(t *testing.T, where, expr string, known []string) {
	t.Helper()
	names := queried(expr)
	if len(names) == 0 {
		t.Errorf("%s: no metric in %q", where, expr)
	}
	for _, n := range names {
		if !slices.Contains(known, n) {
			t.Errorf("%s asks for %s, which nothing exports: %q", where, n, expr)
		}
	}
}

// A dashboard panel or an alarm that names a metric nobody writes stays empty
// or silent, and nothing else would say so.
func TestDashboardAndAlarmsNameExportedMetrics(t *testing.T) {
	known := exported(t)

	data, err := os.ReadFile("../../monitoring/dashboard.json")
	if err != nil {
		t.Fatal(err)
	}
	var dashboard struct {
		Panels []struct {
			Title   string
			Targets []struct{ Expr string }
		}
	}
	if err := json.Unmarshal(data, &dashboard); err != nil {
		t.Fatal(err)
	}
	if n := len(dashboard.Panels); n == 0 || n > 12 {
		t.Errorf("%d panels, want 1 to 12", n)
	}
	for _, p := range dashboard.Panels {
		if len(p.Targets) == 0 {
			t.Errorf("panel %q has no query", p.Title)
		}
		for _, q := range p.Targets {
			check(t, "panel "+p.Title, q.Expr, known)
		}
	}

	rules, err := os.ReadFile("../../monitoring/rules.yml")
	if err != nil {
		t.Fatal(err)
	}
	exprs := regexp.MustCompile(`(?m)^ +expr: (.+)$`).FindAllStringSubmatch(string(rules), -1)
	if want := strings.Count(string(rules), "- alert:"); len(exprs) != want {
		t.Fatalf("read %d queries of %d alarms: keep each expr on one line", len(exprs), want)
	}
	for _, m := range exprs {
		check(t, "rules.yml", m[1], known)
	}
}
