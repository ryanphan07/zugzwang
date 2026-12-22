package stream

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/ryanphan07/zugzwang/internal/features"
	"github.com/ryanphan07/zugzwang/internal/store"
	"github.com/ryanphan07/zugzwang/internal/stream/streamtest"
	_ "github.com/ryanphan07/zugzwang/internal/testflag" // defines -update
	"github.com/ryanphan07/zugzwang/internal/tilt"
)

// pair is one game: the row of player "me", who has white, and the opponent's.
func pair(id string, minute int, score float64) (me, opp features.Row) {
	start, end := int32(60), int32(30)
	me = features.Row{
		GameID: id, Color: "white", PlayerKey: "me", OpponentKey: "opp", UTCStart: time.Date(2026, 10, 1, 12, minute, 0, 0, time.UTC),
		BaseSeconds: 60, Rating: 1500, OpponentRating: 1500, Score: score, Termination: "Normal", Plies: 40,
		ClockStartS: &start, ClockEndS: &end, MovesSAN: "e4 e5",
	}
	opp = me
	opp.Color, opp.PlayerKey, opp.OpponentKey, opp.Score = "black", "opp", "me", 1-score
	return me, opp
}

func TestPlayerState(t *testing.T) {
	a, aOpp := pair("a", 0, 0)
	b, bOpp := pair("b", 5, 0)
	c, cOpp := pair("c", 10, 1)
	x, xOpp := pair("x", 7, 0)
	x.Termination, xOpp.Termination = "Rules infraction", "Rules infraction"
	for _, tc := range []struct {
		name    string
		rows    []features.Row
		want    string // game:streak:session of each point, "-" for an excluded one
		counts  Counts
		pending int
	}{
		{"in order", []features.Row{a, aOpp, bOpp, b, c, cOpp}, "a:0:1 b:1:1 c:2:1", Counts{Scored: 3}, 0},
		{"interleaved", []features.Row{a, b, aOpp, bOpp}, "a:0:1 b:1:1", Counts{Scored: 2}, 0},
		{"one row waits", []features.Row{a, aOpp, b}, "a:0:1", Counts{Scored: 1}, 1},
		{"game sent twice", []features.Row{a, aOpp, a, aOpp, b, bOpp, a, aOpp}, "a:0:1 b:1:1", Counts{Scored: 2, Duplicate: 2}, 0},
		{"row sent twice", []features.Row{a, a, aOpp, aOpp}, "a:0:1", Counts{Scored: 1, Duplicate: 1}, 0},
		{"late game", []features.Row{b, bOpp, aOpp, a}, "b:0:1", Counts{Scored: 1, Late: 1}, 0},
		{"overtaken while waiting", []features.Row{a, b, bOpp, aOpp}, "b:0:1", Counts{Scored: 1, Unpaired: 1}, 0},
		{"excluded loss leaves the streak", []features.Row{a, aOpp, x, xOpp, c, cOpp}, "a:0:1 x:- c:1:1", Counts{Scored: 2, Excluded: 1}, 0},
		{"late after an excluded loss", []features.Row{x, xOpp, a, aOpp}, "x:-", Counts{Excluded: 1, Late: 1}, 0},
	} {
		var s playerState
		var n Counts
		var got []string
		scored := map[string]bool{}
		for _, r := range tc.rows {
			before, _ := json.Marshal(s)
			point, changed := s.add(r, "me", scored[r.GameID], &n)
			after, _ := json.Marshal(s)
			if changed != (string(before) != string(after)) {
				t.Errorf("%s: changed = %v, but the state went from %s to %s", tc.name, changed, before, after)
			}
			if point == nil {
				continue
			}
			scored[point.GameID] = true
			if point.Color != "white" {
				t.Errorf("%s: scored the opponent's side of %s", tc.name, point.GameID)
			}
			if point.InAnalysis {
				got = append(got, fmt.Sprintf("%s:%d:%d", point.GameID, *point.StreakBefore, *point.SessionNo))
			} else {
				got = append(got, point.GameID+":-")
			}
		}
		if strings.Join(got, " ") != tc.want || n != tc.counts || len(s.Pending) != tc.pending {
			t.Errorf("%s: points %v, counts %+v, %d waiting; want %s, %+v, %d", tc.name, got, n, len(s.Pending), tc.want, tc.counts, tc.pending)
		}
	}
}

func TestPendingIsBounded(t *testing.T) {
	var s playerState
	var n Counts
	for i := range maxPending + 5 {
		r, _ := pair(fmt.Sprint("g", i), i, 0)
		s.add(r, "me", false, &n)
	}
	if len(s.Pending) != maxPending || n.Unpaired != 5 {
		t.Errorf("%d games wait and %d were given up on; want %d and 5", len(s.Pending), n.Unpaired, maxPending)
	}
}

// expected is what the profile's rules say about the same rows: tilt.Build over
// the whole history, with sessions numbered per player in time order.
func expected(rows []features.Row, own string) map[string]store.GamePoint {
	points := map[string]store.GamePoint{}
	no, last := 0, ""
	for _, g := range tilt.Build(rows) {
		if g.PlayerKey != own {
			continue
		}
		if g.SessionID != last {
			no, last = no+1, g.SessionID
		}
		streak, session := g.Streak, no
		p := store.GamePoint{Color: g.Color, Start: g.Start, SpeedClass: g.SpeedClass, Expected: g.Expected, Score: g.Score, Residual: g.Residual,
			StreakBefore: &streak, SessionNo: &session, InAnalysis: true}
		p.GameID = g.GameID
		points[g.GameID] = p
	}
	return points
}

// Storing the state and reading it back after every row, as a crash between any
// two batches would, scores a history exactly like tilt.Build over all of it.
func TestStoredStateMatchesBuild(t *testing.T) {
	rows := streamtest.Games(rand.New(rand.NewPCG(1, 2)), "me", 400)
	want := expected(rows, "me")
	var s playerState
	var n Counts
	for _, r := range rows {
		point, _ := s.add(r, "me", false, &n)
		data, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		s = playerState{}
		if err := json.Unmarshal(data, &s); err != nil {
			t.Fatal(err)
		}
		if point == nil || !point.InAnalysis {
			continue
		}
		if !reflect.DeepEqual(*point, want[point.GameID]) {
			t.Fatalf("%s: got %+v, want %+v", point.GameID, *point, want[point.GameID])
		}
	}
	if n.Scored != int64(len(want)) || n.Excluded == 0 || n.Scored+n.Excluded != 400 {
		t.Errorf("counts %+v for 400 games, %d of them in sessions", n, len(want))
	}
}

func TestDecode(t *testing.T) {
	good, _ := pair("a", 0, 0)
	encode := func(change func(m *message)) []byte {
		row := good
		m := message{V: version, UserID: "ann", Site: "lichess", Row: &row}
		change(&m)
		data, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	for _, tc := range []struct {
		name  string
		value []byte
		want  string
	}{
		{"good", encode(func(*message) {}), ""},
		{"empty", nil, rejectUndecodable},
		{"not JSON", []byte("e4 e5"), rejectUndecodable},
		{"wrong type", []byte(`{"v":1,"user_id":"ann","site":"lichess","row":{"rating":"high"}}`), rejectUndecodable},
		{"next version, another shape", []byte(`{"v":2,"row":[1,2]}`), rejectVersion},
		{"no version", []byte(`{}`), rejectVersion},
		{"no row", encode(func(m *message) { m.Row = nil }), rejectInvalid},
		{"no game", encode(func(m *message) { m.Row.GameID = "" }), rejectInvalid},
		{"no start", encode(func(m *message) { m.Row.UTCStart = time.Time{} }), rejectInvalid},
		{"color", encode(func(m *message) { m.Row.Color = "red" }), rejectInvalid},
		{"score", encode(func(m *message) { m.Row.Score = 2 }), rejectInvalid},
		{"another player's key", encode(func(m *message) { m.UserID = "bob" }), rejectInvalid},
		{"another site", encode(func(m *message) { m.Site = "fics" }), rejectInvalid},
		{"NUL, which Postgres refuses", encode(func(m *message) { m.Row.GameID = "a\x00" }), rejectInvalid},
	} {
		if _, got := decode(&kgo.Record{Key: recordKey("ann", "lichess"), Value: tc.value}); got != tc.want {
			t.Errorf("%s: rejected as %q, want %q", tc.name, got, tc.want)
		}
	}
}
