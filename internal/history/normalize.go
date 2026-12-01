package history

import (
	"errors"
	"strings"

	"github.com/ryanphan07/zugzwang/internal/pgn"
)

// Lichess's Termination values that the analysis plan reads (D28, D33).
const (
	termNormal      = "Normal"
	termTimeForfeit = "Time forfeit"
	termAbandoned   = "Abandoned"
)

// chessComTerminations maps the end of Chess.com's Termination text, which
// starts with a username, to Lichess's vocabulary.
var chessComTerminations = []struct{ suffix, lichess string }{
	{" won on time", termTimeForfeit},
	{" drawn by timeout vs insufficient material", termTimeForfeit},
	{" won - game abandoned", termAbandoned},
	{" won by resignation", termNormal},
	{" won by checkmate", termNormal},
	{" drawn by agreement", termNormal},
	{" drawn by repetition", termNormal},
	{" drawn by stalemate", termNormal},
	{" drawn by insufficient material", termNormal},
	{" drawn by 50-move rule", termNormal},
}

// NormalizeChessCom turns a parsed Chess.com game into what internal/features
// expects of a Lichess game: the ID from the Link header, a TimeControl of the
// form base+increment, and a Lichess Termination value. The Termination text
// holds a username, so it is always replaced, and errors never quote headers.
// Chess.com has no RatingDiff or Opening header, so rating_diff is null and
// opening is empty.
func NormalizeChessCom(g *pgn.Game) error {
	h := g.Headers
	id := h["Link"][strings.LastIndexByte(h["Link"], '/')+1:]
	if !strings.HasPrefix(h["Link"], "https://www.chess.com/game/") || id == "" || len(id) > 20 || strings.Trim(id, "0123456789") != "" {
		return errors.New("chess.com: missing or unreadable Link header")
	}
	g.ID = id

	tc := h["TimeControl"]
	if !strings.Contains(tc, "+") {
		tc += "+0" // live games without increment are "180"
	}
	if strings.Trim(strings.Replace(tc, "+", "", 1), "0123456789") != "" || strings.HasPrefix(tc, "+") {
		return errors.New("chess.com: unreadable TimeControl header")
	}
	h["TimeControl"] = tc

	term, ok := "", false
	for _, t := range chessComTerminations {
		if strings.HasSuffix(h["Termination"], t.suffix) {
			term, ok = t.lichess, true
			break
		}
	}
	if !ok {
		return errors.New("chess.com: unknown Termination text")
	}
	h["Termination"] = term
	delete(h, "Opening") // Chess.com gives an ECOUrl, not a Lichess opening name
	return nil
}
