// Package features turns a parsed game into the two player-game rows the Spark
// analysis reads. Usernames enter here and leave only as salted hashes.
package features

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ryanphan07/zugzwang/internal/pgn"
)

// Row is one player's view of one game. The key is (GameID, Color).
type Row struct {
	GameID           string    `parquet:"game_id" json:"game_id"`
	UTCStart         time.Time `parquet:"utc_start,timestamp(microsecond)" json:"utc_start"`
	Speed            string    `parquet:"speed,dict" json:"speed"`
	BaseSeconds      int32     `parquet:"base_seconds" json:"base_seconds"`
	IncrementSeconds int32     `parquet:"increment_seconds" json:"increment_seconds"`
	PlayerKey        string    `parquet:"player_key" json:"player_key"`
	OpponentKey      string    `parquet:"opponent_key" json:"opponent_key"`
	Color            string    `parquet:"color,dict" json:"color"`
	Rating           int32     `parquet:"rating" json:"rating"`
	OpponentRating   int32     `parquet:"opponent_rating" json:"opponent_rating"`
	RatingDiff       *int32    `parquet:"rating_diff,optional" json:"rating_diff"`
	Score            float64   `parquet:"score" json:"score"`
	Termination      string    `parquet:"termination,dict" json:"termination"`
	ECO              string    `parquet:"eco,dict" json:"eco"`
	Opening          string    `parquet:"opening,dict" json:"opening"`
	Plies            int32     `parquet:"plies" json:"plies"`
	// The clock fields are null for a player who never moved.
	ClockStartS      *int32   `parquet:"clock_start_s,optional" json:"clock_start_s"`
	ClockEndS        *int32   `parquet:"clock_end_s,optional" json:"clock_end_s"`
	MinClockFraction *float64 `parquet:"min_clock_fraction,optional" json:"min_clock_fraction"`
	MovesUnder10Pct  int32    `parquet:"moves_under_10pct" json:"moves_under_10pct"`
	LostOnTime       bool     `parquet:"lost_on_time" json:"lost_on_time"`
	Mated            bool     `parquet:"mated" json:"mated"`
	MovesSAN         string   `parquet:"moves_san" json:"moves_san"`
}

// DropReason says why a game produces no rows. A game gets the first that applies.
type DropReason string

// The drop reasons, in the order they are checked.
const (
	DropVariant  DropReason = "variant"
	DropBot      DropReason = "bot"
	DropNoResult DropReason = "no_result"
	DropNoClock  DropReason = "no_clock" // no moves, or any move without %clk
)

// PlayerKey is hex sha256 of the salt followed by the lowercased username.
func PlayerKey(salt, username string) string {
	sum := sha256.Sum256([]byte(salt + strings.ToLower(username)))
	return hex.EncodeToString(sum[:])
}

// Rows returns the white row then the black row, or a drop reason, or an error
// naming the header that could not be read. Errors never quote header values.
func Rows(g *pgn.Game, salt string) ([]Row, DropReason, error) {
	if reason := drop(g); reason != "" {
		return nil, reason, nil
	}
	h := g.Headers
	if g.ID == "" {
		return nil, "", badHeader("Site")
	}
	start, err := time.Parse("2006.01.02 15:04:05", h["UTCDate"]+" "+h["UTCTime"])
	if err != nil {
		return nil, "", badHeader("UTCDate or UTCTime")
	}
	base, inc, ok := timeControl(h["TimeControl"])
	if !ok {
		return nil, "", badHeader("TimeControl")
	}

	var players [2]struct {
		key    string
		rating int32
		diff   *int32
	}
	for i, side := range []string{"White", "Black"} {
		name := h[side]
		if name == "" || name == "?" {
			return nil, "", badHeader(side)
		}
		players[i].key = PlayerKey(salt, name)
		if players[i].rating, ok = atoi32(h[side+"Elo"]); !ok {
			return nil, "", badHeader(side + "Elo")
		}
		if v, present := h[side+"RatingDiff"]; present {
			diff, ok := atoi32(v)
			if !ok {
				return nil, "", badHeader(side + "RatingDiff")
			}
			players[i].diff = &diff
		}
	}

	sans := make([]string, len(g.Moves))
	for i, m := range g.Moves {
		sans[i] = m.SAN
	}
	moves := strings.Join(sans, " ")
	mate := strings.HasSuffix(sans[len(sans)-1], "#")
	whiteScore := map[string]float64{"1-0": 1, "0-1": 0, "1/2-1/2": 0.5}[h["Result"]]

	rows := make([]Row, 2)
	for i, color := range []string{"white", "black"} {
		me, opp := players[i], players[1-i]
		score := whiteScore
		if i == 1 {
			score = 1 - whiteScore
		}
		r := Row{
			GameID:           g.ID,
			UTCStart:         start,
			Speed:            speed(base, inc),
			BaseSeconds:      base,
			IncrementSeconds: inc,
			PlayerKey:        me.key,
			OpponentKey:      opp.key,
			Color:            color,
			Rating:           me.rating,
			OpponentRating:   opp.rating,
			RatingDiff:       me.diff,
			Score:            score,
			Termination:      h["Termination"],
			ECO:              h["ECO"],
			Opening:          h["Opening"],
			Plies:            int32(len(g.Moves)),
			LostOnTime:       score == 0 && h["Termination"] == "Time forfeit",
			Mated:            score == 0 && mate,
			MovesSAN:         moves,
		}
		r.setClocks(g.Moves, i)
		rows[i] = r
	}
	return rows, "", nil
}

func drop(g *pgn.Game) DropReason {
	h := g.Headers
	if v, ok := h["Variant"]; ok && !strings.EqualFold(v, "Standard") {
		return DropVariant
	}
	if _, ok := h["FEN"]; ok {
		return DropVariant
	}
	if h["WhiteTitle"] == "BOT" || h["BlackTitle"] == "BOT" {
		return DropBot
	}
	if r := h["Result"]; r != "1-0" && r != "0-1" && r != "1/2-1/2" {
		return DropNoResult
	}
	if len(g.Moves) == 0 {
		return DropNoClock
	}
	for _, m := range g.Moves {
		if !m.HasClock {
			return DropNoClock
		}
	}
	return ""
}

// setClocks fills the clock fields from one side's moves (offset 0 white, 1
// black). The starting clock is the side's first reading, which covers berserk
// and 0+n games where base_seconds is not the real start.
func (r *Row) setClocks(moves []pgn.Move, offset int) {
	if offset >= len(moves) {
		return
	}
	start := int32(moves[offset].ClockS)
	end, low := start, start
	for i := offset; i < len(moves); i += 2 {
		end = int32(moves[i].ClockS)
		low = min(low, end)
		if end*10 < start {
			r.MovesUnder10Pct++
		}
	}
	r.ClockStartS, r.ClockEndS = &start, &end
	if start > 0 {
		fraction := float64(low) / float64(start)
		r.MinClockFraction = &fraction
	}
}

// speed follows Lichess's estimate, base + 40 increments. UltraBullet (under 30)
// counts as bullet.
func speed(base, inc int32) string {
	switch estimate := int64(base) + 40*int64(inc); {
	case estimate < 180:
		return "bullet"
	case estimate < 480:
		return "blitz"
	case estimate < 1500:
		return "rapid"
	default:
		return "classical"
	}
}

func timeControl(s string) (base, inc int32, ok bool) {
	b, i, found := strings.Cut(s, "+")
	base, okBase := atoi32(b)
	inc, okInc := atoi32(i)
	return base, inc, found && okBase && okInc && base >= 0 && inc >= 0
}

// atoi32 accepts an optional sign, as in the rating diff "+5".
func atoi32(s string) (int32, bool) {
	n, err := strconv.ParseInt(s, 10, 32)
	return int32(n), err == nil
}

func badHeader(tag string) error {
	return fmt.Errorf("features: missing or unreadable %s header", tag)
}
