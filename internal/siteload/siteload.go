// Package siteload fills a throwaway database with synthetic players for the
// site's load test (loadtest/site). Nothing here talks to Lichess or Chess.com.
package siteload

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	mrand "math/rand/v2"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ryanphan07/zugzwang/internal/auth"
	"github.com/ryanphan07/zugzwang/internal/history"
	"github.com/ryanphan07/zugzwang/internal/store"
	"github.com/ryanphan07/zugzwang/internal/tilt"
)

// Database is the only database Seed writes to, apart from the test helper's.
const Database = "zz_siteload"

// seed fixes the synthetic cell values, so every run serves the same pages.
const seed = 1

// Seed migrates the database and gives each of the players load-00000, load-00001
// and so on one session and a full set of profile cells. It returns the session
// cookie values in player order.
func Seed(ctx context.Context, databaseURL string, players int) ([]string, error) {
	if players < 1 {
		return nil, errors.New("players must be at least 1")
	}
	if err := checkDatabase(databaseURL); err != nil {
		return nil, err
	}
	db, err := store.Open(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	if _, err := db.Migrate(ctx); err != nil {
		return nil, err
	}

	values := mrand.New(mrand.NewPCG(seed, seed))
	expires := time.Now().Add(auth.SessionLife)
	cookies := make([]string, players)
	for i := range cookies {
		user := fmt.Sprintf("load-%05d", i)
		id := make([]byte, 32)
		rand.Read(id)
		hash := sha256.Sum256(id) // what auth.Cookies.Session looks up
		// The token is a placeholder: the profile page never reads it.
		if _, err := db.SignIn(ctx, user, []byte("synthetic"), hash[:], expires); err != nil {
			return nil, err
		}
		if err := db.SaveProfile(ctx, user, history.SiteLichess, cells(values)); err != nil {
			return nil, err
		}
		cookies[i] = base64.RawURLEncoding.EncodeToString(id)
	}
	return cookies, nil
}

// checkDatabase refuses, before anything connects, a URL that does not name a
// load-test or test database, so the seeder cannot fill a real one.
func checkDatabase(databaseURL string) error {
	// ParseConfig resolves the name pgx would actually use (path, dbname= or
	// PGDATABASE). Its error is dropped because it can quote the URL.
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return errors.New("ZZ_DATABASE_URL is not a valid Postgres URL")
	}
	if name := cfg.ConnConfig.Database; name != Database && !strings.HasPrefix(name, "zz_test_") {
		return fmt.Errorf("refusing to seed: the database name must be %s", Database)
	}
	return nil
}

// cells returns every cell a profile has, with made-up numbers in each.
func cells(r *mrand.Rand) []tilt.Cell {
	cells := tilt.Cells(nil, "") // every cell, all empty
	for i := range cells {
		cells[i].Games = 20 + r.IntN(500)
		cells[i].Mean = r.Float64()*0.1 - 0.05
		cells[i].Variance = 0.15 + r.Float64()*0.1
	}
	return cells
}
