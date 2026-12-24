package stream

import (
	"slices"
	"time"

	"github.com/ryanphan07/zugzwang/internal/features"
	"github.com/ryanphan07/zugzwang/internal/store"
	"github.com/ryanphan07/zugzwang/internal/tilt"
)

// maxPending bounds the games that wait for their second row. A producer sends a
// game's two rows together, so more than one waiting is already unusual.
const maxPending = 16

// playerState is everything the tracker remembers about one player on one site.
// It is what player_state stores.
type playerState struct {
	Session   tilt.Session   `json:"session"`
	SessionNo int            `json:"session_no"`
	Last      time.Time      `json:"last_start"` // the latest game in game_points
	Pending   []features.Row `json:"pending"`    // first rows waiting for the opponent's or the player's own
}

// Counts are games since the tracker started, each counted once, on the
// player's own row (Unpaired, Rejected and Gone excepted).
type Counts struct {
	Scored    int64 `json:"scored"`    // in game_points and in a session
	Excluded  int64 `json:"excluded"`  // in game_points, left out of the analysis (D28)
	Duplicate int64 `json:"duplicate"` // arrived again; changed nothing
	Late      int64 `json:"late"`      // started before a game already scored; changed nothing
	Unpaired  int64 `json:"unpaired"`  // first rows given up on, because the second did not come in time
	Rejected  int64 `json:"rejected"`  // broken messages: in stream_rejects, for any reason but no_user
	// Gone is messages of a user with no users row, mostly one who deleted their
	// data while games were queued. Also in stream_rejects, but no fault.
	Gone int64 `json:"gone"`
}

func (c *Counts) add(d Counts) {
	c.Scored += d.Scored
	c.Excluded += d.Excluded
	c.Duplicate += d.Duplicate
	c.Late += d.Late
	c.Unpaired += d.Unpaired
	c.Rejected += d.Rejected
	c.Gone += d.Gone
}

// add takes one row of a game the player with key own took part in. scored says
// the game already has a point. It returns the game's point once both rows are
// here, or nil, and whether the state changed.
func (s *playerState) add(r features.Row, own string, scored bool, n *Counts) (point *store.GamePoint, changed bool) {
	mine := r.PlayerKey == own
	other := slices.IndexFunc(s.Pending, func(p features.Row) bool { return p.GameID == r.GameID })
	switch {
	case scored, other >= 0 && s.Pending[other].Color == r.Color:
		if mine {
			n.Duplicate++
		}
		return nil, false
	case r.UTCStart.Before(s.Last):
		if mine {
			n.Late++
		}
		return nil, false
	case other < 0:
		r.MovesSAN, r.ECO, r.Opening = "", "", "" // the session rules do not read them
		s.Pending = append(s.Pending, r)
		if len(s.Pending) > maxPending {
			s.Pending = slices.Delete(s.Pending, 0, 1)
			n.Unpaired++
		}
		return nil, true
	}

	me, opp := r, s.Pending[other]
	if !mine {
		me, opp = opp, me
	}
	g := tilt.NewGame(&me, &opp)
	point = &store.GamePoint{
		Color: g.Color, Start: g.Start, SpeedClass: g.SpeedClass, Expected: g.Expected, Score: g.Score, Residual: g.Residual,
		InAnalysis: !tilt.Excluded(&me),
	}
	point.GameID = g.GameID
	if point.InAnalysis {
		s.Session.Next(&g)
		if g.GameIndex == 1 {
			s.SessionNo++
		}
		no := s.SessionNo
		point.StreakBefore, point.SessionNo = &g.Streak, &no
		n.Scored++
	} else {
		n.Excluded++
	}
	s.Last = g.Start
	waiting := len(s.Pending) - 1
	s.Pending = slices.DeleteFunc(s.Pending, func(p features.Row) bool {
		return p.GameID == g.GameID || p.UTCStart.Before(s.Last) // the rest would be late now
	})
	n.Unpaired += int64(waiting - len(s.Pending))
	return point, true
}
