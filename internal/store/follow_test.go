package store_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/ryanphan07/zugzwang/internal/store/storetest"
)

func TestFollowFlagAndMark(t *testing.T) {
	s, db := storetest.New(t)
	ctx := context.Background()
	for _, user := range []string{"alice", "bob"} {
		if _, err := s.SignIn(ctx, user, []byte("token-"+user), []byte("session-"+user), time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if ids, err := s.Followed(ctx); err != nil || len(ids) != 0 {
		t.Fatalf("followed after sign-in = %v, %v; following must be off by default", ids, err)
	}
	if n, err := s.FollowingCount(ctx); err != nil || n != 0 {
		t.Fatalf("FollowingCount after sign-in = %d, %v", n, err)
	}
	if _, err := db.Exec(ctx, `UPDATE users SET following = true`); err != nil {
		t.Fatal(err)
	}
	if n, err := s.FollowingCount(ctx); err != nil || n != 2 {
		t.Fatalf("FollowingCount = %d, %v; want 2", n, err)
	}

	// A token the player has since replaced turns nothing off.
	if stopped, err := s.StopFollowing(ctx, "alice", []byte("old-token")); err != nil || stopped {
		t.Fatalf("StopFollowing with a replaced token = %v, %v", stopped, err)
	}
	if stopped, err := s.StopFollowing(ctx, "alice", []byte("token-alice")); err != nil || !stopped {
		t.Fatalf("StopFollowing = %v, %v", stopped, err)
	}
	if ids, err := s.Followed(ctx); err != nil || !slices.Equal(ids, []string{"bob"}) {
		t.Fatalf("followed = %v, %v; want bob", ids, err)
	}
	for user, want := range map[string]bool{"alice": false, "bob": true, "nobody": false} {
		if got, err := s.Following(ctx, user); err != nil || got != want {
			t.Errorf("Following(%s) = %v, %v; want %v", user, got, err, want)
		}
	}

	first := time.Date(2026, 10, 2, 12, 0, 0, 0, time.UTC)
	mark := func(initial time.Time) time.Time {
		t.Helper()
		at, err := s.FollowMark(ctx, "bob", "lichess", initial)
		if err != nil {
			t.Fatal(err)
		}
		return at
	}
	if at := mark(first); !at.Equal(first) {
		t.Errorf("first mark = %v", at)
	}
	if at := mark(first.Add(time.Hour)); !at.Equal(first) {
		t.Errorf("a second read moved the mark to %v", at)
	}
	for _, at := range []time.Time{first.Add(2 * time.Hour), first.Add(time.Hour)} {
		if err := s.AdvanceFollowMark(ctx, "bob", "lichess", at); err != nil {
			t.Fatal(err)
		}
	}
	if at := mark(first); !at.Equal(first.Add(2 * time.Hour)) {
		t.Errorf("mark = %v, want the latest game, never an earlier one", at)
	}
}
