package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ryanphan07/zugzwang/internal/features"
	"github.com/ryanphan07/zugzwang/internal/store"
	"github.com/ryanphan07/zugzwang/internal/store/storetest"
	_ "github.com/ryanphan07/zugzwang/internal/testflag" // defines -update
	"github.com/ryanphan07/zugzwang/internal/tilt"
)

var ctx = context.Background()

func rowsOf(ids ...string) []features.Row {
	start, end, low := int32(60), int32(12), 0.2
	var rows []features.Row
	for _, id := range ids {
		w := features.Row{
			GameID: id, UTCStart: time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC), Speed: "bullet", BaseSeconds: 60, PlayerKey: "ka", OpponentKey: "kb",
			Color: "white", Rating: 1500, OpponentRating: 1510, Score: 1, Termination: "Normal", ECO: "C50", Opening: "Italian Game", Plies: 41,
			ClockStartS: &start, ClockEndS: &end, MinClockFraction: &low, MovesSAN: "e4 e5",
		}
		b := w
		b.Color, b.PlayerKey, b.OpponentKey, b.Score, b.ClockStartS, b.ClockEndS, b.MinClockFraction = "black", "kb", "ka", 0, nil, nil, nil
		rows = append(rows, w, b)
	}
	return rows
}

func once(rows []features.Row) func() ([]features.Row, error) {
	return func() ([]features.Row, error) {
		out := rows
		rows = nil
		return out, nil
	}
}

func signIn(t *testing.T, s *store.Store, user, token, session string, expires time.Time) []byte {
	t.Helper()
	old, err := s.SignIn(ctx, user, []byte(token), []byte(session), expires)
	if err != nil {
		t.Fatal(err)
	}
	return old
}

func count(t *testing.T, db *pgx.Conn, sql string, args ...any) (n int) {
	t.Helper()
	if err := db.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestMigrateIsIdempotent(t *testing.T) {
	s, db := storetest.New(t) // migrated once already
	before := count(t, db, `SELECT count(*) FROM schema_migrations`)
	if n, err := s.Migrate(ctx); err != nil || n != 0 {
		t.Errorf("second Migrate applied %d, %v; want 0", n, err)
	}
	if after := count(t, db, `SELECT count(*) FROM schema_migrations`); before == 0 || after != before {
		t.Errorf("schema_migrations went from %d to %d rows", before, after)
	}
}

func TestSessions(t *testing.T) {
	s, _ := storetest.New(t)
	hour := time.Now().Add(time.Hour)
	if old := signIn(t, s, "ann", "t1", "s1", hour); old != nil {
		t.Errorf("first sign-in replaced %q", old)
	}
	if old := signIn(t, s, "ann", "t2", "s2", hour); string(old) != "t1" {
		t.Errorf("second sign-in replaced %q, want t1", old)
	}
	if tok, err := s.Token(ctx, "ann"); err != nil || string(tok) != "t2" {
		t.Errorf("Token = %q, %v", tok, err)
	}
	for _, session := range []string{"s1", "s2"} { // two browsers stay signed in
		if id, err := s.SessionUser(ctx, []byte(session)); err != nil || id != "ann" {
			t.Errorf("SessionUser(%s) = %q, %v", session, id, err)
		}
	}
	signIn(t, s, "bob", "t3", "s3", time.Now().Add(-time.Second))
	for _, session := range []string{"s3", "never"} {
		if _, err := s.SessionUser(ctx, []byte(session)); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("SessionUser(%s) = %v, want ErrNotFound", session, err)
		}
	}
}

func TestReimportAddsNothing(t *testing.T) {
	s, db := storetest.New(t)
	signIn(t, s, "ann", "t", "s", time.Now().Add(time.Hour))
	signIn(t, s, "bob", "t", "s-bob", time.Now().Add(time.Hour))
	for _, step := range []struct {
		user, site string
		rows       []features.Row
		want       int64
	}{
		{"ann", "lichess", rowsOf("g1", "g2"), 4},
		{"ann", "lichess", rowsOf("g1", "g2"), 0},
		{"ann", "lichess", rowsOf("g3", "g2"), 2},
		{"ann", "chesscom", rowsOf("g1"), 2}, // the sites' game IDs never meet
		{"bob", "lichess", rowsOf("g1"), 2},  // the same game in the opponent's history
	} {
		if n, err := s.AddGames(ctx, step.user, step.site, once(step.rows)); err != nil || n != step.want {
			t.Errorf("AddGames(%s, %s) = %d, %v; want %d", step.user, step.site, n, err, step.want)
		}
	}
	if n := count(t, db, `SELECT count(*) FROM games`); n != 10 {
		t.Errorf("games has %d rows, want 10", n)
	}

	got, err := s.Games(ctx, "ann", "chesscom")
	if err != nil {
		t.Fatal(err)
	}
	sort.Slice(got, func(i, j int) bool { return got[i].Color > got[j].Color })
	want := rowsOf("g1")
	for i := range want { // Games leaves out what the session rules do not read
		w := &want[i]
		w.Speed, w.OpponentKey, w.ECO, w.Opening, w.MinClockFraction, w.MovesSAN = "", "", "", "", nil, ""
		got[i].UTCStart = got[i].UTCStart.UTC()
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Games = %+v\nwant %+v", got, want)
	}

	boom := errors.New("boom")
	if _, err := s.AddGames(ctx, "bob", "lichess", func() ([]features.Row, error) { return nil, boom }); !errors.Is(err, boom) {
		t.Errorf("a failing source gave %v", err)
	}
}

func TestProfileAndCohortCurves(t *testing.T) {
	s, db := storetest.New(t)
	signIn(t, s, "ann", "t", "s", time.Now().Add(time.Hour))
	cell := tilt.Cell{SpeedClass: "bullet", Dimension: "streak", Band: "3+", Games: 12, Mean: -0.03, Variance: 0.2}
	for range 2 { // saving again replaces, not adds
		if err := s.SaveProfile(ctx, "ann", "lichess", []tilt.Cell{cell}); err != nil {
			t.Fatal(err)
		}
	}
	got, computed, err := s.Profile(ctx, "ann", "lichess")
	if err != nil || len(got) != 1 || got[0] != cell || time.Since(computed) > time.Minute {
		t.Errorf("Profile = %+v at %v, %v", got, computed, err)
	}
	if none, _, err := s.Profile(ctx, "ann", "chesscom"); err != nil || len(none) != 0 {
		t.Errorf("the other site has %+v, %v", none, err)
	}

	if curves, err := s.CohortCurves(ctx); err != nil || len(curves) != 0 {
		t.Errorf("CohortCurves = %v, %v; want empty before the holdout", curves, err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO cohort_curves VALUES ('bullet', 'streak', '3+', -0.01, 0.0004)`); err != nil {
		t.Fatal(err)
	}
	curves, err := s.CohortCurves(ctx)
	if want := (tilt.Prior{Mu: -0.01, Tau2: 0.0004}); err != nil || curves[store.CellKey{SpeedClass: "bullet", Dimension: "streak", Band: "3+"}] != want {
		t.Errorf("CohortCurves = %v, %v", curves, err)
	}
}

// Every table with a user_id column is found in the catalogue, so a table added
// later cannot be forgotten here.
func TestDeleteUserRemovesEveryRow(t *testing.T) {
	s, db := storetest.New(t)
	for _, user := range []string{"ann", "bob"} {
		signIn(t, s, user, "t", "s-"+user, time.Now().Add(time.Hour))
		if _, err := s.AddGames(ctx, user, "lichess", once(rowsOf("g1"))); err != nil {
			t.Fatal(err)
		}
		if err := s.SaveProfile(ctx, user, "lichess", []tilt.Cell{{SpeedClass: "blitz", Dimension: "gap", Band: "new_session"}}); err != nil {
			t.Fatal(err)
		}
		player := store.PlayerSite{UserID: user, Site: "lichess"}
		if err := s.ApplyStream(ctx, "t", 0, func(_ store.StreamTx, next int64) (*store.StreamBatch, error) {
			return &store.StreamBatch{
				Next:   next + 1,
				Points: []store.GamePoint{{GameKey: store.GameKey{PlayerSite: player, GameID: "g1"}, Color: "white", Start: time.Now(), SpeedClass: "blitz"}},
				States: map[store.PlayerSite]json.RawMessage{player: json.RawMessage(`{}`)},
			}, nil
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.FollowMark(ctx, user, "lichess", time.Now()); err != nil {
			t.Fatal(err)
		}
		if err := s.AddImportJobs(ctx, user, []string{"lichess"}); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := db.Query(ctx, `SELECT table_name FROM information_schema.columns WHERE table_schema = 'public' AND column_name = 'user_id'`)
	if err != nil {
		t.Fatal(err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(tables) != 8 {
		t.Fatalf("tables with user rows = %v, %v; want sessions, tokens, games, profiles, player_state, game_points, follow_marks, import_jobs", tables, err)
	}
	if err := s.DeleteUser(ctx, "ann"); err != nil {
		t.Fatal(err)
	}
	for _, table := range tables {
		name := pgx.Identifier{table}.Sanitize()
		if n := count(t, db, `SELECT count(*) FROM `+name+` WHERE user_id = 'ann'`); n != 0 {
			t.Errorf("%s still has %d of the user's rows", table, n)
		}
		if n := count(t, db, `SELECT count(*) FROM `+name+` WHERE user_id = 'bob'`); n == 0 {
			t.Errorf("%s lost another user's rows", table)
		}
	}
	if n := count(t, db, `SELECT count(*) FROM users`); n != 1 {
		t.Errorf("users has %d rows, want 1", n)
	}
	// An import still running when the user leaves cannot bring rows back.
	if _, err := s.AddGames(ctx, "ann", "lichess", once(rowsOf("g9"))); err == nil {
		t.Error("AddGames stored rows for a deleted user")
	}
}

// A batch that fails leaves nothing behind, its offset included.
func TestApplyStreamIsAllOrNothing(t *testing.T) {
	s, db := storetest.New(t)
	signIn(t, s, "ann", "t", "s", time.Now().Add(time.Hour))
	ann := store.PlayerSite{UserID: "ann", Site: "lichess"}
	apply := func(user string, next int64, fail error) error {
		return s.ApplyStream(ctx, "t", 3, func(store.StreamTx, int64) (*store.StreamBatch, error) {
			point := store.GamePoint{GameKey: store.GameKey{PlayerSite: ann, GameID: "g"}, Color: "white", Start: time.Now(), SpeedClass: "blitz"}
			point.UserID = user
			return &store.StreamBatch{
				Next: next, Points: []store.GamePoint{point}, Rejects: []store.Reject{{Offset: 1, Reason: "r"}},
				States: map[store.PlayerSite]json.RawMessage{ann: json.RawMessage(`{"n": 1}`)},
			}, fail
		})
	}
	boom := errors.New("boom")
	if err := apply("ann", 5, boom); !errors.Is(err, boom) {
		t.Errorf("a failing batch gave %v", err)
	}
	if err := apply("nobody", 5, nil); err == nil {
		t.Error("a point was stored for a user who does not exist")
	}
	if err := apply("ann", 0, nil); err == nil {
		t.Error("a batch that does not move the offset was accepted")
	}
	const all = `SELECT (SELECT count(*) FROM game_points) + (SELECT count(*) FROM player_state) + (SELECT count(*) FROM stream_rejects) + (SELECT count(*) FROM stream_offsets)`
	if n := count(t, db, all); n != 0 {
		t.Errorf("%d rows are left of three failed batches", n)
	}
	if err := apply("ann", 5, nil); err != nil {
		t.Fatal(err)
	}
	if offsets, err := s.StreamOffsets(ctx, "t"); err != nil || len(offsets) != 1 || offsets[3] != 5 || count(t, db, all) != 4 {
		t.Errorf("offsets %v, %v and %d rows; want 5 on partition 3 and 4 rows", offsets, err, count(t, db, all))
	}
}
