package labels

import (
	"fmt"
	"strings"
	"sync"

	"github.com/corentings/chess/v2"
)

// Ply is one half-move of a replayed game, with the board facts the
// humiliation rule needs (D59).
type Ply struct {
	UCI          string // for example "e7e8q"
	Promo        byte   // 0, or the promotion piece: 'q', 'r', 'b' or 'n'
	QueensBefore int    // the mover's queens on the board before this move
}

// End is how the final position stands.
type End int

// The final positions the labeler scores without the engine.
const (
	Ongoing End = iota
	Checkmate
	Stalemate
)

// Game is a game replayed from the start position.
type Game struct {
	Plies []Ply
	End   End
}

// Replay plays moves_san (SAN separated by spaces, with or without + and #)
// from the start position with legal-move generation. The error names the ply
// number only, never the game. Calls are serialized (replayMu).
func Replay(movesSAN string) (Game, error) {
	replayMu.Lock()
	defer replayMu.Unlock()
	sans := strings.Fields(movesSAN)
	g := Game{Plies: make([]Ply, 0, len(sans))}
	pos := chess.StartingPosition()
	for i, san := range sans {
		m, err := chess.AlgebraicNotation{}.Decode(pos, san)
		if err != nil {
			return Game{}, fmt.Errorf("ply %d: not a legal move", i+1)
		}
		p := Ply{UCI: chess.UCINotation{}.Encode(pos, m), QueensBefore: queens(pos.Board(), pos.Turn())}
		if promo := m.Promo(); promo != chess.NoPieceType {
			p.Promo = promo.Bytes()[0]
		}
		g.Plies = append(g.Plies, p)
		pos = pos.Update(m)
	}
	switch pos.Status() {
	case chess.Checkmate:
		g.End = Checkmate
	case chess.Stalemate:
		g.End = Stalemate
	}
	return g, nil
}

// UCI returns the UCI moves of the first n plies.
func (g Game) UCI(n int) []string {
	out := make([]string, n)
	for i := range n {
		out[i] = g.Plies[i].UCI
	}
	return out
}

// replayMu serializes Replay. corentings/chess v2.3.3 is not safe for
// concurrent use: StartingPosition decodes a FEN through a package-level
// buffer, and SAN decoding returns a pooled slice after putting it back in the
// pool (D61). A replay takes milliseconds against seconds of engine time per
// loss, so the lock costs the pool nothing measurable.
var replayMu sync.Mutex

func queens(b *chess.Board, c chess.Color) int {
	n := 0
	for _, p := range b.SquareMap() {
		if p.Type() == chess.Queen && p.Color() == c {
			n++
		}
	}
	return n
}
