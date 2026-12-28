package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Ping reports whether the database answers.
func (s *Store) Ping(ctx context.Context) error {
	if err := s.pool.Ping(ctx); err != nil {
		return fmt.Errorf("ping database: %w", err)
	}
	return nil
}

// Followed returns the users who have following turned on, oldest account first.
func (s *Store) Followed(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT lichess_id FROM users WHERE following ORDER BY created_at, lichess_id`)
	if err != nil {
		return nil, fmt.Errorf("read followed users: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("read followed users: %w", err)
	}
	return ids, nil
}

// FollowingCount is the number of users who have following turned on.
func (s *Store) FollowingCount(ctx context.Context) (int64, error) {
	var n int64
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM users WHERE following`).Scan(&n); err != nil {
		return 0, fmt.Errorf("count followed users: %w", err)
	}
	return n, nil
}

// Following reports whether the user still exists and has following turned on.
func (s *Store) Following(ctx context.Context, userID string) (bool, error) {
	var ok bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT FROM users WHERE lichess_id = $1 AND following)`, userID).Scan(&ok); err != nil {
		return false, fmt.Errorf("read following: %w", err)
	}
	return ok, nil
}

// StopFollowing turns following off, but only while sealed is still the user's
// token: a player who signed in again since it was refused stays followed. It
// reports whether it turned it off.
func (s *Store) StopFollowing(ctx context.Context, userID string, sealed []byte) (bool, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE users SET following = false
		WHERE lichess_id = $1 AND EXISTS (SELECT FROM tokens WHERE user_id = $1 AND sealed = $2)`, userID, sealed)
	if err != nil {
		return false, fmt.Errorf("stop following: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// FollowMark returns where the export of missed games starts, storing initial
// first if the user has none for the site.
func (s *Store) FollowMark(ctx context.Context, userID, site string, initial time.Time) (time.Time, error) {
	var at time.Time
	// The update changes nothing; it is there so that RETURNING sees the old row.
	err := s.pool.QueryRow(ctx, `INSERT INTO follow_marks AS m (user_id, site, last_game_at) VALUES ($1, $2, $3)
		ON CONFLICT (user_id, site) DO UPDATE SET last_game_at = m.last_game_at RETURNING last_game_at`, userID, site, initial).Scan(&at)
	if err != nil {
		return time.Time{}, fmt.Errorf("read follow mark: %w", err)
	}
	return at, nil
}

// AdvanceFollowMark moves the mark forward to at; it never moves it back.
func (s *Store) AdvanceFollowMark(ctx context.Context, userID, site string, at time.Time) error {
	if _, err := s.pool.Exec(ctx, `UPDATE follow_marks SET last_game_at = greatest(last_game_at, $3)
		WHERE user_id = $1 AND site = $2`, userID, site, at); err != nil {
		return fmt.Errorf("advance follow mark: %w", err)
	}
	return nil
}
