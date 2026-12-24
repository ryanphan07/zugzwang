package store

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ryanphan07/zugzwang/internal/coach"
)

// CurrentSession is a player's latest session.
type CurrentSession struct {
	Points []coach.Point // in time order; none before the first scored game
	// End is the estimated end of the last game, zero without a session.
	End time.Time
	// Excluded counts the games left out of the analysis (D28) that started at
	// or after the session's first game.
	Excluded int
}

// CurrentSession reads the player's highest session_no. The reads share one
// snapshot, so a batch the tracker commits between them is seen whole or not at
// all.
func (s *Store) CurrentSession(ctx context.Context, userID, site string) (CurrentSession, error) {
	var out CurrentSession
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT score, expected, streak_before, utc_start FROM game_points
			WHERE user_id = $1 AND site = $2
				AND session_no = (SELECT max(session_no) FROM game_points WHERE user_id = $1 AND site = $2)
			ORDER BY utc_start, game_id`, userID, site)
		if err != nil {
			return err
		}
		var p coach.Point
		var start, first time.Time
		if _, err := pgx.ForEachRow(rows, []any{&p.Score, &p.Expected, &p.StreakBefore, &start}, func() error {
			if len(out.Points) == 0 {
				first = start
			}
			out.Points = append(out.Points, p)
			return nil
		}); err != nil || len(out.Points) == 0 {
			return err
		}
		var endS float64
		err = tx.QueryRow(ctx, `SELECT (state -> 'session' ->> 'end_s')::double precision FROM player_state
			WHERE user_id = $1 AND site = $2`, userID, site).Scan(&endS)
		switch {
		case err == nil:
			out.End = time.UnixMicro(int64(math.Round(endS * 1e6))).UTC()
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
		return tx.QueryRow(ctx, `SELECT count(*) FROM game_points
			WHERE user_id = $1 AND site = $2 AND NOT in_analysis AND utc_start >= $3`, userID, site, first).Scan(&out.Excluded)
	})
	if err != nil {
		return CurrentSession{}, fmt.Errorf("read current session: %w", err)
	}
	return out, nil
}

// Totals are the sums over a player's games in the analysis.
type Totals struct {
	Games                     int
	Score, Expected, Variance float64 // Variance sums expected x (1 - expected)
}

// SinceFollowing sums every game the tracker has scored for the player.
func (s *Store) SinceFollowing(ctx context.Context, userID, site string) (Totals, error) {
	var t Totals
	if err := s.pool.QueryRow(ctx, `SELECT count(*), coalesce(sum(score), 0), coalesce(sum(expected), 0),
			coalesce(sum(expected * (1 - expected)), 0)
		FROM game_points WHERE user_id = $1 AND site = $2 AND in_analysis`, userID, site).
		Scan(&t.Games, &t.Score, &t.Expected, &t.Variance); err != nil {
		return Totals{}, fmt.Errorf("read totals: %w", err)
	}
	return t, nil
}

// SetFollowing turns following on or off. Turning it on after it was off also
// forgets where the Lichess export of missed games stood, so games finished in
// between are not fetched: the follower starts a new mark when it connects.
func (s *Store) SetFollowing(ctx context.Context, userID string, on bool) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var was bool
		if err := tx.QueryRow(ctx, `SELECT following FROM users WHERE lichess_id = $1 FOR UPDATE`, userID).Scan(&was); err != nil {
			return err
		}
		if on && !was {
			if _, err := tx.Exec(ctx, `DELETE FROM follow_marks WHERE user_id = $1 AND site = 'lichess'`, userID); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `UPDATE users SET following = $2 WHERE lichess_id = $1`, userID, on)
		return err
	})
	if err != nil {
		return fmt.Errorf("set following: %w", err)
	}
	return nil
}
