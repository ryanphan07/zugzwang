package tilt

import "math"

// The two ways a profile cuts a player's games (D80).
const (
	ByStreak = "streak"
	ByGap    = "gap"
)

// The bands of each cut. The gap bands use only edges the analysis plan defines:
// the overlap limit, H2's 10 s and the 30-minute session gap.
const (
	GapOverlap = "overlap" // counted and shown as left out, like H2 does
	GapFast    = "under_10s"
	GapSession = "10s_to_30min"
	GapNew     = "new_session" // 30 minutes or more, or the first game of all
)

// Speeds, StreakBands and GapBands are the evaluated cells, in display order.
var (
	Speeds      = []string{Bullet, Blitz}
	StreakBands = []string{"0", "1", "2", "3+"}
	GapBands    = []string{GapFast, GapSession, GapNew}
)

// maxVariance is the largest variance a score in [0, 1] can have. It stands in
// for s^2 when a speed has fewer than minVarianceGames games, so a handful of
// alike results cannot look certain. 10 is the plan's minimum for a baseline (D29).
const (
	maxVariance      = 0.25
	minVarianceGames = 10
)

// z95 is the normal quantile of a 95% interval.
const z95 = 1.96

// What the profile page says about the error of its losing-run numbers, in
// points per 100 games. Simulation, not data: invented players, band "3+",
// measure A of TestProfileBiasReport (bias_test.go, 4000 players, seed simSeed).
// SimDrop is the drop the players were given after any loss, SimShownDrop what
// the profile's number showed of it (downwards), and SimShownNoDrop what it
// showed for players with no drop (upwards).
const (
	SimDrop        = "5"
	SimShownDrop   = "1.6"
	SimShownNoDrop = "1.7"
)

// Cell is the raw result of one band: games and mean residual. Variance is the
// player's residual variance over all their games of that speed (s^2 in D80),
// shared by the speed's cells.
type Cell struct {
	SpeedClass string
	Dimension  string
	Band       string
	Games      int
	Mean       float64
	Variance   float64
}

func streakBand(n int) string {
	if n >= 3 {
		return "3+"
	}
	return StreakBands[n]
}

func gapBand(g *Game) string {
	switch {
	case g.RequeueGapS == nil || *g.RequeueGapS >= SessionGapS:
		return GapNew
	case g.Overlap:
		return GapOverlap
	case *g.RequeueGapS < FastGapS:
		return GapFast
	default:
		return GapSession
	}
}

// Cells returns every profile cell of one player, empty ones included, so a
// player always has the same number of them. Other players' games in the input
// are ignored, and only bullet and blitz make a cell (D24).
func Cells(games []Game, playerKey string) []Cell {
	var cells []Cell
	for _, speed := range Speeds {
		var all []float64
		band := map[[2]string][]float64{}
		for i := range games {
			g := &games[i]
			if g.PlayerKey != playerKey || g.SpeedClass != speed {
				continue
			}
			all = append(all, g.Residual)
			s, q := [2]string{ByStreak, streakBand(g.Streak)}, [2]string{ByGap, gapBand(g)}
			band[s] = append(band[s], g.Residual)
			band[q] = append(band[q], g.Residual)
		}
		variance := sampleVariance(all)
		add := func(dimension, name string) {
			rs := band[[2]string{dimension, name}]
			cells = append(cells, Cell{speed, dimension, name, len(rs), mean(rs), variance})
		}
		for _, b := range StreakBands {
			add(ByStreak, b)
		}
		for _, b := range GapBands {
			add(ByGap, b)
		}
		add(ByGap, GapOverlap)
	}
	return cells
}

func mean(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	var sum float64
	for _, x := range xs {
		sum += x
	}
	return sum / float64(len(xs))
}

func sampleVariance(xs []float64) float64 {
	if len(xs) < minVarianceGames {
		return maxVariance
	}
	m := mean(xs)
	var ss float64
	for _, x := range xs {
		ss += (x - m) * (x - m)
	}
	if ss == 0 {
		return maxVariance
	}
	return ss / float64(len(xs)-1)
}

// Prior is a cohort curve's value for one cell: the cohort's mean residual and
// the variance between its players.
type Prior struct {
	Mu   float64
	Tau2 float64
}

// Estimate is what a page shows for a cell.
type Estimate struct {
	Known     bool // false for an empty cell with no cohort to lean on
	Shrunk    bool // false means personal only: no cohort curve yet
	Value     float64
	Low, High float64 // 95% interval
}

// Shrink is the normal-normal empirical Bayes estimate (D80). The precision form
//
//	(n/s^2 x mean + mu/tau^2) / (n/s^2 + 1/tau^2)
//
// is multiplied through by s^2 x tau^2, so n = 0 and tau^2 = 0 both give mu with
// no division by zero. With no prior it returns the raw mean, flagged unshrunk.
func Shrink(c Cell, p *Prior) Estimate {
	n := float64(c.Games)
	if p == nil {
		if c.Games == 0 {
			return Estimate{}
		}
		return interval(c.Mean, c.Variance/n, false)
	}
	total := n*p.Tau2 + c.Variance
	if total == 0 {
		return interval(p.Mu, 0, true)
	}
	own := n * p.Tau2 / total // the weight of the player's own games
	return interval(own*c.Mean+(1-own)*p.Mu, c.Variance*p.Tau2/total, true)
}

func interval(value, variance float64, shrunk bool) Estimate {
	half := z95 * math.Sqrt(variance)
	return Estimate{Known: true, Shrunk: shrunk, Value: value, Low: value - half, High: value + half}
}
