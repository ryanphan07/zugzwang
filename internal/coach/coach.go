// Package coach turns a player's scored games into the numbers of the session
// page: the actual score next to the score the ratings predicted. It gives no
// advice and has no threshold (docs/analysis-plan.md, "If H1 and H2 fail").
package coach

import "math"

// MinLongRun is the fewest games the longer run is compared over.
const MinLongRun = 10

// Point is one scored game.
type Point struct {
	Score        float64 // 1, 0.5 or 0
	Expected     float64 // from the two pre-game ratings
	StreakBefore int     // losses in a row before the game, in its session
}

// Session is what a session's games add up to.
type Session struct {
	Games     int
	Actual    float64
	Predicted float64
	// LosingRun is the losses in a row the session ends on.
	LosingRun int
	// Chance is the product of 1 - expected over the run's games. A game is lost
	// with probability at most 1 - expected (the expectation counts draws as
	// half), so it bounds how often games picked in advance are all lost. It is
	// 1 with no run.
	Chance float64
	// RunOver reports that the last game was won or drawn after 2 or more losses.
	RunOver bool
}

// Summarize takes one session's games in time order.
func Summarize(points []Point) Session {
	s := Session{Games: len(points), Chance: 1}
	for _, p := range points {
		s.Actual += p.Score
		s.Predicted += p.Expected
	}
	if len(points) == 0 {
		return s
	}
	last := points[len(points)-1]
	if last.Score > 0 {
		s.RunOver = last.StreakBefore >= 2
		return s
	}
	for i := len(points) - 1; i >= 0 && points[i].Score == 0; i-- {
		s.LosingRun++
		s.Chance *= 1 - points[i].Expected
	}
	return s
}

// Long is the comparison over many games.
type Long struct {
	Games     int
	TooFew    bool // below MinLongRun; the other numbers are zero
	Actual    float64
	Predicted float64
	// Range is 1.96 standard deviations of the total score if every game were
	// independent with the variance expected x (1 - expected). Draws make the
	// real variance smaller, so the range errs wide.
	Range float64
}

// Compare takes the number of games and the sums over them of score, expected
// and expected x (1 - expected).
func Compare(games int, score, expected, variance float64) Long {
	if games < MinLongRun {
		return Long{Games: games, TooFew: true}
	}
	return Long{Games: games, Actual: score, Predicted: expected, Range: 1.96 * math.Sqrt(variance)}
}
