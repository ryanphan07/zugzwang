// Package loadcheck judges the combined load test (loadtest/both) against the
// targets in docs/load-test.md. It reads what k6 and the replayer wrote for each
// run and writes the tables of the run's summary.
package loadcheck

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ryanphan07/zugzwang/internal/load"
)

// The targets, fixed in docs/load-test.md before the first run. A change here
// is a change of target, not a fix.
const (
	PageRate   = 50   // GET /profile a second
	PageUnder  = 300  // ms; a good page answers sooner than this
	PageShare  = 0.95 // of the pages asked for must be good
	EventRate  = 500  // game messages a second
	LagLimit   = 5.0  // s; the 99th percentile must not be over it
	RateShare  = 0.99 // of the asked message rate the replayer must send
	TargetRuns = 3
)

// The files of one run's directory.
const (
	AskedFile   = "asked.json"    // Asked, written by run.sh
	PagesFile   = "pages.json"    // k6's result, from loadtest/site/site.js
	ProblemFile = "problem.txt"   // why the system under test did not finish
	GamesFile   = load.ReportFile // the replayer's report
	CPUFile     = "cpu.json"      // CPU, written by run.sh
)

// CPU is how busy the two sets of CPUs were in the counted part of a run. It
// decides nothing: it shows whether a miss could be the load generators' own.
type CPU struct {
	SUT  float64 `json:"sut_busy_percent"`  // the system under test's
	Load float64 `json:"load_busy_percent"` // k6's and the replayer's
}

// Asked is the load one run asked for. Factor multiplies both target rates.
type Asked struct {
	Factor    float64 `json:"factor"`
	PageRate  float64 `json:"page_rate"`
	EventRate float64 `json:"event_rate"`
}

// Pages is k6's result for the counted part of a run.
type Pages struct {
	Sent    int     `json:"sent"`
	Failed  int     `json:"failed"`
	Dropped int     `json:"dropped"` // k6 could not send them
	Good    int     `json:"good"`
	P50     float64 `json:"p50_ms"`
	P95     float64 `json:"p95_ms"`
	P99     float64 `json:"p99_ms"`
	Max     float64 `json:"max_ms"`
}

// Run is one run as read from its directory. Pages or Games is nil when that
// load left no result.
type Run struct {
	Name    string
	Asked   Asked
	Pages   *Pages
	Games   *load.Report
	CPU     *CPU
	Problem string
}

// Numbers are what a verdict is taken from. A load with no result has the worst
// value of each, so that a median over runs counts it as the worst run.
type Numbers struct {
	GoodShare float64 // of pages asked for
	P95       float64 // ms
	SentShare float64 // of the asked message rate
	LagP99    float64 // s
}

// Numbers takes a run's numbers. A run whose tracker did not finish, or whose
// games ran out, has no game numbers.
func (r Run) Numbers() Numbers {
	n := Numbers{P95: math.Inf(1), LagP99: math.Inf(1)}
	if p := r.Pages; p != nil {
		if asked := p.Sent + p.Dropped; asked > 0 {
			n.GoodShare, n.P95 = float64(p.Good)/float64(asked), p.P95
		}
	}
	if g := r.Games; g != nil && r.Problem == "" && !g.Produced.Exhausted && g.Tracker.MeasuredEvents > 0 {
		n.SentShare, n.LagP99 = g.Produced.PerSecond/r.Asked.EventRate, g.Tracker.LagSeconds.P99
	}
	return n
}

// PagesHeld says whether the page target was met.
func (n Numbers) PagesHeld() bool { return n.GoodShare >= PageShare }

// GamesHeld says whether the message target was met.
func (n Numbers) GamesHeld() bool { return n.LagP99 <= LagLimit && n.SentShare >= RateShare }

// Held says whether both were.
func (n Numbers) Held() bool { return n.PagesHeld() && n.GamesHeld() }

// GeneratorLimit says why a run's miss is the load generators' own and no limit
// of the system under test. It is "" for a run that held, and for one where
// anything missed could be the system's.
func (r Run) GeneratorLimit() string {
	n := r.Numbers()
	if n.Held() || r.Problem != "" || r.Pages == nil || r.Games == nil {
		return ""
	}
	var reasons []string
	if !n.PagesHeld() {
		// The pages that were sent met the target, so only those k6 dropped
		// made the miss: the site was not what kept its virtual users waiting.
		p := r.Pages
		if p.Dropped == 0 || p.Sent == 0 || float64(p.Good)/float64(p.Sent) < PageShare {
			return ""
		}
		reasons = append(reasons, "k6 dropped requests while the pages it did send met the target")
	}
	if !n.GamesHeld() {
		g := r.Games
		short := g.Produced.Exhausted || g.Produced.PerSecond/r.Asked.EventRate < RateShare
		if !short || g.Tracker.MeasuredEvents == 0 || g.Tracker.LagSeconds.P99 > LagLimit {
			return ""
		}
		reasons = append(reasons, "the replayer could not reach its rate")
	}
	return strings.Join(reasons, ", and ")
}

// Median takes each number's median over the runs on its own; Worst its worst.
// With an even number of runs the median is the worse of the middle two.
func Median(runs []Run) Numbers { return pick(runs, func(n int) int { return n / 2 }) }

// Worst is each number's worst value over the runs.
func Worst(runs []Run) Numbers { return pick(runs, func(n int) int { return n - 1 }) }

// pick orders each number from best to worst and takes the one at at(len).
func pick(runs []Run, at func(n int) int) Numbers {
	take := func(of func(Numbers) float64, higherIsBetter bool) float64 {
		values := make([]float64, len(runs))
		for i, r := range runs {
			values[i] = of(r.Numbers())
		}
		slices.Sort(values)
		if higherIsBetter {
			slices.Reverse(values)
		}
		return values[at(len(values))]
	}
	return Numbers{
		GoodShare: take(func(n Numbers) float64 { return n.GoodShare }, true),
		P95:       take(func(n Numbers) float64 { return n.P95 }, false),
		SentShare: take(func(n Numbers) float64 { return n.SentShare }, true),
		LagP99:    take(func(n Numbers) float64 { return n.LagP99 }, false),
	}
}

// Read reads one run's directory.
func Read(dir string) (Run, error) {
	r := Run{Name: filepath.Base(dir)}
	if found, err := readJSON(filepath.Join(dir, AskedFile), &r.Asked); err != nil {
		return r, err
	} else if !found {
		return r, fmt.Errorf("%s has no %s", dir, AskedFile)
	}
	var pages []Pages // one per rate asked of k6; the load test asks one
	if found, err := readJSON(filepath.Join(dir, PagesFile), &pages); err != nil {
		return r, err
	} else if found && len(pages) == 1 {
		r.Pages = &pages[0]
	}
	var games load.Report
	if found, err := readJSON(filepath.Join(dir, GamesFile), &games); err != nil {
		return r, err
	} else if found {
		r.Games = &games
	}
	var cpu CPU
	if found, err := readJSON(filepath.Join(dir, CPUFile), &cpu); err != nil {
		return r, err
	} else if found {
		r.CPU = &cpu
	}
	problem, err := os.ReadFile(filepath.Join(dir, ProblemFile))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return r, err
	}
	r.Problem = strings.TrimSpace(string(problem))
	return r, nil
}

func readJSON(path string, into any) (found bool, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(data, into); err != nil {
		return false, fmt.Errorf("%s: %w", path, err)
	}
	return true, nil
}

// ReadAll reads the runs of an output directory: target-1, target-2 and so on,
// then step-<factor> by factor.
func ReadAll(dir string) (target, steps []Run, err error) {
	for _, kind := range []string{"target-*", "step-*"} {
		dirs, err := filepath.Glob(filepath.Join(dir, kind))
		if err != nil {
			return nil, nil, err
		}
		for _, d := range dirs {
			r, err := Read(d)
			if err != nil {
				return nil, nil, err
			}
			if kind == "step-*" {
				steps = append(steps, r)
			} else {
				target = append(target, r)
			}
		}
	}
	slices.SortFunc(steps, func(a, b Run) int {
		switch {
		case a.Asked.Factor < b.Asked.Factor:
			return -1
		case a.Asked.Factor > b.Asked.Factor:
			return 1
		}
		return 0
	})
	return target, steps, nil
}

// Summary writes the results as Markdown.
func Summary(w io.Writer, target, steps []Run) error {
	if len(target) == 0 {
		return errors.New("no target runs to summarise")
	}
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	median, worst := Median(target), Worst(target)

	line("## Results at the target\n")
	if len(target) != TargetRuns {
		line("**%d run(s), not the %d in docs/load-test.md.**\n", len(target), TargetRuns)
	}
	line("| target | median | worst | verdict |")
	line("|---|---:|---:|---|")
	line("| pages under %d ms, of those asked (at least %.0f%%) | %s | %s | %s |",
		PageUnder, 100*PageShare, percent(median.GoodShare), percent(worst.GoodShare), verdict(median.PagesHeld()))
	line("| 99th percentile message lag (at most %.0f s) | %s | %s | %s |",
		LagLimit, number(median.LagP99, "s", 3), number(worst.LagP99, "s", 3), verdict(median.GamesHeld()))
	line("| message rate sent, of %d/s (at least %.0f%%) | %s | %s | |",
		EventRate, 100*RateShare, percent(median.SentShare), percent(worst.SentShare))
	line("| page time, 95th percentile | %s | %s | |", number(median.P95, "ms", 1), number(worst.P95, "ms", 1))

	line("\n### Pages\n")
	pageTable(&b, target)
	line("\n### Messages\n")
	gameTable(&b, target)
	line("\n### CPUs, busy in the counted part\n")
	line("| run | system under test's | load generators' |")
	line("|---|---:|---:|")
	for _, r := range target {
		sut, gen := busy(r)
		line("| %s | %s | %s |", r.Name, sut, gen)
	}

	if len(steps) > 0 {
		line("\n## Past the target\n")
		line("| factor | pages/s | messages/s | good pages | p95 ms | messages sent | p99 lag s | SUT CPUs busy | load CPUs busy | verdict |")
		line("|---:|---:|---:|---:|---:|---:|---:|---:|---:|---|")
		for _, r := range steps {
			n := r.Numbers()
			sut, gen := busy(r)
			line("| %g | %g | %g | %s | %s | %s | %s | %s | %s | %s |", r.Asked.Factor, r.Asked.PageRate, r.Asked.EventRate,
				percent(n.GoodShare), number(n.P95, "", 1), percent(n.SentShare), number(n.LagP99, "", 3), sut, gen, why(r))
		}
		line("\n%s", LastHeld(target, steps))
		for _, r := range steps {
			if reason := r.GeneratorLimit(); reason != "" {
				line("\n**The load generator was the limit at ×%g: %s. This is not a limit of the site.**", r.Asked.Factor, reason)
			}
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// LastHeld names the highest rates that held, from the target runs' median and
// the steps, and the first that missed.
func LastHeld(target, steps []Run) string {
	var held, missed float64
	if Median(target).Held() {
		held = 1
	} else {
		missed = 1
	}
	for _, r := range steps {
		f := r.Asked.Factor
		switch ok := r.Numbers().Held(); {
		case ok && f > held:
			held = f
		case !ok && (missed == 0 || f < missed):
			missed = f
		}
	}
	at := func(f float64) string {
		return fmt.Sprintf("×%g (%g pages and %g messages a second)", f, f*PageRate, f*EventRate)
	}
	switch {
	case held == 0:
		return "**No step held.** The lowest missed was " + at(missed) + "."
	case missed == 0:
		return "**Last rate that held: " + at(held) + ".** No rate tried was missed."
	}
	return "**Last rate that held: " + at(held) + ".** First missed: " + at(missed) + "."
}

func pageTable(b *strings.Builder, runs []Run) {
	b.WriteString("| run | asked | failed | dropped | good | p50 ms | p95 ms | p99 ms | max ms |\n")
	b.WriteString("|---|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, r := range runs {
		p := r.Pages
		if p == nil {
			fmt.Fprintf(b, "| %s | no result |\n", r.Name)
			continue
		}
		fmt.Fprintf(b, "| %s | %d | %d | %d | %d | %.1f | %.1f | %.1f | %.1f |\n",
			r.Name, p.Sent+p.Dropped, p.Failed, p.Dropped, p.Good, p.P50, p.P95, p.P99, p.Max)
	}
}

func gameTable(b *strings.Builder, runs []Run) {
	b.WriteString("| run | sent | sent/s | counted | p50 s | p95 s | p99 s | max s | consumer lag max | drained s | verdict |\n")
	b.WriteString("|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---|\n")
	for _, r := range runs {
		g := r.Games
		if g == nil {
			fmt.Fprintf(b, "| %s | no result: %s |\n", r.Name, r.Problem)
			continue
		}
		lag := g.Tracker.LagSeconds
		fmt.Fprintf(b, "| %s | %d | %.1f | %d | %.3f | %.3f | %.3f | %.3f | %d | %.1f | %s |\n",
			r.Name, g.Produced.Events, g.Produced.PerSecond, g.Tracker.MeasuredEvents,
			lag.P50, lag.P95, lag.P99, lag.Max, g.Tracker.ConsumerLagMax, g.DrainSeconds, why(r))
	}
}

// why is a run's verdict, with what was missed.
func why(r Run) string {
	n := r.Numbers()
	if n.Held() {
		return verdict(true)
	}
	var missed []string
	if !n.PagesHeld() {
		missed = append(missed, "pages")
	}
	switch {
	case r.Problem != "":
		missed = append(missed, r.Problem)
	case r.Games != nil && r.Games.Produced.Exhausted:
		missed = append(missed, "the games ran out")
	case r.Games != nil && n.SentShare < RateShare:
		missed = append(missed, "the generator did not send the message rate")
	case !n.GamesHeld():
		missed = append(missed, "messages")
	}
	return verdict(false) + ": " + strings.Join(missed, ", ")
}

// busy is a run's two CPU figures, or dashes.
func busy(r Run) (sut, gen string) {
	if r.CPU == nil {
		return "–", "–"
	}
	return fmt.Sprintf("%.1f%%", r.CPU.SUT), fmt.Sprintf("%.1f%%", r.CPU.Load)
}

func verdict(held bool) string {
	if held {
		return "held"
	}
	return "**missed**"
}

// percent is a share with two decimals, cut off and not rounded, so that 94.996%
// is never shown as the 95% it does not reach.
func percent(share float64) string {
	return fmt.Sprintf("%.2f%%", math.Floor(share*10000+1e-9)/100)
}

func number(v float64, unit string, decimals int) string {
	if math.IsInf(v, 1) {
		return "no result"
	}
	return strings.TrimSpace(fmt.Sprintf("%.*f %s", decimals, v, unit))
}
