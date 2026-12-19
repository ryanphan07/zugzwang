// Package storetest gives database tests their own migrated Postgres database.
package storetest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/ryanphan07/zugzwang/internal/store"
)

// New creates a database on the server ZZ_TEST_DATABASE_URL names and drops it
// when the test ends, so tests never touch the site's own data and packages can
// run in parallel. Without the variable the test is skipped (make check sets it).
// It also returns a direct connection, for assertions the Store has no query for.
func New(t *testing.T) (*store.Store, *pgx.Conn) {
	t.Helper()
	server := os.Getenv("ZZ_TEST_DATABASE_URL")
	if server == "" {
		t.Skip("ZZ_TEST_DATABASE_URL is unset; make check starts Postgres and sets it")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, server)
	if err != nil {
		t.Fatalf("connect to ZZ_TEST_DATABASE_URL: %v", err)
	}
	t.Cleanup(func() { admin.Close(ctx) })
	suffix := make([]byte, 8)
	rand.Read(suffix)
	name := "zz_test_" + hex.EncodeToString(suffix)
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
	})

	u, err := url.Parse(server)
	if err != nil {
		t.Fatal("ZZ_TEST_DATABASE_URL is not a URL")
	}
	u.Path = "/" + name
	s, err := store.Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if _, err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close(ctx) })
	return s, conn
}
