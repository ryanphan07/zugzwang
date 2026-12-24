package tilt

// What the profile's numbers say when the truth is known. Seasons of synthetic
// players go through Build and Cells, the code the site runs. No real data: the
// model and constants are those of spark/tests/no_tilt_sim.py, and every one is
// an assumption, not a measurement.
//
//	ZZ_SIM_REPORT=1 go test -count=1 -run TestProfileBiasReport -v ./internal/tilt

import (
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ryanphan07/zugzwang/internal/features"
)

const (
	simSeed        = 20261222
	simStrength    = 1500.0 // every player's true strength, the same all season
	simRatingStep  = 11.6   // Elo K: a loss to an equal opponent costs 5.8 points
	simOpponentSD  = 40.0   // opponents' ratings around the player's own
	simKeepPlaying = 0.73   // chance of another game in a session, whatever the result
	simWarmup      = 50     // sessions played before the season and not recorded

	simSessions      = 240
	simShortSessions = 40
	simSuitePlayers  = 400
	simReportPlayers = 4000

	simGameS, simGapS, simBreakS = 120, 60, 7200
	simStartS                    = 1_790_812_800 // 2026-10-01 00:00 UTC

	simMinGames = 10 // a player counts in a band with this many games there and in band "0"
)

type simWorld struct {
	name       string
	sessions   int
	ratingStep float64
	formSD     float64 // rating points; one draw per session, unrelated to results
	drop       float64 // true loss of expected score
	dropFrom   int     // the drop applies after at least this many losses in a row
}

// truth is the real change in expected score in one of StreakBands.
func (w simWorld) truth(band int) float64 {
	if w.drop > 0 && band >= w.dropFrom {
		return -w.drop
	}
	return 0
}

var noTilt = simWorld{name: "no tilt", sessions: simSessions, ratingStep: simRatingStep}

func simWorlds() []simWorld {
	with := func(name string, change func(*simWorld)) simWorld {
		w := noTilt
		w.name = name
		change(&w)
		return w
	}
	return []simWorld{
		noTilt,
		with("no tilt, short histories", func(w *simWorld) { w.sessions = simShortSessions }),
		with("no tilt, ratings never move", func(w *simWorld) { w.ratingStep = 0 }),
		with("no tilt, form sd 25", func(w *simWorld) { w.formSD = 25 }),
		with("no tilt, form sd 50", func(w *simWorld) { w.formSD = 50 }),
		with("true drop of 0.05 after any loss", func(w *simWorld) { w.drop, w.dropFrom = 0.05, 1 }),
		with("true drop of 0.05 after two or more losses", func(w *simWorld) { w.drop, w.dropFrom = 0.05, 2 }),
	}
}

// simGame is one recorded game as the simulator saw it.
type simGame struct {
	startS        int64
	rating        int32 // the player's, before this game
	sessionRating int32 // the player's, at the start of the session
	opponent      int32
	score         float64
	streak        int // losses in a row before this game in this session
}

// simSeason plays one player's season. Every world draws the same random numbers
// in the same order, so worlds differ only in their rules.
func simSeason(w simWorld, player int) []simGame {
	rng := rand.New(rand.NewPCG(simSeed, uint64(player)))
	rating, now := simStrength, int64(simStartS)
	var games []simGame
	for s := -simWarmup; s < w.sessions; s++ {
		form := rng.NormFloat64() * w.formSD
		sessionRating := int32(math.Round(rating))
		for streak, playing := 0, true; playing; {
			shown := int32(math.Round(rating))
			opponent := int32(math.Round(rating + rng.NormFloat64()*simOpponentSD))
			// ExpectedScore takes whole ratings, and the true strength plus form is not one.
			p := 1 / (1 + math.Pow(10, (float64(opponent)-simStrength-form)/400))
			if w.drop > 0 && streak >= w.dropFrom {
				p -= w.drop
			}
			var score float64
			if rng.Float64() < p {
				score = 1
			}
			if s >= 0 {
				games = append(games, simGame{now, shown, sessionRating, opponent, score, streak})
			}
			rating += w.ratingStep * (score - ExpectedScore(shown, opponent))
			if score > 0 {
				streak = 0
			} else {
				streak++
			}
			playing = rng.Float64() < simKeepPlaying
			now += simGameS + simGapS
		}
		now += simBreakS
	}
	return games
}

// simPlayer is one player's blitz streak cells, one per StreakBands. a is the
// page's number. c is the same with expected scores from the rating at the start
// of the session.
type simPlayer struct {
	games [4]int
	a, c  [4]float64
}

// simRows is the season as the parser's rows: 3+0 blitz, the player's own row
// only, its clock carrying the whole game's length.
func simRows(season []simGame, atSessionStart bool) []features.Row {
	clockStart, clockEnd := int32(180), int32(180-simGameS)
	rows := make([]features.Row, len(season))
	for i, g := range season {
		rating := g.rating
		if atSessionStart {
			rating = g.sessionRating
		}
		rows[i] = features.Row{
			GameID: strconv.Itoa(i), Color: "white", PlayerKey: "p", UTCStart: time.Unix(g.startS, 0),
			BaseSeconds: 180, Rating: rating, OpponentRating: g.opponent, Score: g.score,
			Termination: "Normal", Plies: 60, ClockStartS: &clockStart, ClockEndS: &clockEnd,
		}
	}
	return rows
}

// simStreakCells picks the blitz losing-streak cells, in StreakBands order.
func simStreakCells(games []Game) []Cell {
	var cells []Cell
	for _, c := range Cells(games, "p") {
		if c.SpeedClass == Blitz && c.Dimension == ByStreak {
			cells = append(cells, c)
		}
	}
	return cells
}

func simMeasure(t *testing.T, season []simGame) simPlayer {
	games := Build(simRows(season, false))
	// The simulator's streaks decide where a drop applies, so they must be the site's.
	for i := range games {
		if games[i].Streak != season[i].streak {
			t.Errorf("game %d: streak %d, the simulator's %d", i, games[i].Streak, season[i].streak)
			break
		}
	}
	var p simPlayer
	for band, c := range simStreakCells(games) {
		p.games[band], p.a[band] = c.Games, c.Mean
	}
	for band, c := range simStreakCells(Build(simRows(season, true))) {
		p.c[band] = c.Mean
	}
	return p
}

// simRun plays a world's players on every CPU. The result is in player order, so
// it does not depend on which player finishes first.
func simRun(t *testing.T, w simWorld, players int) []simPlayer {
	out := make([]simPlayer, players)
	var next atomic.Int64
	var wg sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for t.Context().Err() == nil {
				p := int(next.Add(1)) - 1
				if p >= players {
					return
				}
				out[p] = simMeasure(t, simSeason(w, p))
			}
		}()
	}
	wg.Wait()
	return out
}

type simStat struct {
	mean, se float64
	players  int
}

// simAverage is measures A, B (A minus the player's own band "0") and C in one
// band, each averaged over the players with enough games to be counted.
func simAverage(players []simPlayer, band int) (a, b, c simStat) {
	var as, bs, cs []float64
	for _, p := range players {
		if p.games[band] < simMinGames || p.games[0] < simMinGames {
			continue
		}
		as, bs, cs = append(as, p.a[band]), append(bs, p.a[band]-p.a[0]), append(cs, p.c[band])
	}
	stat := func(xs []float64) simStat {
		m, n := mean(xs), float64(len(xs))
		var ss float64
		for _, x := range xs {
			ss += (x - m) * (x - m)
		}
		return simStat{m, math.Sqrt(ss / (n - 1) / n), len(xs)}
	}
	return stat(as), stat(bs), stat(cs)
}

// One player, two sessions. Ratings 400 apart give expected scores of 1/11 and
// 10/11, so every mean can be worked out by hand.
func TestProfileMeasuresByHand(t *testing.T) {
	const start = simStartS
	season := []simGame{
		// startS, rating, sessionRating, opponent, score, streak
		{start, 1500, 1500, 1500, 0, 0},        // expected 1/2: -1/2
		{start + 180, 1100, 1500, 1500, 1, 1},  // expected 1/11: +10/11; from 1500: +1/2
		{start + 7380, 1500, 1500, 1500, 0, 0}, // expected 1/2: -1/2
		{start + 7560, 1100, 1500, 1500, 0, 1}, // expected 1/11: -1/11; from 1500: -1/2
		{start + 7740, 1500, 1500, 1900, 1, 2}, // expected 1/11: +10/11
	}
	got := simMeasure(t, season)
	want := simPlayer{
		games: [4]int{2, 2, 1, 0},
		a:     [4]float64{-0.5, (10.0/11 - 1.0/11) / 2, 10.0 / 11, 0},
		c:     [4]float64{-0.5, 0, 10.0 / 11, 0},
	}
	if got.games != want.games {
		t.Fatalf("games by band = %v, want %v", got.games, want.games)
	}
	for band := range StreakBands {
		if math.Abs(got.a[band]-want.a[band]) > 1e-12 || math.Abs(got.c[band]-want.c[band]) > 1e-12 {
			t.Errorf("band %s: A %v C %v, want %v and %v", StreakBands[band], got.a[band], got.c[band], want.a[band], want.c[band])
		}
	}
}

// Players whose strength never changes look better than predicted after three or
// more losses. Their rating has fallen and they have not; a player's own mean
// over a number of games that depends on results leans the same way.
func TestProfileFlattersGamesAfterLosses(t *testing.T) {
	a, _, _ := simAverage(simRun(t, noTilt, simSuitePlayers), 3)
	t.Logf("simulation, not data: no tilt, A after 3+ losses %+.4f, se %.4f, players %d", a.mean, a.se, a.players)
	if !(a.mean > 3*a.se) {
		t.Errorf("A after 3+ losses = %+.4f, se %.4f: not above 3 standard errors", a.mean, a.se)
	}
}

// The page's numbers are the recorded ones. Running the two worlds again takes
// more than 30 s under -race, so this reads the METRICS rows of
// TestProfileBiasReport, which are in docs/pending until they are folded into
// METRICS.md. A change to the simulator shows only after new rows are added.
func TestProfileNoteMatchesRecordedSimulation(t *testing.T) {
	paths, err := filepath.Glob("../../docs/pending/*.md")
	if err != nil {
		t.Fatal(err)
	}
	var docs []byte
	// METRICS.md last: its rows are the newer ones.
	for _, path := range append(paths, "../../METRICS.md") {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		docs = append(docs, b...)
	}
	for _, tc := range []struct {
		world, page string
		sign        float64
	}{
		{"true drop of 0.05 after any loss", SimShownDrop, -1},
		{"no tilt", SimShownNoDrop, 1},
	} {
		row := regexp.MustCompile(`(?m)^\| Simulation, not data: profile bias: ` + regexp.QuoteMeta(tc.world) + `: band 3\+ \| A ([+-][0-9.]+) `)
		rows := row.FindAllSubmatch(docs, -1)
		if len(rows) == 0 {
			t.Fatalf("%s: no recorded row", tc.world)
		}
		v, err := strconv.ParseFloat(string(rows[len(rows)-1][1]), 64)
		if err != nil {
			t.Fatal(err)
		}
		if got := fmt.Sprintf("%.1f", tc.sign*v*100); got != tc.page {
			t.Errorf("%s: the page says %s, the recorded simulation %s", tc.world, tc.page, got)
		}
	}
	if drop := fmt.Sprintf("%.0f", simWorlds()[5].drop*100); drop != SimDrop {
		t.Errorf("the page says a drop of %s, the simulation used %s", SimDrop, drop)
	}
}

func TestProfileBiasReport(t *testing.T) {
	if os.Getenv("ZZ_SIM_REPORT") == "" {
		t.Skip("the full simulation, run by hand with ZZ_SIM_REPORT=1")
	}
	fmt.Printf("simulation, not data: players=%d seed=%d min_games=%d\n", simReportPlayers, simSeed, simMinGames)
	for _, w := range simWorlds() {
		players := simRun(t, w, simReportPlayers)
		for band, name := range StreakBands {
			a, b, c := simAverage(players, band)
			for i, s := range []simStat{a, b, c} {
				truth := ""
				if w.drop > 0 {
					truth = fmt.Sprintf(" | true %+.4f", w.truth(band))
				}
				fmt.Printf("%s | sessions %d | band %s | %c | %+.4f | se %.4f | players %d%s\n",
					w.name, w.sessions, name, "ABC"[i], s.mean, s.se, s.players, truth)
			}
			// With ratings that never move, A has nothing to be biased by.
			if w.ratingStep == 0 && band == 1 && math.Abs(a.mean) > 3*a.se {
				t.Errorf("%s, band 1: A = %+.4f, se %.4f: the simulator adds a bias of its own", w.name, a.mean, a.se)
			}
		}
	}
}
