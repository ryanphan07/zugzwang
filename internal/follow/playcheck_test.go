package follow_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ryanphan07/zugzwang/internal/auth"
	"github.com/ryanphan07/zugzwang/internal/features"
	"github.com/ryanphan07/zugzwang/internal/playcheck"
	"github.com/ryanphan07/zugzwang/internal/stream"
	"github.com/ryanphan07/zugzwang/internal/web"
)

// checked is a watcher running against the follower's world: the real follower,
// tracker, database and topic, and a fake Lichess.
type checked struct {
	*world
	out           syncBuffer
	trackerLog    syncBuffer
	planted       syncBuffer // what a log must never have, apart from the follower's own
	result        chan error
	stopTracker   context.CancelFunc
	trackerEnded  chan struct{}
	sessionCookie *http.Cookie
}

const alice = "zzfx_alice"

// startCheck starts the watcher before anyone has signed in, then signs alice in
// and follows them, with or without a tracker behind the topic.
func startCheck(t *testing.T, tracked bool, change func(*playcheck.Options)) *checked {
	t.Helper()
	c := &checked{world: newWorld(t), result: make(chan error, 1), trackerEnded: make(chan struct{})}
	key := func(userID, _ string) (string, bool) { return features.PlayerKey(salt, userID), true }
	trackerCtx, stopTracker := context.WithCancel(context.Background())
	c.stopTracker = stopTracker
	if tracked {
		tracker := stream.NewSupervisor(stream.Options{Brokers: c.brokers, Topic: c.topic, Group: "g-" + c.topic, Store: c.store, PlayerKey: key})
		go func() {
			defer close(c.trackerEnded)
			if err := tracker.Run(trackerCtx); err != nil {
				t.Errorf("tracker: %v", err)
			}
		}()
	} else {
		go func() { // alive and doing nothing
			<-trackerCtx.Done()
			close(c.trackerEnded)
		}()
	}
	t.Cleanup(func() {
		stopTracker()
		<-c.trackerEnded
	})

	o := playcheck.Options{
		Store: c.store, Brokers: c.brokers, Topic: c.topic, PlayerKey: key,
		ServeLog:   func() []byte { return []byte(c.logs.String() + c.planted.String()) },
		TrackerLog: func() []byte { return []byte(c.trackerLog.String()) },
		ServeAlive: func() bool { return true },
		TrackerAlive: func() bool {
			select {
			case <-c.trackerEnded:
				return false
			default:
				return true
			}
		},
		Out: &c.out, SiteURL: "http://localhost:8080", Since: following,
		SetupLimit: time.Minute, GameLimit: time.Minute, ScoreLimit: time.Minute, Poll: 20 * time.Millisecond,
	}
	if change != nil {
		change(&o)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { c.result <- playcheck.Run(ctx, o) }()
	c.said("waiting for you to sign in")

	// What sign-in does, with a cookie the test keeps so it can read the page.
	rec := httptest.NewRecorder()
	hash, expires := (&auth.Cookies{Sealer: c.sealer, Now: time.Now}).StartSession(rec)
	c.sessionCookie = rec.Result().Cookies()[0]
	token := "token-" + alice
	if _, err := c.store.SignIn(context.Background(), alice, c.sealer.Seal([]byte(token), alice), hash, expires); err != nil {
		t.Fatal(err)
	}
	c.lichess.mu.Lock()
	c.lichess.tokens[token] = alice
	c.lichess.mu.Unlock()
	c.users = append(c.users, alice)
	c.said("signed in")
	c.logs.Write([]byte("2026/10/02 12:00:00 INFO import finished site=lichess slices=1 rows=0 rows_added=0 duration=1.2s\n"))
	c.said("history import finished: 0 games, 1.2s")
	c.said(`press "Follow my games"`)
	c.setFollowing(alice, true)
	c.run()
	c.ready(alice, 1)
	c.said("connected to Lichess")
	return c
}

func (c *checked) said(line string) {
	c.t.Helper()
	c.until("the watcher says "+line, func() bool { return strings.Contains(c.out.String(), line) })
}

// play finishes the nth game of the run.
func (c *checked) play(n int) {
	c.t.Helper()
	g := game{id: fmt.Sprintf("game%04d", n), white: alice, black: "zzfx_bob", at: noon.Add(time.Duration(n) * 10 * time.Minute)}
	if n == 2 {
		g.result = "0-1"
	}
	c.lichess.add(g)
	c.lichess.finish(alice, g.id)
}

var privateThings = regexp.MustCompile(`(?i)zzfx_|token-|lio_|game000`)

// ends waits for the watcher and checks that nothing it printed, the log lines
// included, names a player, a game or a token.
func (c *checked) ends(failed string) string {
	c.t.Helper()
	var err error
	select {
	case err = <-c.result:
	case <-time.After(40 * time.Second):
		c.t.Fatalf("the watcher did not end:\n%s", &c.out)
	}
	out := c.out.String()
	if found := privateThings.FindString(out); found != "" {
		c.t.Errorf("the output holds %q:\n%s", found, out)
	}
	if failed == "" {
		if err != nil || !strings.Contains(out, "PASS: 3 games went through") {
			c.t.Errorf("Run = %v:\n%s\nlog:\n%s", err, out, &c.logs)
		}
		return out
	}
	if !errors.Is(err, playcheck.ErrFailed) || !strings.Contains(out, "FAIL: "+failed) ||
		!strings.Contains(out, "what to do: ") || strings.Contains(out, "PASS") {
		c.t.Errorf("Run = %v, want the failed check %q:\n%s", err, failed, out)
	}
	return out
}

// leak puts into the site's log, as the watcher reads it, what the watcher must never repeat.
func (c *checked) leak() {
	c.planted.Write([]byte("WARN x Authorization: Bearer lio_secret123 game=game0001 url=/api/games/user/ZZFX_Alice?x=1 who=zzfx_alice\n"))
}

func TestPlayCheckPasses(t *testing.T) {
	t.Parallel()
	c := startCheck(t, true, nil)
	for n := 1; n <= 3; n++ {
		c.play(n)
		c.said(fmt.Sprintf("game %d: ", n))
	}
	out := c.ends("")
	last := regexp.MustCompile(`session page agrees: (\S+) from 3 games, predicted (\S+)\n`).FindStringSubmatch(out)
	if last == nil || last[1] != "2" {
		t.Fatalf("no line for three games with 2 points:\n%s", out)
	}
	for _, want := range []string{"seen about ", "score 1, ratings predicted 0.51", "score 0, ratings predicted 0.51"} {
		if !strings.Contains(out, want) {
			t.Errorf("the output lacks %q:\n%s", want, out)
		}
	}

	// The real page, as the signed-in player sees it, shows the same session.
	handler, err := web.New(web.Options{Store: c.store, Sealer: c.sealer, Cookies: &auth.Cookies{Sealer: c.sealer, Now: time.Now},
		IsOwner: func(string) bool { return false }, FollowState: c.follower.State})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/session", nil)
	req.AddCookie(c.sessionCookie)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	shown := regexp.MustCompile(`<strong>(\S+) from 3 games\. Your ratings predicted (\S+?)\.</strong>`).FindStringSubmatch(rec.Body.String())
	if shown == nil || !strings.HasPrefix(shown[1], "2") || !strings.HasPrefix(last[2], shown[2][:3]) {
		t.Errorf("the page shows %v, the watcher %v:\n%s", shown, last[1:], rec.Body)
	}
}

func TestPlayCheckFailsOnADuplicatedRow(t *testing.T) {
	t.Parallel()
	c := startCheck(t, true, nil)
	c.play(1)
	c.said("game 1: ")
	c.leak()
	if _, err := c.db.Exec(context.Background(), `INSERT INTO game_points SELECT user_id, site, game_id, 'black',
		utc_start, speed_class, expected, score, residual, streak_before, session_no, in_analysis FROM game_points`); err != nil {
		t.Fatal(err)
	}
	out := c.ends("one game has 2 rows in game_points")
	if !strings.Contains(out, "last lines of the tracker log") {
		t.Errorf("not the tracker's log:\n%s", out)
	}
}

func TestPlayCheckFailsWhenNoGameArrives(t *testing.T) {
	t.Parallel()
	c := startCheck(t, true, func(o *playcheck.Options) { o.GameLimit = 2 * time.Second })
	c.leak()
	out := c.ends("no new game arrived within 2s")
	if !strings.Contains(out, "Bearer <token>") || !strings.Contains(out, "last lines of the site log") {
		t.Errorf("the site's log is not shown, masked:\n%s", out)
	}
}

func TestPlayCheckFailsWhenASentGameIsNotScored(t *testing.T) {
	t.Parallel()
	c := startCheck(t, false, func(o *playcheck.Options) { o.ScoreLimit = time.Second })
	c.play(1)
	c.ends("a game was sent but has no row in game_points after 1s")
}

func TestPlayCheckFailsOnADeadTracker(t *testing.T) {
	t.Parallel()
	c := startCheck(t, true, nil)
	c.play(1)
	c.said("game 1: ")
	c.stopTracker()
	c.ends("the tracker stopped")
}

func TestPlayCheckMaskKeepsTheRest(t *testing.T) {
	got := playcheck.Tail([]byte(strings.Repeat("old\n", 30)+"INFO games sent player=0123456789ab games=1 a@b.com\n"), "", "Someone")
	want := "INFO games sent player=0123456789ab games=1 <email>"
	if len(got) != 20 || !slices.Contains(got, want) {
		t.Errorf("tail = %d lines, last %q", len(got), got[len(got)-1])
	}
}
