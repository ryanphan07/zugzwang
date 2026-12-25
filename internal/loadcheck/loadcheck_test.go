package loadcheck

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ryanphan07/zugzwang/internal/load"
	_ "github.com/ryanphan07/zugzwang/internal/testflag"
)

// run is a run at the target whose pages and messages have these numbers.
func run(good int, sentPerSecond, lagP99 float64) Run {
	r := Run{Name: "target-1", Asked: Asked{Factor: 1, PageRate: PageRate, EventRate: EventRate},
		Pages: &Pages{Sent: 990, Dropped: 10, Good: good, P95: 100}, Games: &load.Report{}}
	r.Games.Produced.PerSecond = sentPerSecond
	r.Games.Tracker.MeasuredEvents = 1
	r.Games.Tracker.LagSeconds.P99 = lagP99
	return r
}

func TestVerdict(t *testing.T) {
	exhausted := run(1000, 500, 1)
	exhausted.Games.Produced.Exhausted = true
	died := run(1000, 500, 1)
	died.Problem = "the tracker ended early"
	noGames := run(1000, 500, 1)
	noGames.Games = nil
	noPages := run(1000, 500, 1)
	noPages.Pages = nil
	for _, c := range []struct {
		name         string
		run          Run
		pages, games bool
	}{
		{"both", run(950, 495, 5), true, true},
		// 950 of 1000 asked: the dropped pages count against it.
		{"one page short", run(949, 500, 1), false, true},
		{"lag over", run(1000, 500, 5.001), true, false},
		{"rate not sent", run(1000, 494.9, 1), true, false},
		{"games ran out", exhausted, true, false},
		{"tracker died", died, true, false},
		{"no message result", noGames, true, false},
		{"no page result", noPages, false, true},
	} {
		n := c.run.Numbers()
		if n.PagesHeld() != c.pages || n.GamesHeld() != c.games {
			t.Errorf("%s: pages %v, games %v from %+v", c.name, n.PagesHeld(), n.GamesHeld(), n)
		}
	}
}

func TestGeneratorLimit(t *testing.T) {
	const dropped = "k6 dropped requests while the pages it did send met the target"
	const slow = "the replayer could not reach its rate"
	// 990 pages sent and 10 dropped, unless a case changes them.
	drops := func(good int, sentPerSecond, lagP99 float64) Run {
		r := run(good, sentPerSecond, lagP99)
		r.Pages.Sent, r.Pages.Dropped = 900, 100
		return r
	}
	exhausted := run(1000, 500, 1)
	exhausted.Games.Produced.Exhausted = true
	died := run(1000, 400, 1)
	died.Problem = "the tracker ran out of memory"
	for _, c := range []struct {
		name string
		run  Run
		want string
	}{
		{"held", run(1000, 500, 1), ""},
		{"only dropped pages", drops(900, 500, 1), dropped},
		{"slow pages and drops", drops(800, 500, 1), ""},
		{"slow pages, none dropped that matter", run(900, 500, 1), ""},
		{"rate not sent", run(1000, 400, 1), slow},
		{"games ran out", exhausted, slow},
		{"both generators", drops(900, 400, 1), dropped + ", and " + slow},
		{"rate not sent and lag over", run(1000, 400, 9), ""},
		{"rate not sent and pages slow", run(900, 400, 1), ""},
		{"lag over", run(1000, 500, 9), ""},
		{"tracker died", died, ""},
	} {
		if got := c.run.GeneratorLimit(); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}

	step := drops(900, 2*EventRate, 1)
	step.Asked = Asked{Factor: 2, PageRate: 2 * PageRate, EventRate: 2 * EventRate}
	var out strings.Builder
	if err := Summary(&out, []Run{run(1000, 500, 1)}, []Run{step}); err != nil {
		t.Fatal(err)
	}
	if want := "generator was the limit at ×2: " + dropped; !strings.Contains(out.String(), want) {
		t.Errorf("no %q in:\n%s", want, &out)
	}
}

func TestMedianAndWorst(t *testing.T) {
	broken := run(500, 500, 1)
	broken.Games = nil
	runs := []Run{run(1000, 500, 1), broken, run(960, 498, 3)}
	median, worst := Median(runs), Worst(runs)
	if median.GoodShare != 0.96 || median.LagP99 != 3 || median.SentShare != 0.996 || !median.Held() {
		t.Errorf("median %+v", median)
	}
	if worst.GoodShare != 0.5 || !math.IsInf(worst.LagP99, 1) || worst.SentShare != 0 || worst.Held() {
		t.Errorf("worst %+v", worst)
	}
	// Two runs: the worse one decides.
	if got := Median(runs[:2]); got.Held() {
		t.Errorf("median of a good and a broken run held: %+v", got)
	}
}

func TestLastHeld(t *testing.T) {
	step := func(factor float64, held bool) Run {
		r := run(1000, EventRate*factor, 1)
		r.Asked = Asked{Factor: factor, PageRate: PageRate * factor, EventRate: EventRate * factor}
		if !held {
			r.Games.Tracker.LagSeconds.P99 = 9
		}
		return r
	}
	good, bad := []Run{run(1000, 500, 1)}, []Run{run(0, 500, 1)}
	for _, c := range []struct {
		target, steps []Run
		want          string
	}{
		{good, []Run{step(2, true), step(3, false)}, "held: ×2 (100 pages and 1000 messages a second).** First missed: ×3"},
		{good, []Run{step(2, false)}, "held: ×1 (50 pages"},
		{good, []Run{step(2, true)}, "held: ×2 (100 pages and 1000 messages a second).** No rate tried was missed."},
		{bad, []Run{step(0.2, true), step(0.4, false)}, "held: ×0.2 (10 pages and 100 messages a second).** First missed: ×0.4"},
		{bad, []Run{step(0.2, false)}, "No step held.** The lowest missed was ×0.2"},
	} {
		if got := LastHeld(c.target, c.steps); !strings.Contains(got, c.want) {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}

// The summary comes from the files run.sh, k6 and the replayer leave.
func TestReadAllAndSummary(t *testing.T) {
	dir := t.TempDir()
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	games, err := json.Marshal(run(1000, 500, 1.25).Games)
	if err != nil {
		t.Fatal(err)
	}
	pages := `[{"sent":1000,"good":999,"p95_ms":12.5}]`
	for _, name := range []string{"target-1", "target-2", "target-3", "step-12", "step-2"} {
		factor := map[string]string{"step-12": "12", "step-2": "2"}[name]
		if factor == "" {
			factor = "1"
		}
		write(filepath.Join(dir, name, AskedFile), `{"factor":`+factor+`,"page_rate":50,"event_rate":500}`)
		write(filepath.Join(dir, name, PagesFile), pages)
		if name != "step-12" {
			write(filepath.Join(dir, name, GamesFile), string(games))
		}
	}
	write(filepath.Join(dir, "step-12", ProblemFile), "the tracker ran out of memory\n")
	write(filepath.Join(dir, "step-2", CPUFile), `{"sut_busy_percent":71.5,"load_busy_percent":33}`)

	target, steps, err := ReadAll(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(target) != 3 || len(steps) != 2 || steps[0].Name != "step-2" {
		t.Fatalf("%d target runs, steps %v", len(target), steps)
	}
	var out strings.Builder
	if err := Summary(&out, target, steps); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"| pages under 300 ms, of those asked (at least 95%) | 99.90% | 99.90% | held |",
		"| 99th percentile message lag (at most 5 s) | 1.250 s | 1.250 s | held |",
		"**missed**: the tracker ran out of memory",
		"| 71.5% | 33.0% | held |",
		"Last rate that held: ×2",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in:\n%s", want, &out)
		}
	}
	if strings.Contains(out.String(), "not the 3") {
		t.Error("three runs are reported as fewer")
	}
	if err := Summary(&out, nil, nil); err == nil {
		t.Error("a summary of no runs")
	}
}

func TestReadNeedsWhatWasAsked(t *testing.T) {
	if _, err := Read(t.TempDir()); err == nil {
		t.Error("an empty directory is a run")
	}
}

func TestPercentIsNeverRoundedUp(t *testing.T) {
	for share, want := range map[float64]string{0.949996: "94.99%", 0.95: "95.00%", 1: "100.00%", 0: "0.00%"} {
		if got := percent(share); got != want {
			t.Errorf("percent(%g) = %s, want %s", share, got, want)
		}
	}
}
