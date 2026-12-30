package web

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ryanphan07/zugzwang/internal/features"
	"github.com/ryanphan07/zugzwang/internal/follow"
	"github.com/ryanphan07/zugzwang/internal/history"
	"github.com/ryanphan07/zugzwang/internal/stream"
	"github.com/ryanphan07/zugzwang/internal/stream/streamtest"
	"github.com/ryanphan07/zugzwang/internal/testflag"
)

const (
	offText   = "Turn this on and Zugzwang reads each rated Lichess game after it ends. It never acts during a game."
	noGames   = "No finished games yet. Your next rated game will show up here after it ends."
	oneGame   = "One game says almost nothing about how you are playing."
	runOver   = "Your losing run is over."
	tooFew    = "After 10 games this page also compares your longer run."
	lostRun   = "You have lost 3 in a row. For 3 games picked in advance with these ratings, that happens at most about 1 time in 8 by chance. Across Lichess, players scored less than 1 point per 100 games below their usual level after losing runs. This page cannot tell you whether to stop."
	longRun   = "Since you turned this on: 4.5 from 10 games, predicted 5.00. With these ratings, chance alone moves that by up to about 3.1 points either way. Ratings adjust to your results, so over a long time these two numbers stay close for almost everyone."
	refreshed = `<meta http-equiv="refresh" content="15">`
)

// point inserts one of the signed-in player's scored games, minutes ago.
func (w *world) point(game string, minutesAgo int, score, expected float64, streak, session any) {
	w.t.Helper()
	if _, err := w.db.Exec(context.Background(), `INSERT INTO game_points VALUES ($1, 'lichess', $2, 'white', $3, 'blitz', $4, $5, $5::float8 - $4::float8, $6, $7, $7::int IS NOT NULL)`,
		me, game, time.Now().Add(-time.Duration(minutesAgo)*time.Minute), expected, score, streak, session); err != nil {
		w.t.Fatal(err)
	}
}

// endedAt stores the tracker's estimate of the last game's end.
func (w *world) endedAt(minutesAgo int) {
	w.t.Helper()
	if _, err := w.db.Exec(context.Background(), `INSERT INTO player_state (user_id, site, state)
		VALUES ($1, 'lichess', jsonb_build_object('session', jsonb_build_object('end_s', $2::bigint)))
		ON CONFLICT (user_id, site) DO UPDATE SET state = excluded.state`,
		me, time.Now().Add(-time.Duration(minutesAgo)*time.Minute).Unix()); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) session(want, not []string) {
	w.t.Helper()
	status, page := w.get("/session")
	if status != http.StatusOK {
		w.t.Fatalf("session = %d", status)
	}
	for _, s := range want {
		if !strings.Contains(page, s) {
			w.t.Errorf("page lacks %q:\n%s", s, page)
		}
	}
	for _, s := range not {
		if strings.Contains(page, s) {
			w.t.Errorf("page has %q:\n%s", s, page)
		}
	}
}

func (w *world) turn(on string) (int, string) {
	w.t.Helper()
	return w.body(w.browser.PostForm(w.url+"/following", url.Values{"on": {on}}))
}

func TestSessionPage(t *testing.T) {
	w := newWorld(t, "")
	resp, err := w.newBrowser().Get(w.url + "/session")
	if status, page := w.body(resp, err); status != http.StatusOK || resp.Request.URL.Path != "/" || !strings.Contains(page, "Sign in with Lichess") {
		t.Errorf("signed out: %d at %s, want a redirect to /", status, resp.Request.URL.Path)
	}
	w.get("/auth/login")
	w.profile()

	w.session([]string{offText, "Follow my games", `href="/session">This session`, "<h1>This session</h1>"},
		[]string{"http-equiv", "Stop following", noGames, tooFew, "Your ratings predicted"})

	req, _ := http.NewRequest(http.MethodPost, w.url+"/following", strings.NewReader("on=true"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "http://localhost:9999")
	if status, _ := w.body(w.browser.Do(req)); status != http.StatusForbidden {
		t.Errorf("another origin's post = %d", status)
	}
	if status, _ := w.turn("yes"); status != http.StatusBadRequest {
		t.Errorf("on=yes = %d", status)
	}
	w.session([]string{offText}, []string{"Stop following"}) // neither post changed anything

	if status, page := w.turn("true"); status != http.StatusOK || !strings.Contains(page, "Stop following") {
		t.Errorf("turning on = %d:\n%s", status, page)
	}
	w.session([]string{refreshed, noGames, tooFew}, []string{offText, "Your ratings predicted"})

	w.point("g1", 20, 0, 0.47125, 0, 1)
	w.endedAt(19)
	w.session([]string{"<h1>This session</h1>", "0 from 1 game. Your ratings predicted 0.47.", oneGame, tooFew},
		[]string{noGames, "in a row.", runOver, "left out"})

	w.point("g2", 15, 0, 0.5, 1, 1)
	w.point("g3", 10, 0, 0.52157, 2, 1)
	w.session([]string{"0 from 3 games. Your ratings predicted 1.49.", lostRun}, []string{oneGame, runOver})

	w.point("x1", 9, 0, 0.5, nil, nil)
	w.session([]string{"1 game left out: ended by a rules infraction or not finished normally."}, []string{"games left out"})
	w.point("x2", 8, 0, 0.5, nil, nil)
	w.session([]string{"2 games left out: ended by a rules infraction or not finished normally."}, nil)

	w.point("g4", 5, 1, 0.5, 3, 1)
	w.session([]string{"1 from 4 games. Your ratings predicted 1.99.", runOver}, []string{"in a row."})

	w.endedAt(31)
	w.session([]string{"<h1>Your last session</h1>", "<title>Your last session</title>"}, []string{"<h1>This session</h1>"})

	// Six more games in an earlier session make ten in all: score 1 + 3.5,
	// expected 1.99282 + 3.00718.
	for i, p := range []struct{ score, expected float64 }{{1, 0.5}, {1, 0.5}, {1, 0.5}, {0.5, 0.5}, {0, 0.5}, {0, 0.50718}} {
		w.point(fmt.Sprintf("e%d", i), 600-i, p.score, p.expected, 0, 0)
		if i == 4 {
			w.session([]string{tooFew}, []string{"Since you turned this on:"}) // nine games
		}
	}
	w.session([]string{longRun, "1 from 4 games."}, []string{tooFew})

	w.turn("false")
	w.session([]string{offText, "Follow my games", "1 from 4 games."}, []string{"http-equiv", "Stop following"})

	resp, err = w.browser.Get(w.url + "/session")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	want := "default-src 'none'; style-src 'self'; img-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"
	if got := resp.Header.Get("Content-Security-Policy"); got != want {
		t.Errorf("Content-Security-Policy = %q", got)
	}
}

func TestSessionFollowState(t *testing.T) {
	const (
		connected  = "Connected to Lichess."
		connecting = "Connecting to Lichess. This can take a minute."
		full       = "Zugzwang can only follow a limited number of players at once, and every place is taken, so you are on the waiting list. If Zugzwang has followed you since you last turned following on, games you finish while waiting are added once a place is free. If not, games you finish before then are not added."
	)
	var state atomic.Int32
	w := newWorld(t, "", func(o *Options) {
		o.FollowState = func(user string) follow.State {
			if user != me {
				t.Errorf("asked for the state of %q", user)
			}
			return follow.State(state.Load())
		}
	})
	w.get("/auth/login")
	w.profile()
	w.session([]string{offText}, []string{connected, connecting, full})
	w.turn("true")
	for _, tc := range []struct {
		state     follow.State
		want, not []string
	}{
		{follow.Connecting, []string{connecting, noGames}, []string{connected, full}},
		{follow.Connected, []string{connected, noGames}, []string{connecting, full}},
		{follow.Full, []string{full, "Stop following"}, []string{connected, connecting, "No finished games yet"}},
	} {
		state.Store(int32(tc.state))
		w.session(tc.want, tc.not)
	}
	w.turn("false")
	w.session([]string{offText}, []string{connected, connecting, full})
}

// A player's rows go through real Kafka and the tracker, and the page shows
// what came out.
func TestSessionFromKafka(t *testing.T) {
	brokers, _, topic := streamtest.Topic(t)
	w := newWorld(t, "")
	w.get("/auth/login")
	w.profile()

	// The tracker and the producer work on the site's own database.
	db := w.store
	ctx, cancel := context.WithCancel(context.Background())
	tracker := stream.NewTracker(stream.Options{
		Brokers: brokers, Topic: topic, Group: topic, Store: db, SessionTimeout: 6 * time.Second,
		PlayerKey: func(user, _ string) (string, bool) { return features.PlayerKey(testflag.Salt, user), true },
	})
	producer, err := stream.NewProducer(ctx, brokers, topic)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(producer.Close)
	done := make(chan error, 1)
	go func() { done <- tracker.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("tracker: %v", err)
		}
	})

	key := features.PlayerKey(testflag.Salt, me)
	var rows []features.Row
	for i, result := range []float64{1, 0, 0} {
		start, end := int32(180), int32(100)
		r := features.Row{
			GameID: fmt.Sprintf("k%d", i), Color: "white", PlayerKey: key, OpponentKey: "opponent",
			UTCStart: time.Now().Add(time.Duration(i-4) * 5 * time.Minute), Speed: "blitz", BaseSeconds: 180,
			Rating: 1500, OpponentRating: 1500, Score: result, Termination: "Normal", Plies: 40,
			ClockStartS: &start, ClockEndS: &end,
		}
		opp := r
		opp.Color, opp.PlayerKey, opp.OpponentKey, opp.Score = "black", "opponent", key, 1-result
		rows = append(rows, r, opp)
	}
	if err := producer.Send(ctx, me, history.SiteLichess, rows); err != nil {
		t.Fatal(err)
	}

	const headline = "1 from 3 games. Your ratings predicted 1.50."
	var page string
	for deadline := time.Now().Add(30 * time.Second); !strings.Contains(page, headline); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no headline %q:\n%s", headline, page)
		}
		_, page = w.get("/session")
	}
	if !strings.Contains(page, "You have lost 2 in a row.") || !strings.Contains(page, "<h1>This session</h1>") {
		t.Errorf("page:\n%s", page)
	}
}
