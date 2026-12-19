package tilt

import (
	"math"
	"testing"
	"time"

	"github.com/ryanphan07/zugzwang/internal/features"
)

func TestSpeedClass(t *testing.T) {
	for _, tt := range []struct {
		base, inc int32
		want      string
	}{
		{15, 0, UltraBullet}, {29, 0, UltraBullet}, {30, 0, Bullet}, {0, 1, Bullet}, {179, 0, Bullet},
		{180, 0, Blitz}, {60, 3, Blitz}, {479, 0, Blitz}, {480, 0, Rapid}, {1499, 0, Rapid}, {1500, 0, Classical},
	} {
		if got := SpeedClass(tt.base, tt.inc); got != tt.want {
			t.Errorf("SpeedClass(%d, %d) = %s, want %s", tt.base, tt.inc, got, tt.want)
		}
	}
}

// pair is one game between "a" (white) and "b", lasting 60 s: each side uses 30.
func pair(id string, start int, base int32, score float64, termination string) []features.Row {
	first, last := int32(60), int32(30)
	row := features.Row{
		GameID: id, Color: "white", PlayerKey: "a", BaseSeconds: base, Rating: 1500, OpponentRating: 1500, Score: score,
		UTCStart: time.Unix(1_790_000_000+int64(start), 0), Termination: termination, Plies: 60, ClockStartS: &first, ClockEndS: &last,
	}
	other := row
	other.Color, other.PlayerKey, other.Score = "black", "b", 1-score
	return []features.Row{other, row} // black first: input order must not matter
}

func build(pairs ...[]features.Row) map[string]Game {
	var rows []features.Row
	for i := len(pairs) - 1; i >= 0; i-- { // latest first, as Lichess exports
		rows = append(rows, pairs[i]...)
	}
	mine := map[string]Game{}
	for _, g := range Build(rows) {
		if g.PlayerKey == "a" {
			mine[g.GameID] = g
		}
	}
	return mine
}

func TestSessionsAndStreaks(t *testing.T) {
	const normal = "Normal"
	games := build(
		pair("g1", 0, 60, 0, normal),                   // ends at 60
		pair("g2", 60+1799, 60, 0, normal),             // one second short of a new session; ends at 1919
		pair("g3", 1919+1800, 60, 0, normal),           // exactly 30 minutes; ends at 3779
		pair("g4", 3784, 15, 0, normal),                // ultrabullet loss; ends at 3844
		pair("g5", 3844-61, 60, 0, normal),             // sorted before g4: starts at 3783
		pair("g6", 3900, 60, 0.5, normal),              // ends at 3960
		pair("g7", 3970, 60, 0, "Rules infraction"),    // excluded; ends at 4030
		pair("g8", 4040, 60, 1, normal),                // previous kept game is g6
		pair("g9", 4100-61, 60, 1, "Rules infraction"), // starts 4039, before g8; a winner's row stays
	)
	if _, ok := games["g7"]; ok {
		t.Error("a rules-infraction loss was kept")
	}
	gap := func(v float64) *float64 { return &v }
	for _, w := range []struct {
		id, session   string
		index, streak int
		gap           *float64
		overlap       bool
	}{
		{"g1", "g1", 1, 0, nil, false},
		{"g2", "g1", 2, 1, gap(1799), false},
		{"g3", "g3", 1, 0, gap(1800), false}, // the streak does not cross a session
		{"g5", "g3", 2, 1, gap(4), false},
		{"g4", "g3", 3, 2, gap(-59), false}, // started 59 s before g5's estimated end
		{"g6", "g3", 4, 3, gap(56), false},  // the ultrabullet loss counts in the streak
		{"g9", "g3", 5, 0, gap(79), false},  // a draw ended it
		{"g8", "g3", 6, 0, gap(-59), false},
	} {
		g, ok := games[w.id]
		if !ok {
			t.Errorf("%s missing", w.id)
			continue
		}
		if g.SessionID != "a:"+w.session || g.GameIndex != w.index || g.Streak != w.streak || g.Overlap != w.overlap {
			t.Errorf("%s = session %s index %d streak %d overlap %t; want %+v", w.id, g.SessionID, g.GameIndex, g.Streak, g.Overlap, w)
		}
		if (g.RequeueGapS == nil) != (w.gap == nil) || (w.gap != nil && *g.RequeueGapS != *w.gap) {
			t.Errorf("%s gap differs from %v", w.id, w.gap)
		}
	}
	if g := games["g8"]; g.Expected != 0.5 || g.Residual != 0.5 {
		t.Errorf("g8 expected %v residual %v, want 0.5 and 0.5", g.Expected, g.Residual)
	}
}

func TestOverlap(t *testing.T) {
	// g1 ends at 60. A start at 0 is a gap of -60: at the limit, not past it.
	at := build(pair("g1", 0, 60, 0, "Normal"), pair("g2", 0, 60, 0, "Normal"))
	if g := at["g2"]; *g.RequeueGapS != -60 || g.Overlap {
		t.Errorf("gap %v overlap %t, want -60 and false", *g.RequeueGapS, g.Overlap)
	}
	long := pair("g1", 0, 60, 0, "Normal")
	for i := range long {
		long[i].IncrementSeconds = 1 // 30 moves each: ends at 120
	}
	past := build(long, pair("g2", 59, 60, 0, "Normal"))
	if g := past["g2"]; *g.RequeueGapS != -61 || !g.Overlap || g.GameIndex != 2 || g.Streak != 1 {
		t.Errorf("past the limit: %+v", g)
	}
}

func cellOf(t *testing.T, cells []Cell, speed, dimension, band string) Cell {
	t.Helper()
	for _, c := range cells {
		if c.SpeedClass == speed && c.Dimension == dimension && c.Band == band {
			return c
		}
	}
	t.Fatalf("no cell %s %s %s", speed, dimension, band)
	return Cell{}
}

func TestCells(t *testing.T) {
	g := func(speed string, streak int, gap *float64, residual float64) Game {
		return Game{PlayerKey: "a", SpeedClass: speed, Streak: streak, RequeueGapS: gap, Residual: residual, Overlap: gap != nil && *gap < OverlapS}
	}
	s := func(v float64) *float64 { return &v }
	games := []Game{
		g(Bullet, 0, nil, 0.2), g(Bullet, 0, s(1800), 0.4), g(Bullet, 1, s(9.9), -0.5), g(Bullet, 3, s(10), -0.5),
		g(Bullet, 7, s(1799), 0.5), g(Bullet, 2, s(-61), 0.1), g(Bullet, 2, s(-60), 0.3),
		g(UltraBullet, 0, nil, 1), g(Rapid, 0, nil, 1), g(Classical, 0, nil, 1),
		{PlayerKey: "someone-else", SpeedClass: Bullet, Residual: 1},
	}
	cells := Cells(games, "a")
	if want := 2 * (len(StreakBands) + len(GapBands) + 1); len(cells) != want {
		t.Fatalf("%d cells, want %d", len(cells), want)
	}
	for _, c := range cells {
		if c.SpeedClass != Bullet && c.SpeedClass != Blitz {
			t.Errorf("%s has a cell", c.SpeedClass)
		}
		if c.SpeedClass == Blitz && c.Games != 0 {
			t.Errorf("blitz cell %s has %d games, want 0", c.Band, c.Games)
		}
	}
	for _, w := range []struct {
		dimension, band string
		games           int
		mean            float64
	}{
		{ByStreak, "0", 2, 0.3}, {ByStreak, "1", 1, -0.5}, {ByStreak, "2", 2, 0.2}, {ByStreak, "3+", 2, 0},
		{ByGap, GapNew, 2, 0.3}, {ByGap, GapFast, 2, -0.1}, {ByGap, GapSession, 2, 0}, {ByGap, GapOverlap, 1, 0.1},
	} {
		c := cellOf(t, cells, Bullet, w.dimension, w.band)
		if c.Games != w.games || math.Abs(c.Mean-w.mean) > 1e-12 || c.Variance != maxVariance {
			t.Errorf("%s %s = %+v, want %d games, mean %v, the variance cap", w.dimension, w.band, c, w.games, w.mean)
		}
	}

	var ten []Game // residuals 0.5 and -0.5 alternating: sum of squares 2.5, over 9
	for i := range 10 {
		ten = append(ten, g(Blitz, 0, s(5), 0.5-float64(i%2)))
	}
	if c := cellOf(t, Cells(ten, "a"), Blitz, ByStreak, "0"); math.Abs(c.Variance-2.5/9) > 1e-12 {
		t.Errorf("variance = %v, want 2.5/9", c.Variance)
	}
}

func TestShrink(t *testing.T) {
	const s2 = 0.16
	for _, tt := range []struct {
		name  string
		cell  Cell
		prior *Prior
		want  Estimate
	}{
		{"no games returns mu", Cell{Variance: s2}, &Prior{Mu: -0.02, Tau2: 0.0025}, Estimate{true, true, -0.02, -0.02 - 1.96*0.05, -0.02 + 1.96*0.05}},
		{"tau2 = 0 returns mu", Cell{Games: 50, Mean: 0.3, Variance: s2}, &Prior{Mu: -0.02}, Estimate{true, true, -0.02, -0.02, -0.02}},
		// n/s2 = 400 and 1/tau2 = 400: halfway between, variance 1/800.
		{"equal weights", Cell{Games: 64, Mean: 0.1, Variance: s2}, &Prior{Mu: -0.02, Tau2: 0.0025}, Estimate{true, true, 0.04, 0.04 - 1.96*math.Sqrt(1.0/800), 0.04 + 1.96*math.Sqrt(1.0/800)}},
		// n/s2 = 100 and 1/tau2 = 400: one fifth of the way from mu to the mean.
		{"few games lean on the cohort", Cell{Games: 16, Mean: 0.08, Variance: s2}, &Prior{Mu: -0.02, Tau2: 0.0025}, Estimate{true, true, 0, -1.96 * math.Sqrt(1.0/500), 1.96 * math.Sqrt(1.0/500)}},
		// Standard error sqrt(0.16/64) = 0.05.
		{"no cohort row returns the raw mean", Cell{Games: 64, Mean: 0.1, Variance: s2}, nil, Estimate{true, false, 0.1, 0.1 - 1.96*0.05, 0.1 + 1.96*0.05}},
		{"no cohort row and no games", Cell{Variance: s2}, nil, Estimate{}},
	} {
		got := Shrink(tt.cell, tt.prior)
		near := func(a, b float64) bool { return math.Abs(a-b) < 1e-12 }
		if got.Known != tt.want.Known || got.Shrunk != tt.want.Shrunk || !near(got.Value, tt.want.Value) || !near(got.Low, tt.want.Low) || !near(got.High, tt.want.High) {
			t.Errorf("%s = %+v, want %+v", tt.name, got, tt.want)
		}
	}
}
