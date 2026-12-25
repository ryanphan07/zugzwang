package store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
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

// Report is the text both signups commands print.
func (c Signups) Report() string {
	var b strings.Builder
	total := 0
	for _, d := range c.Days {
		fmt.Fprintf(&b, "%s %d\n", d.Day.Format(time.DateOnly), d.Players)
		total += d.Players
	}
	fmt.Fprintf(&b, "first_signins_total %d\naccounts_now %d\nfollowing_now %d\n", total, c.AccountsNow, c.FollowingNow)
	b.WriteString("These are first sign-ins, not different people: a player who deleted their data and came back counts again.\n")
	return b.String()
}

// PrintSignups writes the report for the database at url. It never migrates
// it (D108), and its errors show nothing of url.
func PrintSignups(ctx context.Context, url string, out io.Writer) error {
	// pgx would read an empty URL as "the local server".
	if url == "" {
		return errors.New("ZZ_DATABASE_URL is not set")
	}
	s, err := Open(ctx, url)
	if err != nil {
		// The cause is dropped: it quotes parts of the URL.
		return errors.New("cannot open the database: check ZZ_DATABASE_URL and that Postgres is running")
	}
	defer s.Close()
	counts, err := s.Signups(ctx)
	if err != nil {
		return err
	}
	_, err = io.WriteString(out, counts.Report())
	return err
}
