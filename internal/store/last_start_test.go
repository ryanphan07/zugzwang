package store_test

import (
	"testing"
	"time"

	"github.com/ryanphan07/zugzwang/internal/store/storetest"
)

func TestLastStartIsPerUserAndSite(t *testing.T) {
	s, _ := storetest.New(t)
	signIn(t, s, "zzfx_me", "t1", "s1", time.Now().Add(time.Hour))
	signIn(t, s, "zzfx_other", "t2", "s2", time.Now().Add(time.Hour))
	last := func() time.Time {
		t.Helper()
		at, err := s.LastStart(ctx, "zzfx_me", "lichess")
		if err != nil {
			t.Fatal(err)
		}
		return at
	}
	add := func(user, site, id string, at time.Time) {
		t.Helper()
		rows := rowsOf(id)
		for i := range rows {
			rows[i].UTCStart = at
		}
		if _, err := s.AddGames(ctx, user, site, once(rows)); err != nil {
			t.Fatal(err)
		}
	}
	if at := last(); !at.IsZero() {
		t.Errorf("LastStart with no games = %v, want zero", at)
	}
	newest := time.Date(2026, 10, 5, 23, 59, 59, 0, time.UTC)
	add("zzfx_me", "lichess", "zzfxLS01", newest)
	add("zzfx_me", "lichess", "zzfxLS02", newest.Add(-48*time.Hour))
	add("zzfx_me", "chesscom", "zzfxLS03", newest.Add(time.Hour))
	add("zzfx_other", "lichess", "zzfxLS04", newest.Add(2*time.Hour))
	if at := last(); !at.Equal(newest) || at.Location() != time.UTC {
		t.Errorf("LastStart = %v, want %v in UTC", at, newest)
	}
}
