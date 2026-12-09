package labels

import (
	"math"
	"slices"
	"testing"

	_ "github.com/ryanphan07/zugzwang/internal/testflag"
	"github.com/ryanphan07/zugzwang/internal/uci"
)

func TestWinPct(t *testing.T) {
	cp := func(n int) uci.Score { return uci.Score{CP: n} }
	mate := func(n int) uci.Score { return uci.Score{IsMate: true, Mate: n} }
	at1000 := 50 + 50*(2/(1+math.Exp(-0.00368208*1000))-1)
	tests := []struct {
		name string
		s    uci.Score
		want float64
	}{
		{"cp 0", cp(0), 50},
		{"cp 1000", cp(1000), at1000},
		{"clamp edge", cp(1001), at1000},
		{"clamp edge below", cp(-1001), 100 - at1000},
		{"clamped above", cp(2500), at1000},
		{"cp -1000", cp(-1000), 100 - at1000},
		{"clamped below", cp(-2500), 100 - at1000},
		{"mate for", mate(3), 100},
		{"mated", mate(-2), 0},
	}
	for _, tc := range tests {
		if got := WinPct(tc.s); math.Abs(got-tc.want) > 1e-12 {
			t.Errorf("%s: WinPct = %v, want %v", tc.name, got, tc.want)
		}
	}
	if at1000 < 97.5 || at1000 > 97.6 {
		t.Errorf("cp 1000 gives %v; Lichess's curve gives about 97.55", at1000)
	}
}

func TestWindow(t *testing.T) {
	tests := []struct {
		name       string
		plies      int
		loserWhite bool
		first      int
		ok         bool
	}{
		{"black never moved", 1, false, 0, false},
		{"white moved once", 1, true, 0, true},
		{"short game, black", 7, false, 1, true},    // 3 black moves: all of them
		{"exactly 20, white", 40, true, 0, true},    // 20 white moves
		{"exactly 20, black", 40, false, 1, true},   // 20 black moves
		{"long game, white", 50, true, 10, true},    // white's last 20: plies 10..48
		{"long game, black", 50, false, 11, true},   // black's last 20: plies 11..49
		{"white moved last", 51, true, 12, true},    // 26 white moves, last 20 from ply 12
		{"black lost on move", 52, false, 13, true}, // 26 black moves, last 20 from ply 13
	}
	for _, tc := range tests {
		first, ok := Window(tc.plies, tc.loserWhite)
		if first != tc.first || ok != tc.ok {
			t.Errorf("%s: Window(%d, %v) = %d, %v; want %d, %v", tc.name, tc.plies, tc.loserWhite, first, ok, tc.first, tc.ok)
		}
	}
}

func TestReplay(t *testing.T) {
	tests := []struct {
		name  string
		san   string
		uci   []string
		end   End
		check func(t *testing.T, g Game)
	}{
		{"castling both ways", "e4 e5 Nf3 Nc6 Bc4 Bc5 O-O d6 d3 Bg4 Nc3 Qd7 Be3 O-O-O",
			[]string{"e2e4", "e7e5", "g1f3", "b8c6", "f1c4", "f8c5", "e1g1", "d7d6", "d2d3", "c8g4", "b1c3", "d8d7", "c1e3", "e8c8"}, Ongoing, nil},
		{"en passant", "e4 Nf6 e5 d5 exd6", []string{"e2e4", "g8f6", "e4e5", "d7d5", "e5d6"}, Ongoing, nil},
		{"promotion to a second queen", "a4 b5 axb5 a6 bxa6 Bb7 axb7 Nc6 bxa8=Q+",
			[]string{"a2a4", "b7b5", "a4b5", "a7a6", "b5a6", "c8b7", "a6b7", "b8c6", "b7a8q"}, Ongoing,
			func(t *testing.T, g Game) {
				if p := g.Plies[8]; p.Promo != 'q' || p.QueensBefore != 1 {
					t.Errorf("last ply = %+v, want a queen promotion with 1 queen before", p)
				}
				if p := g.Plies[7]; p.Promo != 0 || p.QueensBefore != 1 {
					t.Errorf("black's ply = %+v, want no promotion and 1 black queen", p)
				}
			}},
		{"underpromotion", "a4 b5 axb5 a6 bxa6 Bb7 axb7 Nc6 bxa8=N",
			[]string{"a2a4", "b7b5", "a4b5", "a7a6", "b5a6", "c8b7", "a6b7", "b8c6", "b7a8n"}, Ongoing,
			func(t *testing.T, g Game) {
				if p := g.Plies[8]; p.Promo != 'n' {
					t.Errorf("last ply = %+v, want a knight promotion", p)
				}
			}},
		{"checkmate", "f3 e5 g4 Qh4#", []string{"f2f3", "e7e5", "g2g4", "d8h4"}, Checkmate, nil},
		{"stalemate", "e3 a5 Qh5 Ra6 Qxa5 h5 h4 Rah6 Qxc7 f6 Qxd7+ Kf7 Qxb7 Qd3 Qxb8 Qh7 Qxc8 Kg6 Qe6",
			nil, Stalemate, nil},
	}
	for _, tc := range tests {
		g, err := Replay(tc.san)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if tc.uci != nil && !slices.Equal(g.UCI(len(g.Plies)), tc.uci) {
			t.Errorf("%s: UCI = %v, want %v", tc.name, g.UCI(len(g.Plies)), tc.uci)
		}
		if g.End != tc.end {
			t.Errorf("%s: End = %v, want %v", tc.name, g.End, tc.end)
		}
		if tc.check != nil {
			tc.check(t, g)
		}
	}
	if _, err := Replay("e4 e5 Ke3 Ke6 Kd5"); err == nil {
		t.Error("illegal move: want an error")
	}
}

// game returns n quiet plies; Classify reads only Promo and QueensBefore.
func game(n int) Game { return Game{Plies: make([]Ply, n)} }

// evals gives every position win chance w for the side to move.
func evals(n int, w float64) []Eval {
	out := make([]Eval, n)
	for i := range out {
		out[i].Win = w
	}
	return out
}

func TestClassifyBlunderEdge(t *testing.T) {
	for _, tc := range []struct {
		before  float64
		blunder bool
	}{{80, true}, {79.99, false}} {
		// White loses; white moves at ply 0 and black at ply 1. W_loser goes
		// from tc.before to 100 - 50.
		ev := []Eval{{Win: tc.before}, {Win: 50}, {Win: 50}}
		l := Classify(game(2), true, 0, ev)
		if l.Blunder != tc.blunder || math.Abs(l.MaxDrop-(tc.before-50)) > 1e-12 {
			t.Errorf("before %v: %+v, want blunder %v", tc.before, l, tc.blunder)
		}
	}
	// The largest drop is stored, and a gain is a negative drop.
	ev := []Eval{{Win: 50}, {Win: 40}, {Win: 60}, {Win: 45}, {Win: 50}}
	if l := Classify(game(4), true, 0, ev); l.MaxDrop != 5 || l.Blunder {
		t.Errorf("drops -10 and 5: %+v", l)
	}
}

func TestClassifyMateMovesEdge(t *testing.T) {
	// White loses after 20 moves each: black (the winner) moves at odd plies.
	for _, tc := range []struct {
		mates       int
		humiliation bool
	}{{9, false}, {10, true}} {
		ev := evals(41, 50)
		for i, k := 0, 39; i < tc.mates; i, k = i+1, k-2 {
			ev[k] = Eval{Win: 100, Mates: true}
		}
		l := Classify(game(40), true, 0, ev)
		if l.MateMoves != tc.mates || l.Humiliation != tc.humiliation {
			t.Errorf("%d mate moves: %+v, want humiliation %v", tc.mates, l, tc.humiliation)
		}
	}
	// A mate score with the loser to move is not the winner's.
	ev := evals(41, 50)
	for k := 0; k < 40; k += 2 {
		ev[k] = Eval{Win: 100, Mates: true}
	}
	if l := Classify(game(40), true, 0, ev); l.MateMoves != 0 {
		t.Errorf("loser's mate scores counted: %+v", l)
	}
}

func TestClassifyPromotion(t *testing.T) {
	tests := []struct {
		name   string
		promo  byte
		queens int
		win    float64
		extra  bool
	}{
		{"extra queen", 'q', 1, 95, true},
		{"first queen", 'q', 0, 95, false},
		{"knight", 'n', 0, 95, true},
		{"bishop", 'b', 1, 95, true},
		{"rook", 'r', 0, 95, true},
		{"underpromotion at 90", 'n', 0, 90, true},
		{"underpromotion at 89.9", 'n', 0, 89.9, false},
		{"extra queen at 89.9", 'q', 2, 89.9, false},
	}
	for _, tc := range tests {
		// Black loses; white's promotion is ply 2, inside the window (first 1).
		g := game(4)
		g.Plies[2] = Ply{Promo: tc.promo, QueensBefore: tc.queens}
		ev := evals(4, 50)        // positions 1..4
		ev[1] = Eval{Win: tc.win} // position 2: the winner is to move
		l := Classify(g, false, 1, ev)
		if l.ExtraPromotion != tc.extra || l.Humiliation != tc.extra {
			t.Errorf("%s: %+v, want extra promotion %v", tc.name, l, tc.extra)
		}
	}
	// A promotion before the window does not count.
	g := game(4)
	g.Plies[0] = Ply{Promo: 'n'}
	if l := Classify(g, false, 1, evals(4, 99)); l.ExtraPromotion {
		t.Errorf("promotion before the window counted: %+v", l)
	}
}

func TestEvalsFinalPosition(t *testing.T) {
	mated, err := Replay("f3 e5 g4 Qh4#")
	if err != nil {
		t.Fatal(err)
	}
	first, _ := Window(4, true)
	if n := EnginePositions(mated, first); n != 4 {
		t.Fatalf("checkmate: %d engine positions, want 4 (the mate is scored without the engine)", n)
	}
	scores := []uci.Score{{CP: 0}, {CP: 40}, {CP: -50}, {IsMate: true, Mate: 1}}
	ev := Evals(mated, first, scores)
	if len(ev) != 5 || ev[4] != (Eval{Win: 0}) {
		t.Fatalf("checkmate evals = %+v, want the mated side at 0 last", ev)
	}
	l := Classify(mated, true, first, ev)
	if !l.Blunder || l.MateMoves != 1 || l.Humiliation {
		t.Errorf("fool's mate: %+v, want a blunder (g4 drops to 0) and 1 mate move", l)
	}
	if want := WinPct(uci.Score{CP: -50}); math.Abs(l.MaxDrop-want) > 1e-12 {
		t.Errorf("MaxDrop = %v, want %v", l.MaxDrop, want)
	}

	stale, err := Replay("e3 a5 Qh5 Ra6 Qxa5 h5 h4 Rah6 Qxc7 f6 Qxd7+ Kf7 Qxb7 Qd3 Qxb8 Qh7 Qxc8 Kg6 Qe6")
	if err != nil {
		t.Fatal(err)
	}
	first, _ = Window(19, false)
	n := EnginePositions(stale, first)
	if n != 19-first {
		t.Fatalf("stalemate: %d engine positions, want %d", n, 19-first)
	}
	ev = Evals(stale, first, make([]uci.Score, n))
	if ev[len(ev)-1] != (Eval{Win: 50}) {
		t.Errorf("stalemate scored %+v, want 50", ev[len(ev)-1])
	}
}
