package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// ImportJob is one player's stored import.
type ImportJob struct {
	UserID   string
	Sites    []string // Lichess first, the order an import takes them
	Attempts []int    // times each site's import has started, in Sites' order
}

// AddImportJobs stores a waiting import for each site. A row already there keeps
// its place in the queue; only its attempts go back to 0.
func (s *Store) AddImportJobs(ctx context.Context, userID string, sites []string) error {
	if _, err := s.pool.Exec(ctx, `INSERT INTO import_jobs (user_id, site) SELECT $1, unnest($2::text[])
		ON CONFLICT (user_id, site) DO UPDATE SET attempts = 0`, userID, sites); err != nil {
		return fmt.Errorf("add import jobs: %w", err)
	}
	return nil
}

// CountImportAttempt records that the user's import of these sites has started.
func (s *Store) CountImportAttempt(ctx context.Context, userID string, sites []string) error {
	if _, err := s.pool.Exec(ctx, `UPDATE import_jobs SET attempts = attempts + 1
		WHERE user_id = $1 AND site = ANY($2)`, userID, sites); err != nil {
		return fmt.Errorf("count import attempt: %w", err)
	}
	return nil
}

// RemoveImportJobs forgets the user's imports of these sites.
func (s *Store) RemoveImportJobs(ctx context.Context, userID string, sites []string) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM import_jobs WHERE user_id = $1 AND site = ANY($2)`, userID, sites); err != nil {
		return fmt.Errorf("remove import jobs: %w", err)
	}
	return nil
}

// ImportJobs returns the stored imports, one per user, the longest waiting first.
func (s *Store) ImportJobs(ctx context.Context) ([]ImportJob, error) {
	rows, err := s.pool.Query(ctx, `SELECT user_id, array_agg(site ORDER BY site DESC), array_agg(attempts ORDER BY site DESC)
		FROM import_jobs GROUP BY user_id ORDER BY min(queued_at), user_id`)
	if err != nil {
		return nil, fmt.Errorf("read import jobs: %w", err)
	}
	jobs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[ImportJob])
	if err != nil {
		return nil, fmt.Errorf("read import jobs: %w", err)
	}
	return jobs, nil
}
