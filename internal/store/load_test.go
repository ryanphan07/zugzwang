package store_test

import (
	"context"
	"errors"
	"testing"

	"github.com/ryanphan07/zugzwang/internal/store"
	"github.com/ryanphan07/zugzwang/internal/store/storetest"
)

func TestResetSyntheticUsers(t *testing.T) {
	ctx := context.Background()
	db, conn := storetest.New(t)
	users := func() (ids []string) {
		t.Helper()
		if err := conn.QueryRow(ctx, `SELECT coalesce(array_agg(lichess_id ORDER BY lichess_id), '{}') FROM users`).Scan(&ids); err != nil {
			t.Fatal(err)
		}
		return ids
	}
	if err := db.ResetSyntheticUsers(ctx, "load.", []string{"load.1", "load.2"}); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `INSERT INTO player_state (user_id, site, state) VALUES ('load.1', 'lichess', '{}')`); err != nil {
		t.Fatal(err)
	}
	if err := db.ResetSyntheticUsers(ctx, "load.", []string{"load.3"}); err != nil {
		t.Fatal(err)
	}
	var states int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM player_state`).Scan(&states); err != nil {
		t.Fatal(err)
	}
	if got := users(); len(got) != 1 || got[0] != "load.3" || states != 0 {
		t.Errorf("after a second run: users %v, %d states", got, states)
	}

	// A database with a real player is left as it was.
	if _, err := conn.Exec(ctx, `INSERT INTO users (lichess_id) VALUES ('someone')`); err != nil {
		t.Fatal(err)
	}
	if err := db.ResetSyntheticUsers(ctx, "load.", []string{"load.4"}); !errors.Is(err, store.ErrRealUsers) {
		t.Errorf("got %v", err)
	}
	if got := users(); len(got) != 2 {
		t.Errorf("users changed: %v", got)
	}
	if err := db.ResetSyntheticUsers(ctx, "", nil); err == nil || len(users()) != 2 {
		t.Errorf("an empty prefix: %v", err)
	}
}
