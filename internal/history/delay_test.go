package history

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ryanphan07/zugzwang/internal/sources"
)

var delayStart = time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)

// fakeGame appears in the archive `appears` seconds after the run starts and
// ended `ended` seconds after it (negative: before it).
type fakeGame struct {
	appears, ended int
	class          string
}

// delaySite is a Chess.com archive on a clock that only Sleep moves.
type delaySite struct {
	mu     sync.Mutex
	now    time.Time
	games  []fakeGame
	status func(poll int) int // nil or 0 means answer normally
	polls  int
	sent   []string // If-None-Match of each poll
	want   []string // what it should have been: the last ETag served
	etag   string
	codes  []int
}

func (s *delaySite) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.polls++
	s.sent = append(s.sent, r.Header.Get("If-None-Match"))
	s.want = append(s.want, s.etag)
	reply := func(code int, body string) {
		s.codes = append(s.codes, code)
		w.WriteHeader(code)
		io.WriteString(w, body)
	}
	if s.status != nil {
		if code := s.status(s.polls); code != 0 {
			if code == http.StatusNotFound {
				s.etag = ""
			}
			reply(code, "")
			return
		}
	}
	var games []string
	for i, g := range s.games {
		if s.now.Sub(delayStart) >= time.Duration(g.appears)*time.Second {
			class := g.class
			if class == "" {
				class = "blitz"
			}
			games = append(games, fmt.Sprintf(`{"url":"https://www.chess.com/game/live/%d","time_class":%q,"end_time":%d,"white":{"username":"other_player"}}`,
				900+i, class, delayStart.Unix()+int64(g.ended)))
		}
	}
	etag := fmt.Sprintf(`"%d"`, len(games))
	s.etag = etag
	w.Header().Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		reply(http.StatusNotModified, "")
		return
	}
	reply(http.StatusOK, `{"games":[`+strings.Join(games, ",")+`]}`)
}

type delayResult struct {
	run    DelayRun
	err    error
	out    string // progress, summary, log and error text
	sleeps []time.Duration
}

func runDelay(t *testing.T, s *delaySite, change func(*DelayOptions)) delayResult {
	t.Helper()
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	s.now = delayStart
	var out bytes.Buffer
	var res delayResult
	o := DelayOptions{
		User: me, AllowedUser: me, BaseURL: srv.URL, Games: 5, Interval: 20 * time.Second, Wait: 10 * time.Minute,
		Out: &out, Log: slog.New(slog.NewTextHandler(&out, nil)),
		Now: func() time.Time { s.mu.Lock(); defer s.mu.Unlock(); return s.now },
		Sleep: func(_ context.Context, d time.Duration) error {
			s.mu.Lock()
			defer s.mu.Unlock()
			res.sleeps = append(res.sleeps, d)
			s.now = s.now.Add(d)
			return nil
		},
	}
	if change != nil {
		change(&o)
	}
	res.run, res.err = Delay(context.Background(), sources.New("x@example.org"), o)
	if !res.run.Start.IsZero() {
		WriteDelaySummary(&out, res.run)
	}
	if res.err != nil {
		fmt.Fprintln(&out, res.err)
	}
	res.out = out.String()
	return res
}

func TestDelayMeasuresOnlyTheRunsLiveGames(t *testing.T) {
	s := &delaySite{games: []fakeGame{
		{appears: 0, ended: -500},                // baseline
		{appears: 40, ended: -5},                 // ended before the run
		{appears: 60, ended: 30, class: "daily"}, // not live
		{appears: 100, ended: 30},                // 70 s before the poll that shows it
	}}
	res := runDelay(t, s, nil)
	if res.err != nil {
		t.Fatal(res.err)
	}
	want := []GameDelay{{EndTime: delayStart.Unix() + 30, Upper: 70, Lower: 50}}
	if !slices.Equal(res.run.Games, want) || res.run.Earlier != 1 || !res.run.Complete {
		t.Errorf("run = %+v, want games %+v and 1 earlier", res.run, want)
	}
	if !slices.Equal(s.sent, s.want) || s.sent[0] != "" || !slices.Contains(s.codes, http.StatusNotModified) {
		t.Errorf("If-None-Match = %q, want the last ETag %q and at least one 304", s.sent, s.want)
	}
	// 10 minutes of 20 s polls, with one at the deadline.
	if s.polls != 31 {
		t.Errorf("polls = %d, want 31", s.polls)
	}
	for _, text := range []string{"ready, start playing", "game 1 of 5 seen", "not_seen=4", "verdict=after the session"} {
		if !strings.Contains(res.out, text) {
			t.Errorf("output lacks %q:\n%s", text, res.out)
		}
	}
}

func TestDelayStopsWhenEveryDeclaredGameIsSeen(t *testing.T) {
	var games []fakeGame
	for i := 1; i <= 6; i++ { // one more than declared, all in one poll
		games = append(games, fakeGame{appears: 100, ended: 10 * i})
	}
	s := &delaySite{games: games}
	res := runDelay(t, s, nil)
	if res.err != nil || len(res.run.Games) != 5 || s.polls != 6 {
		t.Fatalf("err = %v, games = %d, polls = %d; want 5 games after 6 polls", res.err, len(res.run.Games), s.polls)
	}
	if !strings.Contains(res.out, "verdict=live") {
		t.Errorf("output:\n%s", res.out)
	}
}

func TestDelayRuleAtItsEdges(t *testing.T) {
	seen := func(upper ...float64) (g []GameDelay) {
		for _, u := range upper {
			g = append(g, GameDelay{Upper: u})
		}
		return g
	}
	for _, c := range []struct {
		name     string
		declared int
		games    []GameDelay
		want     DelaySummary
	}{
		{"120 s is within, 121 s is not", 5, seen(121, 120), DelaySummary{5, 2, 1, 3, 120.5, 121, VerdictAfter}},
		{"3 of 5", 5, seen(30, 60, 90, 300, 400), DelaySummary{5, 5, 3, 0, 90, 400, VerdictLive}},
		{"3 of 6", 6, seen(30, 60, 90), DelaySummary{6, 3, 3, 3, 60, 90, VerdictAfter}},
		{"none seen", 5, nil, DelaySummary{5, 0, 0, 5, 0, 0, VerdictAfter}},
	} {
		if got := SummarizeDelay(c.declared, c.games); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestDelayPollFailures(t *testing.T) {
	fail := func(from, to, code int) func(int) int {
		return func(poll int) int {
			if poll >= from && poll <= to {
				return code
			}
			return 0
		}
	}
	game := []fakeGame{{appears: 200, ended: 190}}
	for _, c := range []struct {
		name     string
		status   func(int) int
		games    int // seen
		polls    int
		complete bool
	}{
		{"404 month, then a first game", func(p int) int {
			if p <= 10 { // the game appears at the 11th poll
				return http.StatusNotFound
			}
			return 0
		}, 1, 31, true},
		{"four failures, then a success", fail(2, 5, http.StatusBadGateway), 1, 31, true},
		{"five in a row", fail(2, 6, http.StatusInternalServerError), 0, 6, false},
		{"another 4xx stops at once", fail(2, 2, http.StatusForbidden), 0, 2, false},
		{"rate limited on every attempt", fail(2, 4, http.StatusTooManyRequests), 0, 4, false},
		{"no poll answered", fail(1, 99, http.StatusBadGateway), 0, 5, false},
	} {
		s := &delaySite{games: game, status: c.status}
		srv := httptest.NewServer(s)
		client := sources.New("x@example.org").WithSleep(func(context.Context, time.Duration) error { return nil })
		s.now = delayStart
		var log bytes.Buffer
		run, err := Delay(context.Background(), client, DelayOptions{
			User: me, AllowedUser: me, BaseURL: srv.URL, Games: 5, Interval: 20 * time.Second, Wait: 10 * time.Minute,
			Log: slog.New(slog.NewTextHandler(&log, nil)),
			Now: func() time.Time { s.mu.Lock(); defer s.mu.Unlock(); return s.now },
			Sleep: func(_ context.Context, d time.Duration) error {
				s.mu.Lock()
				defer s.mu.Unlock()
				s.now = s.now.Add(d)
				return nil
			},
		})
		srv.Close()
		if len(run.Games) != c.games || s.polls != c.polls || run.Complete != c.complete || (err == nil) != c.complete {
			t.Errorf("%s: games = %d, polls = %d, complete = %t, err = %v", c.name, len(run.Games), s.polls, run.Complete, err)
		}
		if text := log.String() + fmt.Sprint(err); strings.Contains(text, me) || strings.Contains(text, "http://") {
			t.Errorf("%s: log or error names the account or URL: %s", c.name, text)
		}
	}
}

// brokenGetter fails like a dead network, with the URL in the error text.
type brokenGetter struct{}

func (brokenGetter) GetIfChanged(ctx context.Context, u, _ string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	return (&http.Client{Transport: failingTransport{}}).Do(req)
}

type failingTransport struct{}

func (failingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return nil, errors.New("cannot reach " + r.URL.String())
}

func TestDelayNetworkErrorsHideTheURL(t *testing.T) {
	var log bytes.Buffer
	_, err := Delay(context.Background(), brokenGetter{}, DelayOptions{
		User: me, AllowedUser: me, Games: 5, Interval: 20 * time.Second, Wait: 10 * time.Minute,
		Log:   slog.New(slog.NewTextHandler(&log, nil)),
		Now:   func() time.Time { return delayStart },
		Sleep: func(context.Context, time.Duration) error { return nil },
	})
	text := log.String() + fmt.Sprint(err)
	if err == nil || !strings.Contains(text, "network error") || strings.Contains(text, me) || strings.Contains(text, "chess.com") {
		t.Errorf("log and error = %s", text)
	}
}

func TestDelayInterruptedHasNoVerdict(t *testing.T) {
	s := &delaySite{games: []fakeGame{{appears: 20, ended: 10}}}
	sleeps := 0
	res := runDelay(t, s, func(o *DelayOptions) {
		sleep := o.Sleep
		o.Sleep = func(ctx context.Context, d time.Duration) error {
			if sleeps++; sleeps == 3 {
				return context.Canceled
			}
			return sleep(ctx, d)
		}
	})
	if !errors.Is(res.err, context.Canceled) || res.run.Complete || len(res.run.Games) != 1 {
		t.Fatalf("err = %v, run = %+v", res.err, res.run)
	}
	if strings.Contains(res.out, "verdict=") || !strings.Contains(res.out, "no verdict") {
		t.Errorf("output:\n%s", res.out)
	}
}

func TestDelayRefusesBeforeAnyRequest(t *testing.T) {
	for name, change := range map[string]func(*DelayOptions){
		"another account": func(o *DelayOptions) { o.User = "other_player" },
		"too few games":   func(o *DelayOptions) { o.Games = 4 },
		"short interval":  func(o *DelayOptions) { o.Interval = 9 * time.Second },
		"crosses the month": func(o *DelayOptions) {
			o.Now = func() time.Time { return time.Date(2026, 11, 30, 23, 0, 0, 0, time.UTC) }
			o.Wait = 90 * time.Minute
		},
	} {
		s := &delaySite{}
		res := runDelay(t, s, change)
		if res.err == nil || s.polls != 0 || strings.Contains(res.out, "other_player") {
			t.Errorf("%s: err = %v, polls = %d", name, res.err, s.polls)
		}
	}
}

func TestDelayOutputAndFileNameNobody(t *testing.T) {
	s := &delaySite{games: []fakeGame{{appears: 40, ended: 30}}}
	res := runDelay(t, s, nil)
	path, err := SaveDelay(t.TempDir(), res.run)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(path, "/personal/chesscom/delay-20261115T120000Z.json") {
		t.Errorf("path = %s", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var saved DelayRun
	if err := json.Unmarshal(data, &saved); err != nil || !slices.Equal(saved.Games, res.run.Games) || len(saved.Games) != 1 {
		t.Fatalf("saved = %+v, err = %v", saved, err)
	}
	for _, secret := range []string{me, "other_player", "chess.com", "game/live", "900"} {
		if strings.Contains(res.out+string(data), secret) {
			t.Errorf("output or file contains %q", secret)
		}
	}
}
