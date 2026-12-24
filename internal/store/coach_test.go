package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/ryanphan07/zugzwang/internal/store"
	"github.com/ryanphan07/zugzwang/internal/store/storetest"
)

func TestCurrentSessionAndTotals(t *testing.T) {
	s, db := storetest.New(t)
	ctx := context.Background()
	start := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	for _, user := range []string{"alice", "bob"} {
		if _, err := db.Exec(ctx, `INSERT INTO users (lichess_id) VALUES ($1)`, user); err != nil {
			t.Fatal(err)
		}
	}
	add := func(user, game string, minute int, score, expected float64, streak, session any) {
		t.Helper()
		if _, err := db.Exec(ctx, `INSERT INTO game_points VALUES ($1, 'lichess', $2, 'white', $3, 'blitz', $4, $5, $5::float8 - $4::float8, $6, $7, $7::int IS NOT NULL)`,
			user, game, start.Add(time.Duration(minute)*time.Minute), expected, score, streak, session); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := s.CurrentSession(ctx, "alice", "lichess"); err != nil || len(got.Points) != 0 || got.Excluded != 0 || !got.End.IsZero() {
		t.Fatalf("before any game = %+v, %v", got, err)
	}
	if got, err := s.SinceFollowing(ctx, "alice", "lichess"); err != nil || got != (store.Totals{}) {
		t.Fatalf("totals before any game = %+v, %v", got, err)
	}

	add("alice", "old-excluded", 0, 0, 0.5, nil, nil)
	add("alice", "a", 1, 1, 0.5, 0, 1)
	add("alice", "c", 63, 0, 0.25, 1, 2) // inserted out of order
	add("alice", "b", 61, 0, 0.5, 0, 2)
	add("alice", "excluded", 62, 0, 0.5, nil, nil)
	add("bob", "z", 90, 1, 0.5, 0, 7)
	add("bob", "y", 91, 0, 0.5, nil, nil)
	end := start.Add(65 * time.Minute)
	if _, err := db.Exec(ctx, `INSERT INTO player_state (user_id, site, state) VALUES ('alice', 'lichess', jsonb_build_object('session', jsonb_build_object('end_s', $1::bigint)))`,
		end.Unix()); err != nil {
		t.Fatal(err)
	}

	got, err := s.CurrentSession(ctx, "alice", "lichess")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Points) != 2 || got.Points[0].Expected != 0.5 || got.Points[1].Expected != 0.25 || got.Points[1].StreakBefore != 1 {
		t.Errorf("points = %+v, want the second session's two, in time order", got.Points)
	}
	if got.Excluded != 1 || !got.End.Equal(end) {
		t.Errorf("excluded = %d, end = %v; want 1 and %v", got.Excluded, got.End, end)
	}
	totals, err := s.SinceFollowing(ctx, "alice", "lichess")
	want := store.Totals{Games: 3, Score: 1, Expected: 1.25, Variance: 0.25 + 0.25 + 0.1875}
	if err != nil || totals != want {
		t.Errorf("totals = %+v, %v; want %+v", totals, err, want)
	}
}

func TestSetFollowing(t *testing.T) {
	s, db := storetest.New(t)
	ctx := context.Background()
	for _, user := range []string{"alice", "bob"} {
		if _, err := db.Exec(ctx, `INSERT INTO users (lichess_id) VALUES ($1)`, user); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Date(2026, 10, 2, 12, 0, 0, 0, time.UTC)
	set := func(on bool) {
		t.Helper()
		if err := s.SetFollowing(ctx, "alice", on); err != nil {
			t.Fatal(err)
		}
		if got, err := s.Following(ctx, "alice"); err != nil || got != on {
			t.Fatalf("Following = %v, %v; want %v", got, err, on)
		}
	}
	mark := func(user string, initial time.Time) time.Time {
		t.Helper()
		at, err := s.FollowMark(ctx, user, "lichess", initial)
		if err != nil {
			t.Fatal(err)
		}
		return at
	}
	set(true)
	mark("alice", old)
	mark("bob", old)
	set(true) // already on: the mark stays
	if at := mark("alice", old.Add(time.Hour)); !at.Equal(old) {
		t.Errorf("turning on while on moved the mark to %v", at)
	}
	set(false)
	if at := mark("alice", old.Add(time.Hour)); !at.Equal(old) {
		t.Errorf("turning off moved the mark to %v", at)
	}
	set(true)
	if at := mark("alice", old.Add(2*time.Hour)); !at.Equal(old.Add(2 * time.Hour)) {
		t.Errorf("off then on kept the mark at %v", at)
	}
	if at := mark("bob", old.Add(time.Hour)); !at.Equal(old) {
		t.Errorf("another player's mark moved to %v", at)
	}
}
