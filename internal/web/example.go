package web

import (
	"math"
	"time"

	"github.com/ryanphan07/zugzwang/internal/coach"
	"github.com/ryanphan07/zugzwang/internal/tilt"
)

// exampleView is templates/example.html's numbers. The player is invented: a
// visitor without a Lichess account sees what the two signed-in pages show.
type exampleView struct {
	Games             int
	Actual, Predicted string
	LosingRun, OneIn  int
	Profile           section
}

// example is built once, at start: it is the same for everyone and reads no
// database. The session is three lost games.
func example() exampleView {
	points := []coach.Point{{Expected: 0.47125}, {Expected: 0.5, StreakBefore: 1}, {Expected: 0.52157, StreakBefore: 2}}
	now := coach.Summarize(points)

	cell := func(dimension, band string, games int, mean float64) tilt.Cell {
		return tilt.Cell{SpeedClass: tilt.Blitz, Dimension: dimension, Band: band, Games: games, Mean: mean, Variance: 0.22}
	}
	var profile section
	profile.fill([]tilt.Cell{
		cell(tilt.ByStreak, "0", 412, 0.012),
		cell(tilt.ByStreak, "1", 188, -0.008),
		cell(tilt.ByStreak, "2", 81, -0.021),
		cell(tilt.ByStreak, "3+", 53, -0.034),
		cell(tilt.ByGap, tilt.GapFast, 121, -0.031),
		cell(tilt.ByGap, tilt.GapSession, 402, 0.004),
		cell(tilt.ByGap, tilt.GapNew, 211, 0.009),
	}, time.Time{})
	// fill makes a table for every speed; the invented player plays only blitz.
	played := profile.Speeds[:0]
	for _, v := range profile.Speeds {
		if v.Games > 0 {
			played = append(played, v)
		}
	}
	profile.Speeds = played

	return exampleView{
		Games: now.Games, Actual: score(now.Actual), Predicted: predicted(now.Predicted),
		LosingRun: now.LosingRun, OneIn: int(math.Round(1 / now.Chance)),
		Profile: profile,
	}
}
