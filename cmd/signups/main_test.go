package main

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/ryanphan07/zugzwang/internal/store"
)

func TestReport(t *testing.T) {
	day := func(d, players int) store.SignupDay {
		return store.SignupDay{Day: time.Date(2026, 12, d, 0, 0, 0, 0, time.UTC), Players: players}
	}
	const note = "These are first sign-ins, not different people: a player who deleted their data and came back counts again.\n"
	for _, tc := range []struct {
		name string
		in   store.Signups
		want string
	}{
		{"nobody", store.Signups{}, "first_signins_total 0\naccounts_now 0\nfollowing_now 0\n" + note},
		{"two days", store.Signups{Days: []store.SignupDay{day(3, 2), day(5, 4)}, AccountsNow: 5, FollowingNow: 1},
			"2026-12-03 2\n2026-12-05 4\nfirst_signins_total 6\naccounts_now 5\nfollowing_now 1\n" + note},
	} {
		if got := tc.in.Report(); got != tc.want {
			t.Errorf("%s: report =\n%s\nwant\n%s", tc.name, got, tc.want)
		}
	}
}

func TestRunErrorsHideTheURL(t *testing.T) {
	for _, tc := range []struct{ name, url, want string }{
		{"unset", "", "ZZ_DATABASE_URL is not set"},
		{"not a URL", "postgres://someone:hunter2@[bad", "cannot open the database"},
		{"nothing listening", "postgres://someone:hunter2@127.0.0.1:1/secretdb?connect_timeout=2", "cannot open the database"},
	} {
		err := store.PrintSignups(context.Background(), tc.url, io.Discard)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error = %v, want %q", tc.name, err, tc.want)
			continue
		}
		for _, part := range []string{"someone", "hunter2", "secretdb", "127.0.0.1"} {
			if strings.Contains(err.Error(), part) {
				t.Errorf("%s: error shows %q: %v", tc.name, part, err)
			}
		}
	}
}
