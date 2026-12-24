package coach

import (
	"math"
	"testing"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestSummarize(t *testing.T) {
	three := []Point{{0, 0.47125, 0}, {0, 0.5, 1}, {0, 0.52157, 2}}
	chance := (1 - 0.47125) * 0.5 * (1 - 0.52157)
	tests := []struct {
		name   string
		points []Point
		want   Session
	}{
		{"no games", nil, Session{Chance: 1}},
		{"one loss", []Point{{0, 0.6, 0}}, Session{Games: 1, Predicted: 0.6, LosingRun: 1, Chance: 0.4}},
		{"three losses", three, Session{Games: 3, Predicted: 1.49282, LosingRun: 3, Chance: chance}},
		{"a win after them", append(three[:3:3], Point{1, 0.5, 3}), Session{Games: 4, Actual: 1, Predicted: 1.99282, Chance: 1, RunOver: true}},
		{"a draw ends a run", []Point{{0, 0.5, 0}, {0, 0.5, 1}, {0.5, 0.5, 2}}, Session{Games: 3, Actual: 0.5, Predicted: 1.5, Chance: 1, RunOver: true}},
		{"a win after one loss", []Point{{0, 0.5, 0}, {1, 0.5, 1}}, Session{Games: 2, Actual: 1, Predicted: 1, Chance: 1}},
		{"only the last run counts", []Point{{0, 0.5, 0}, {1, 0.5, 1}, {0, 0.25, 0}}, Session{Games: 3, Actual: 1, Predicted: 1.25, LosingRun: 1, Chance: 0.75}},
	}
	for _, tc := range tests {
		got := Summarize(tc.points)
		if got.Games != tc.want.Games || got.LosingRun != tc.want.LosingRun || got.RunOver != tc.want.RunOver ||
			!near(got.Actual, tc.want.Actual) || !near(got.Predicted, tc.want.Predicted) || !near(got.Chance, tc.want.Chance) {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}
	got := Summarize(three)
	if math.Round(got.Predicted*100) != 149 || math.Round(1/got.Chance) != 8 {
		t.Errorf("three losses: predicted %.4f, 1 in %.2f; want 1.49 and about 1 in 8", got.Predicted, 1/got.Chance)
	}
}

func TestCompare(t *testing.T) {
	for _, tc := range []struct {
		name  string
		games int
		want  Long
	}{
		{"no games", 0, Long{TooFew: true}},
		{"9 games", 9, Long{Games: 9, TooFew: true}},
		{"10 games", 10, Long{Games: 10, Actual: 4, Predicted: 5, Range: 1.96 * math.Sqrt(2.5)}},
	} {
		if got := Compare(tc.games, 4, 5, 2.5); got != tc.want {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}
}
