package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// The queries of zugzwang play-check. All of them only read.

// LatestSignedIn returns the user with the newest session that has not expired,
// or "" when nobody is signed in.
func (s *Store) LatestSignedIn(ctx context.Context) (string, error) {
	var id string
	err := s.pool.QueryRow(ctx, `SELECT user_id FROM sessions WHERE expires_at > now()
		ORDER BY created_at DESC LIMIT 1`).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read signed-in user: %w", err)
	}
	return id, nil
}

// ImportState reports whether an import is waiting or running for the user, and
// how many games are stored.
func (s *Store) ImportState(ctx context.Context, userID string) (pending bool, games int, err error) {
	err = s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT FROM import_jobs WHERE user_id = $1),
		(SELECT count(DISTINCT (site, game_id)) FROM games WHERE user_id = $1)`, userID).Scan(&pending, &games)
	if err != nil {
		return false, 0, fmt.Errorf("read import state: %w", err)
	}
	return pending, games, nil
}

// ScoredRow is one row of game_points.
type ScoredRow struct {
	GameID          string
	Score, Expected float64
	InAnalysis      bool
}

// ScoredSince returns the user's Lichess rows of games started at or after
// since, in time order.
func (s *Store) ScoredSince(ctx context.Context, userID string, since time.Time) ([]ScoredRow, error) {
	rows, err := s.pool.Query(ctx, `SELECT game_id, score, expected, in_analysis FROM game_points
		WHERE user_id = $1 AND site = 'lichess' AND utc_start >= $2 ORDER BY utc_start, game_id`, userID, since)
	if err != nil {
		return nil, fmt.Errorf("read scored games: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[ScoredRow])
	if err != nil {
		return nil, fmt.Errorf("read scored games: %w", err)
	}
	return out, nil
}

// LatestSessionSum adds up the rows of the user's latest Lichess session in the
// database itself, to hold against what the session page computes.
func (s *Store) LatestSessionSum(ctx context.Context, userID string) (t Totals, err error) {
	err = s.pool.QueryRow(ctx, `SELECT count(*), coalesce(sum(score), 0), coalesce(sum(expected), 0)
		FROM game_points WHERE user_id = $1 AND site = 'lichess' AND session_no =
			(SELECT max(session_no) FROM game_points WHERE user_id = $1 AND site = 'lichess')`, userID).
		Scan(&t.Games, &t.Score, &t.Expected)
	if err != nil {
		return Totals{}, fmt.Errorf("read session sum: %w", err)
	}
	return t, nil
}
