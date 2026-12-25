// Package store is the site's PostgreSQL access (D79): plain SQL through pgx,
// and migrations embedded in the binary.
package store

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ryanphan07/zugzwang/internal/features"
	"github.com/ryanphan07/zugzwang/internal/tilt"
)

//go:embed migrations/*.sql
var migrations embed.FS

// ErrNotFound means the row asked for does not exist (or a session has expired).
var ErrNotFound = errors.New("not found")

// Store is a connection pool with the site's queries.
type Store struct{ pool *pgxpool.Pool }

// Open connects and checks the connection. The error never echoes the URL.
func Open(ctx context.Context, url string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, errors.New("ZZ_DATABASE_URL is not a valid Postgres URL")
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("connect to database: %w", err)
	}
	return &Store{pool}, nil
}

// PoolStats is how the connection pool is used.
type PoolStats struct {
	InUse, Idle, Max int
	Waits            int64 // acquires that found no idle connection, since Open
}

// PoolStats reads the pool's counters; it does not ask the database.
func (s *Store) PoolStats() PoolStats {
	p := s.pool.Stat()
	return PoolStats{
		InUse: int(p.AcquiredConns()), Idle: int(p.IdleConns()), Max: int(p.MaxConns()),
		Waits: p.EmptyAcquireCount(),
	}
}

// Accounts is the number of users: a count, never an ID.
func (s *Store) Accounts(ctx context.Context) (int64, error) {
	var n int64
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&n); err != nil {
		return 0, fmt.Errorf("count accounts: %w", err)
	}
	return n, nil
}

// Close waits for running queries and closes every connection.
func (s *Store) Close() { s.pool.Close() }

// migrationLock is an arbitrary key for pg_advisory_xact_lock, so two servers
// starting together migrate one after the other.
const migrationLock = 7_264_001

// Migrate applies the embedded migrations not yet in schema_migrations, in file
// name order, in one transaction: either all of them land or none do. It returns
// how many it applied.
func (s *Store) Migrate(ctx context.Context) (int, error) {
	names, err := fs.Glob(migrations, "migrations/*.sql") // sorted by name
	if err != nil {
		return 0, err
	}
	applied := 0
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, migrationLock); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
			name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
			return err
		}
		for _, name := range names {
			tag, err := tx.Exec(ctx, `INSERT INTO schema_migrations (name) VALUES ($1) ON CONFLICT DO NOTHING`, name)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				continue
			}
			sql, err := migrations.ReadFile(name)
			if err != nil {
				return err
			}
			// No arguments, so pgx sends the file as one multi-statement query.
			if _, err := tx.Exec(ctx, string(sql)); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			applied++
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("migrate: %w", err)
	}
	return applied, nil
}

// SignIn creates the user if needed (counting a new one in signup_days), stores
// the encrypted token and opens a session. It returns the token it replaced, or nil, so the caller can revoke it.
func (s *Store) SignIn(ctx context.Context, userID string, sealedToken, sessionHash []byte, expires time.Time) (replaced []byte, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `INSERT INTO users (lichess_id) VALUES ($1) ON CONFLICT DO NOTHING`, userID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 1 { // a new user: count it, naming nobody
			// now() is the transaction's start, the same instant as users.created_at.
			if _, err := tx.Exec(ctx, `INSERT INTO signup_days (day, players) VALUES ((now() AT TIME ZONE 'UTC')::date, 1)
				ON CONFLICT (day) DO UPDATE SET players = signup_days.players + 1`); err != nil {
				return err
			}
		}
		err = tx.QueryRow(ctx, `SELECT sealed FROM tokens WHERE user_id = $1 FOR UPDATE`, userID).Scan(&replaced)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO tokens (user_id, sealed) VALUES ($1, $2)
			ON CONFLICT (user_id) DO UPDATE SET sealed = excluded.sealed, updated_at = now()`, userID, sealedToken); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE expires_at <= now()`); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO sessions (id_hash, user_id, expires_at) VALUES ($1, $2, $3)`, sessionHash, userID, expires)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("sign in: %w", err)
	}
	return replaced, nil
}

// SessionUser returns the user of an unexpired session, or ErrNotFound.
func (s *Store) SessionUser(ctx context.Context, sessionHash []byte) (string, error) {
	var id string
	err := s.pool.QueryRow(ctx, `SELECT user_id FROM sessions WHERE id_hash = $1 AND expires_at > now()`, sessionHash).Scan(&id)
	return id, notFound("session", err)
}

// Token returns the user's encrypted Lichess token, or ErrNotFound.
func (s *Store) Token(ctx context.Context, userID string) ([]byte, error) {
	var sealed []byte
	err := s.pool.QueryRow(ctx, `SELECT sealed FROM tokens WHERE user_id = $1`, userID).Scan(&sealed)
	return sealed, notFound("token", err)
}

func notFound(what string, err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("read %s: %w", what, err)
	}
	return nil
}

// DeleteUser removes the user and, through ON DELETE CASCADE, every row of theirs.
func (s *Store) DeleteUser(ctx context.Context, userID string) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM users WHERE lichess_id = $1`, userID); err != nil {
		return fmt.Errorf("delete user: %w", err)
	}
	return nil
}

var gameColumns = []string{
	"user_id", "site", "game_id", "utc_start", "speed", "base_seconds", "increment_seconds", "player_key", "opponent_key",
	"color", "rating", "opponent_rating", "rating_diff", "score", "termination", "eco", "opening", "plies",
	"clock_start_s", "clock_end_s", "min_clock_fraction", "moves_under_10pct", "lost_on_time", "mated", "moves_san",
}

// AddGames stores the rows the user does not have yet and returns how many that
// was. next returns the following batch, and none at the end. The rows are
// copied to a temporary table first, because COPY itself cannot skip duplicates.
// One call is one transaction: all of its batches land or none do. An import
// calls it once per slice, so a cancelled import keeps its finished slices.
func (s *Store) AddGames(ctx context.Context, userID, site string, next func() ([]features.Row, error)) (added int64, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `CREATE TEMP TABLE incoming (LIKE games) ON COMMIT DROP`); err != nil {
			return err
		}
		for {
			rows, err := next()
			if err != nil {
				return err
			}
			if len(rows) == 0 {
				break
			}
			_, err = tx.CopyFrom(ctx, pgx.Identifier{"incoming"}, gameColumns, pgx.CopyFromSlice(len(rows), func(i int) ([]any, error) {
				r := &rows[i]
				return []any{
					userID, site, r.GameID, r.UTCStart, r.Speed, r.BaseSeconds, r.IncrementSeconds, r.PlayerKey, r.OpponentKey,
					r.Color, r.Rating, r.OpponentRating, r.RatingDiff, r.Score, r.Termination, r.ECO, r.Opening, r.Plies,
					r.ClockStartS, r.ClockEndS, r.MinClockFraction, r.MovesUnder10Pct, r.LostOnTime, r.Mated, r.MovesSAN,
				}, nil
			}))
			if err != nil {
				return err
			}
		}
		tag, err := tx.Exec(ctx, `INSERT INTO games SELECT * FROM incoming ON CONFLICT DO NOTHING`)
		added = tag.RowsAffected()
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("add games: %w", err)
	}
	return added, nil
}

// LastStart is the start of the newest game stored for the user on a site, or the
// zero time if there is none.
func (s *Store) LastStart(ctx context.Context, userID, site string) (time.Time, error) {
	var last *time.Time // max of no rows is NULL
	if err := s.pool.QueryRow(ctx, `SELECT max(utc_start) FROM games WHERE user_id = $1 AND site = $2`, userID, site).Scan(&last); err != nil {
		return time.Time{}, fmt.Errorf("read last game start: %w", err)
	}
	if last == nil {
		return time.Time{}, nil
	}
	return last.UTC(), nil
}

// Games returns the user's rows for a site, both players' sides, with only the
// columns the session rules read.
func (s *Store) Games(ctx context.Context, userID, site string) ([]features.Row, error) {
	rows, err := s.pool.Query(ctx, `SELECT game_id, color, player_key, utc_start, base_seconds, increment_seconds, rating,
		opponent_rating, score, termination, plies, clock_start_s, clock_end_s, lost_on_time
		FROM games WHERE user_id = $1 AND site = $2`, userID, site)
	if err != nil {
		return nil, fmt.Errorf("read games: %w", err)
	}
	games, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (features.Row, error) {
		var r features.Row
		err := row.Scan(&r.GameID, &r.Color, &r.PlayerKey, &r.UTCStart, &r.BaseSeconds, &r.IncrementSeconds, &r.Rating,
			&r.OpponentRating, &r.Score, &r.Termination, &r.Plies, &r.ClockStartS, &r.ClockEndS, &r.LostOnTime)
		return r, err
	})
	if err != nil {
		return nil, fmt.Errorf("read games: %w", err)
	}
	return games, nil
}

// SaveProfile replaces the user's cells for a site.
func (s *Store) SaveProfile(ctx context.Context, userID, site string, cells []tilt.Cell) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM profiles WHERE user_id = $1 AND site = $2`, userID, site); err != nil {
			return err
		}
		for _, c := range cells {
			if _, err := tx.Exec(ctx, `INSERT INTO profiles (user_id, site, speed_class, dimension, band, games, mean, variance)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, userID, site, c.SpeedClass, c.Dimension, c.Band, c.Games, c.Mean, c.Variance); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("save profile: %w", err)
	}
	return nil
}

// Profile returns the user's cells for a site and when they were computed. No
// cells means no import has finished yet.
func (s *Store) Profile(ctx context.Context, userID, site string) (cells []tilt.Cell, computed time.Time, err error) {
	rows, err := s.pool.Query(ctx, `SELECT speed_class, dimension, band, games, mean, variance, computed_at
		FROM profiles WHERE user_id = $1 AND site = $2`, userID, site)
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("read profile: %w", err)
	}
	cells, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (tilt.Cell, error) {
		var c tilt.Cell
		err := row.Scan(&c.SpeedClass, &c.Dimension, &c.Band, &c.Games, &c.Mean, &c.Variance, &computed)
		return c, err
	})
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("read profile: %w", err)
	}
	return cells, computed, nil
}

// CellKey names a cell without its values.
type CellKey struct{ SpeedClass, Dimension, Band string }

// CohortCurves returns the population prior of each cell; empty until the
// holdout confirmation (D80).
func (s *Store) CohortCurves(ctx context.Context) (map[CellKey]tilt.Prior, error) {
	rows, err := s.pool.Query(ctx, `SELECT speed_class, dimension, band, mu, tau2 FROM cohort_curves`)
	if err != nil {
		return nil, fmt.Errorf("read cohort curves: %w", err)
	}
	curves := map[CellKey]tilt.Prior{}
	var k CellKey
	var p tilt.Prior
	if _, err := pgx.ForEachRow(rows, []any{&k.SpeedClass, &k.Dimension, &k.Band, &p.Mu, &p.Tau2}, func() error {
		curves[k] = p
		return nil
	}); err != nil {
		return nil, fmt.Errorf("read cohort curves: %w", err)
	}
	return curves, nil
}
