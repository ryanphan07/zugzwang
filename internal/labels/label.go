// Package labels labels losses as blunder and/or humiliation with engine
// scores over the last 20 moves before the loss, exactly as the analysis plan's
// engine rules say (D59). The rules are pure functions; Dir runs the engine.
package labels

import (
	"math"

	"github.com/ryanphan07/zugzwang/internal/uci"
)

// The engine rules' constants (D59).
const (
	Depth           = 18
	WindowMoves     = 20   // the loser's last moves checked
	BlunderDrop     = 30.0 // win-chance points one loser move must lose
	MateMovesNeeded = 10   // winner moves with a mate score in hand
	WinningChance   = 90.0 // W_winner at or above which a promotion is gratuitous
	cpClamp         = 1000
	winK            = 0.00368208 // Lichess's win-chance coefficient
)

// WinPct is the side to move's win chance, 0 to 100, from an engine score:
// Lichess's formula on cp clamped to [-1000, 1000]; a mate for the side to
// move is 100, being mated is 0.
func WinPct(s uci.Score) float64 {
	if s.IsMate {
		if s.Mate > 0 {
			return 100
		}
		return 0
	}
	cp := float64(min(max(s.CP, -cpClamp), cpClamp))
	return 50 + 50*(2/(1+math.Exp(-winK*cp))-1)
}

// Window returns the first position to evaluate, as a ply count from the
// start: the position before the loser's first move in the window. The window
// holds the loser's last WindowMoves moves (fewer if they made fewer) and the
// winner's moves in between and after; positions first..plies are evaluated.
// ok is false when the loser made no moves.
func Window(plies int, loserWhite bool) (first int, ok bool) {
	side := 1
	loserMoves := plies / 2
	if loserWhite {
		side, loserMoves = 0, (plies+1)/2
	}
	if loserMoves == 0 {
		return 0, false
	}
	k := min(WindowMoves, loserMoves)
	return 2*(loserMoves-k) + side, true
}

// Eval is what the rules use from one position: the side to move's win chance
// and whether the side to move has a mate score.
type Eval struct {
	Win   float64
	Mates bool
}

// Evals turns the engine's scores for positions first..len(g.Plies) into
// Evals, scoring a final checkmate (mated side 0) or stalemate (50) without the
// engine; scores then has one entry fewer.
func Evals(g Game, first int, scores []uci.Score) []Eval {
	out := make([]Eval, 0, len(g.Plies)-first+1)
	for _, s := range scores {
		out = append(out, Eval{Win: WinPct(s), Mates: s.IsMate && s.Mate > 0})
	}
	switch g.End {
	case Checkmate:
		out = append(out, Eval{Win: 0})
	case Stalemate:
		out = append(out, Eval{Win: 50})
	}
	return out
}

// EnginePositions is how many positions from first on the engine scores: all
// of them except a final checkmate or stalemate.
func EnginePositions(g Game, first int) int {
	n := len(g.Plies) - first + 1
	if g.End != Ongoing {
		n--
	}
	return n
}

// Label is the result for one loss.
type Label struct {
	Blunder        bool
	Humiliation    bool
	MaxDrop        float64 // largest win-chance drop of one loser move in the window
	MateMoves      int     // winner moves in the window made with a mate score in hand
	ExtraPromotion bool    // humiliation rule (b) matched
}

// Classify applies the rules to evals for positions first..len(g.Plies), in
// order (from Evals).
//
// Blunder: some loser move in the window has W_loser(before) - W_loser(after)
// >= 30. Humiliation: (a) at 10 or more winner moves in the window the winner
// has a mate score before moving, or (b) the winner promotes to a queen while
// already having one, or to a knight, bishop or rook, with W_winner >= 90
// before that move.
func Classify(g Game, loserWhite bool, first int, evals []Eval) Label {
	loserSide := 1
	if loserWhite {
		loserSide = 0
	}
	// W_loser of position k: the side to move at k is white when k is even.
	wLoser := func(k int) float64 {
		w := evals[k-first].Win
		if k%2 != loserSide {
			w = 100 - w
		}
		return w
	}
	l := Label{MaxDrop: math.Inf(-1)}
	for j := first; j < len(g.Plies); j++ {
		if j%2 == loserSide {
			l.MaxDrop = max(l.MaxDrop, wLoser(j)-wLoser(j+1))
			continue
		}
		before := evals[j-first] // the winner is to move
		if before.Mates {
			l.MateMoves++
		}
		p := g.Plies[j]
		gratuitous := p.Promo != 0 && (p.Promo != 'q' || p.QueensBefore >= 1)
		if gratuitous && before.Win >= WinningChance {
			l.ExtraPromotion = true
		}
	}
	l.Blunder = l.MaxDrop >= BlunderDrop
	l.Humiliation = l.MateMoves >= MateMovesNeeded || l.ExtraPromotion
	return l
}
