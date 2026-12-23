// Package tilt holds the session rules of docs/analysis-plan.md (D24, D28, D29,
// D30) for the live lane: speed classes, sessions, streaks, requeue gaps and
// residuals. It is a port of spark/zugzwang/sessions.py, and the parity test
// compares the two game by game, so the research and the site share one
// definition (D80).
package tilt

import (
	"encoding/json"
	"math"
	"sort"
	"time"

	"github.com/ryanphan07/zugzwang/internal/features"
)

// The constants of sessions.py, in seconds.
const (
	SessionGapS = 30 * 60 // a gap of at least this starts a new session (D29)
	OverlapS    = -60     // a requeue gap below this means overlapping games
	FastGapS    = 10      // H2's "requeue under 10 seconds" (D30)
)

// The speed classes (D24). Only bullet and blitz are evaluated.
const (
	UltraBullet = "ultrabullet"
	Bullet      = "bullet"
	Blitz       = "blitz"
	Rapid       = "rapid"
	Classical   = "classical"
)

// SpeedClass splits on Lichess's estimate, base + 40 x increment. Unlike the
// parser's speed column it keeps UltraBullet apart from bullet (D24).
func SpeedClass(base, inc int32) string {
	switch est := int64(base) + 40*int64(inc); {
	case est < 30:
		return UltraBullet
	case est < 180:
		return Bullet
	case est < 480:
		return Blitz
	case est < 1500:
		return Rapid
	default:
		return Classical
	}
}

// ExpectedScore is the Elo expectation from pre-game ratings (D29).
func ExpectedScore(rating, opponent int32) float64 {
	return 1 / (1 + math.Pow(10, float64(opponent-rating)/400))
}

// Excluded reports a loss that leaves the analysis before sessions are built
// (D28). The winner's row of the same game stays.
func Excluded(r *features.Row) bool {
	return r.Score == 0 && (r.Termination == "Rules infraction" || r.Termination == "Unterminated")
}

// timeUsedS is the clock one player used: start - end + increment x moves, the
// end taken as 0 if they lost on time. A player who never moved used nothing,
// or their whole base time if they lost on time (D29).
func timeUsedS(r *features.Row) float64 {
	if r.ClockStartS == nil {
		if r.LostOnTime {
			return float64(r.BaseSeconds)
		}
		return 0
	}
	var end int32
	if !r.LostOnTime && r.ClockEndS != nil {
		end = *r.ClockEndS
	}
	moves := r.Plies / 2
	if r.Color == "white" {
		moves = (r.Plies + 1) / 2
	}
	return float64(*r.ClockStartS - end + r.IncrementSeconds*moves)
}

// Game is one player's view of one game, with the analysis columns the profile needs.
type Game struct {
	GameID     string
	Color      string
	PlayerKey  string
	Start      time.Time
	SpeedClass string
	Score      float64
	Expected   float64
	Residual   float64
	// RequeueGapS is this start minus the estimated end of the player's previous
	// game at any speed. Nil for the player's first game.
	RequeueGapS *float64
	SessionID   string
	GameIndex   int // 1 for a session's first game
	Streak      int // losses in a row just before this game, in this session, any speed
	Overlap     bool

	startS, endS float64 // seconds since the epoch, as Spark's doubles
}

// Session is where one player stands after their last game. Next is the whole
// per-game rule, so a stream of games and a stored history are scored alike.
type Session struct {
	started bool
	id      string
	index   int
	streak  int
	endS    float64
}

// sessionJSON is how a Session is stored between two runs of the tracker. JSON
// keeps a float64 exactly, so a restored Session scores the next game the same.
type sessionJSON struct {
	Started bool    `json:"started"`
	ID      string  `json:"id"`
	Index   int     `json:"index"`
	Streak  int     `json:"streak"`
	EndS    float64 `json:"end_s"`
}

// MarshalJSON writes the whole of the Session.
func (s Session) MarshalJSON() ([]byte, error) {
	return json.Marshal(sessionJSON{s.started, s.id, s.index, s.streak, s.endS})
}

// UnmarshalJSON restores what MarshalJSON wrote.
func (s *Session) UnmarshalJSON(data []byte) error {
	var j sessionJSON
	if err := json.Unmarshal(data, &j); err != nil {
		return err
	}
	*s = Session{j.Started, j.ID, j.Index, j.Streak, j.EndS}
	return nil
}

// Next places g, which must follow the player's earlier games in (start, game
// ID) order, and fills its session columns.
func (s *Session) Next(g *Game) {
	fresh := true
	if s.started {
		gap := g.startS - s.endS
		g.RequeueGapS = &gap
		g.Overlap = gap < OverlapS
		fresh = gap >= SessionGapS
	}
	if fresh {
		s.id, s.index, s.streak = g.PlayerKey+":"+g.GameID, 0, 0
	}
	s.index++
	g.SessionID, g.GameIndex, g.Streak = s.id, s.index, s.streak
	if g.Score > 0 { // a draw ends a streak too
		s.streak = 0
	} else {
		s.streak++
	}
	s.started, s.endS = true, g.endS
}

// NewGame is r's player's view of the game, without the session columns, which
// Session.Next fills. other is the opponent's row of the same game: the
// estimated end uses both clocks (D29).
func NewGame(r, other *features.Row) Game { return newGame(r, timeUsedS(r)+timeUsedS(other)) }

func newGame(r *features.Row, usedS float64) Game {
	g := Game{
		GameID: r.GameID, Color: r.Color, PlayerKey: r.PlayerKey, Start: r.UTCStart,
		SpeedClass: SpeedClass(r.BaseSeconds, r.IncrementSeconds),
		Score:      r.Score, Expected: ExpectedScore(r.Rating, r.OpponentRating),
		startS: float64(r.UTCStart.UnixMicro()) / 1e6,
	}
	g.Residual = g.Score - g.Expected
	g.endS = g.startS + usedS
	return g
}

// Build returns every kept row as a Game, ordered by player, start and game ID.
// It needs both rows of each game: the estimated end uses both clocks (D29).
func Build(rows []features.Row) []Game {
	used := make(map[string]float64, len(rows)/2)
	for i := range rows { // before any exclusion, as in sessions.py
		used[rows[i].GameID] += timeUsedS(&rows[i])
	}
	games := make([]Game, 0, len(rows))
	for i := range rows {
		r := &rows[i]
		if Excluded(r) {
			continue
		}
		games = append(games, newGame(r, used[r.GameID]))
	}
	sort.Slice(games, func(i, j int) bool {
		a, b := &games[i], &games[j]
		if a.PlayerKey != b.PlayerKey {
			return a.PlayerKey < b.PlayerKey
		}
		if a.startS != b.startS {
			return a.startS < b.startS
		}
		return a.GameID < b.GameID
	})
	var s Session
	for i := range games {
		if i == 0 || games[i].PlayerKey != games[i-1].PlayerKey {
			s = Session{}
		}
		s.Next(&games[i])
	}
	return games
}
