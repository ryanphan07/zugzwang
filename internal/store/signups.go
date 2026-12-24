package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ErrNoSignupDays means the database has not had the migration that adds
// signup_days.
var ErrNoSignupDays = errors.New("the database has no signup_days table: it has not been migrated (zugzwang serve migrates when it starts)")

// SignupDay is the number of first sign-ins on one UTC day.
type SignupDay struct {
	Day     time.Time
	Players int
}

// Signups is the sign-up counts: numbers and dates, never an ID.
type Signups struct {
	Days                      []SignupDay // oldest first; days with none are absent
	AccountsNow, FollowingNow int
}

// Signups reads the counts from one snapshot, so a sign-in that lands meanwhile
// is in all of them or none.
func (s *Store) Signups(ctx context.Context) (Signups, error) {
	var out Signups
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT day, players FROM signup_days ORDER BY day`)
		if err != nil {
			return err
		}
		if out.Days, err = pgx.CollectRows(rows, pgx.RowToStructByPos[SignupDay]); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE following) FROM users`).Scan(&out.AccountsNow, &out.FollowingNow)
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "42P01" { // undefined_table
		return Signups{}, ErrNoSignupDays
	}
	if err != nil {
		return Signups{}, fmt.Errorf("read signups: %w", err)
	}
	return out, nil
}
