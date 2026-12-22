package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// ErrRealUsers says a database holds users that a load test did not make.
var ErrRealUsers = errors.New("this database has users who signed in; give the load test a database of its own")

// ResetSyntheticUsers makes the load test's users, after removing those of
// earlier runs and everything of theirs (ON DELETE CASCADE). Their IDs all start
// with prefix. It changes nothing in a database that holds any other user, so
// synthetic games never land next to a real player's.
func (s *Store) ResetSyntheticUsers(ctx context.Context, prefix string, ids []string) error {
	if prefix == "" {
		return errors.New("reset synthetic users: an empty prefix would match everyone")
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// No one signs in between the check and the delete.
		if _, err := tx.Exec(ctx, `LOCK TABLE users IN SHARE ROW EXCLUSIVE MODE`); err != nil {
			return err
		}
		var others bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM users WHERE NOT starts_with(lichess_id, $1))`, prefix).Scan(&others); err != nil {
			return err
		}
		if others {
			return ErrRealUsers
		}
		if _, err := tx.Exec(ctx, `DELETE FROM users`); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO users (lichess_id) SELECT unnest($1::text[])`, ids)
		return err
	})
	if err != nil {
		return fmt.Errorf("reset synthetic users: %w", err)
	}
	return nil
}
