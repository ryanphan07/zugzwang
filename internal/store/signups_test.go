package store_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ryanphan07/zugzwang/internal/store"
	"github.com/ryanphan07/zugzwang/internal/store/storetest"
)

// signups reads the counts and adds up the days, so a test that crosses UTC
// midnight still sees the same total.
func signups(t *testing.T, s *store.Store) (total, accounts, following int) {
	t.Helper()
	got, err := s.Signups(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range got.Days {
		total += d.Players
	}
	return total, got.AccountsNow, got.FollowingNow
}

func TestSignupsCountFirstSignIns(t *testing.T) {
	s, db := storetest.New(t)
	later := time.Now().Add(time.Hour)
	check := func(step string, total, accounts, following int) {
		t.Helper()
		if gt, ga, gf := signups(t, s); gt != total || ga != accounts || gf != following {
			t.Errorf("%s: total, accounts, following = %d, %d, %d; want %d, %d, %d", step, gt, ga, gf, total, accounts, following)
		}
	}
	check("before anyone", 0, 0, 0)
	signIn(t, s, "alice", "t1", "s1", later)
	signIn(t, s, "bob", "t2", "s2", later)
	check("two players", 2, 2, 0)
	// The day is the UTC day the user was created on.
	if n := count(t, db, `SELECT count(*) FROM users WHERE (created_at AT TIME ZONE 'UTC')::date NOT IN (SELECT day FROM signup_days)`); n != 0 {
		t.Errorf("%d users were counted on another day", n)
	}
	signIn(t, s, "alice", "t3", "s3", later)
	check("a second sign-in", 2, 2, 0)
	if _, err := db.Exec(ctx, `UPDATE users SET following = true WHERE lichess_id = 'bob'`); err != nil {
		t.Fatal(err)
	}
	check("following on", 2, 2, 1)
	if err := s.DeleteUser(ctx, "alice"); err != nil {
		t.Fatal(err)
	}
	check("after delete", 2, 1, 1)
	signIn(t, s, "alice", "t4", "s4", later)
	check("back again", 3, 2, 1)
	// bob's session hash is taken, so carol's sign-in fails after the count.
	if _, err := s.SignIn(ctx, "carol", []byte("t5"), []byte("s2"), later); err == nil {
		t.Fatal("sign-in with a used session hash succeeded")
	}
	check("a failed sign-in", 3, 2, 1)
}

func TestSignupsCountConcurrentSignIns(t *testing.T) {
	s, _ := storetest.New(t)
	later := time.Now().Add(time.Hour)
	const players = 20
	var wg sync.WaitGroup
	for i := range players {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id := fmt.Sprint("player", i)
			if _, err := s.SignIn(ctx, id, []byte("t"), []byte(id), later); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if total, accounts, _ := signups(t, s); total != players || accounts != players {
		t.Errorf("total, accounts = %d, %d; want %d", total, accounts, players)
	}
}

// The migration's own SQL, run over users that existed before it.
func TestSignupDaysMigrationFill(t *testing.T) {
	s, db := storetest.New(t)
	fill, err := os.ReadFile("migrations/0005_signup_days.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		`DROP TABLE signup_days`,
		// In Tokyo, the first two of these are on the next day.
		`INSERT INTO users (lichess_id, created_at) VALUES ('a', '2026-10-01 23:59:00+00'),
			('b', '2026-10-01 15:30:00+00'), ('c', '2026-10-03 12:00:00+00')`,
		`SET TIME ZONE 'Asia/Tokyo'`,
		string(fill),
	} {
		if _, err := db.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Signups(ctx)
	if err != nil {
		t.Fatal(err)
	}
	day := func(d int) time.Time { return time.Date(2026, 10, d, 0, 0, 0, 0, time.UTC) }
	if want := []store.SignupDay{{Day: day(1), Players: 2}, {Day: day(3), Players: 1}}; !reflect.DeepEqual(got.Days, want) {
		t.Errorf("days = %v, want %v", got.Days, want)
	}
}

// The table must stay free of anything about who signed in.
func TestSignupDaysHoldsOnlyDayAndCount(t *testing.T) {
	_, db := storetest.New(t)
	var columns []string
	if err := db.QueryRow(ctx, `SELECT array_agg(column_name::text ORDER BY ordinal_position)
		FROM information_schema.columns WHERE table_name = 'signup_days'`).Scan(&columns); err != nil {
		t.Fatal(err)
	}
	if want := []string{"day", "players"}; !reflect.DeepEqual(columns, want) {
		t.Errorf("columns = %v, want %v", columns, want)
	}
}

func TestSignupsWithoutTheTable(t *testing.T) {
	s, db := storetest.New(t)
	if _, err := db.Exec(ctx, `DROP TABLE signup_days`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Signups(ctx); !errors.Is(err, store.ErrNoSignupDays) {
		t.Errorf("error = %v, want ErrNoSignupDays", err)
	}
}

// What both signups commands print, read through a URL as they read it.
func TestPrintSignups(t *testing.T) {
	s, conn := storetest.New(t)
	ctx := context.Background()
	if _, err := s.SignIn(ctx, "alice", []byte("t"), []byte("h"), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := store.PrintSignups(ctx, conn.Config().ConnString(), &out); err != nil {
		t.Fatal(err)
	}
	if want := " 1\nfirst_signins_total 1\naccounts_now 1\nfollowing_now 0\n"; !strings.Contains(out.String(), want) {
		t.Errorf("missing %q in:\n%s", want, &out)
	}
}
