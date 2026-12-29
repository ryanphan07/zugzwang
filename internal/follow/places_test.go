package follow_test

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ryanphan07/zugzwang/internal/follow"
)

const idleHour = time.Hour // the default of Options.IdleAfter

// clock is the follower's time, moved by the test. It starts when following began.
type clock struct {
	mu     sync.Mutex
	passed time.Duration
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return following.Add(c.passed)
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.passed += d
}

// meter stands in front of the fake Lichess and counts the event streams it has
// open at once.
type meter struct {
	next http.Handler

	mu         sync.Mutex
	open, most int
}

func (m *meter) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/stream/event" {
		m.add(1)
		defer m.add(-1)
	}
	m.next.ServeHTTP(w, r)
}

func (m *meter) add(n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.open += n
	m.most = max(m.most, m.open)
}

// runPlaces starts a follower with limit places and a clock the test moves. The
// test fails if Lichess ever saw more streams than that.
func (w *world) runPlaces(limit int) *clock {
	w.t.Helper()
	c, m := &clock{}, &meter{next: w.lichess}
	srv := httptest.NewServer(m)
	w.t.Cleanup(func() { // after the follower has stopped
		srv.Close()
		if m.most > limit {
			w.t.Errorf("Lichess saw %d streams open at once, want at most %d", m.most, limit)
		}
	})
	w.run(func(o *follow.Options) { o.Max, o.Now, o.BaseURL = limit, c.now, srv.URL })
	return c
}

// settle gives the follower several rounds, before a check that nothing moved.
func settle() { time.Sleep(200 * time.Millisecond) }

// logged waits until the log has held text n times.
func (w *world) logged(text string, n int) {
	w.t.Helper()
	w.until(text+" is logged", func() bool { return strings.Count(w.logs.String(), text) >= n })
}

// holds waits until exactly these of everyone signed in have an open stream.
// Unlike Follower.State, it does not count as looking.
func (w *world) holds(users ...string) {
	w.t.Helper()
	w.until(strings.Join(users, " and ")+" hold the places", func() bool {
		return !slices.ContainsFunc(w.users, func(u string) bool { return w.lichess.streaming(u) != slices.Contains(users, u) })
	})
}

func (w *world) state(user string, want follow.State) {
	w.t.Helper()
	w.until(user+" has the expected state", func() bool { return w.follower.State(user) == want })
}

func (w *world) finishGame(user, id string, at time.Time) {
	w.t.Helper()
	w.lichess.add(game{id: id, white: user, black: "zzfx_oak", at: at})
	w.lichess.finish(user, id)
}

func TestIdlePlaceMoves(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.signIn("zzfx_alice", "zzfx_bruno")
	c := w.runPlaces(1)
	w.ready("zzfx_alice", 1)

	c.advance(idleHour - time.Second)
	settle()
	if w.lichess.streamsOpened("zzfx_bruno") != 0 || !w.lichess.streaming("zzfx_alice") {
		t.Fatal("the place moved before the holder had been idle long enough")
	}

	c.advance(time.Second)
	w.ready("zzfx_bruno", 1)
	w.holds("zzfx_bruno")
	w.state("zzfx_bruno", follow.Connected)
	w.state("zzfx_alice", follow.Full)
	w.logged(`msg="follow places moved" count=1`, 1)
	if strings.Contains(w.logs.String(), "follow interrupted") {
		t.Errorf("giving up a place is not an interruption:\n%s", &w.logs)
	}
}

func TestNobodyWaiting(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.signIn("zzfx_alice")
	c := w.runPlaces(1)
	w.ready("zzfx_alice", 1)

	c.advance(1000 * idleHour)
	settle()
	if n := w.lichess.streamsOpened("zzfx_alice"); n != 1 || !w.lichess.streaming("zzfx_alice") {
		t.Errorf("%d streams opened, want the first one still open", n)
	}
}

func TestActivityKeepsPlace(t *testing.T) {
	t.Parallel()
	for name, act := range map[string]func(*world){
		"a new game": func(w *world) {
			w.finishGame("zzfx_alice", "game0001", noon)
			w.until("the game is sent", func() bool { return w.mark("zzfx_alice").Equal(noon) })
		},
		"a look at the page": func(w *world) { w.follower.State("zzfx_alice") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.signIn("zzfx_alice", "zzfx_bruno")
			c := w.runPlaces(1)
			w.ready("zzfx_alice", 1)

			c.advance(idleHour - time.Minute)
			act(w)
			c.advance(idleHour - time.Minute) // long after getting the place
			settle()
			if w.lichess.streamsOpened("zzfx_bruno") != 0 || !w.lichess.streaming("zzfx_alice") {
				t.Fatal("the place moved from a player who was active")
			}
			c.advance(time.Minute)
			w.holds("zzfx_bruno")
		})
	}
}

func TestGameSentAgainIsNotActivity(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.signIn("zzfx_alice", "zzfx_bruno")
	c := w.runPlaces(1)
	w.ready("zzfx_alice", 1)
	w.finishGame("zzfx_alice", "game0001", noon)
	w.logged(`msg="games sent"`, 1)

	c.advance(idleHour - time.Minute)
	w.lichess.drop("zzfx_alice") // the export after reconnecting holds the game again
	w.logged(`msg="games sent"`, 2)
	c.advance(time.Minute)
	w.holds("zzfx_bruno")
}

func TestGamesAfterLosingThePlace(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.signIn("zzfx_alice", "zzfx_bruno")
	c := w.runPlaces(1)
	w.ready("zzfx_alice", 1)
	w.finishGame("zzfx_alice", "game0001", noon)
	w.logged(`msg="games sent"`, 1)

	c.advance(idleHour)
	w.ready("zzfx_bruno", 1)
	w.holds("zzfx_bruno")
	w.lichess.add(
		game{id: "game0002", white: "zzfx_alice", black: "zzfx_oak", at: noon.Add(5 * time.Minute)},
		game{id: "game0003", white: "zzfx_ash", black: "zzfx_alice", at: noon.Add(10 * time.Minute)},
	)
	settle()
	if n := len(w.lichess.since("zzfx_alice")); n != 1 {
		t.Fatalf("%d exports of a player without a place, want only the first", n)
	}

	c.advance(idleHour)
	w.ready("zzfx_alice", 2)
	// The last game sent comes again; the tracker ignores a game it has.
	got := w.games(w.messages(8)["zzfx_alice"])
	if want := []string{"game0001", "game0001", "game0002", "game0003"}; !slices.Equal(got, want) {
		t.Errorf("games on the topic = %v, want %v", got, want)
	}
}

// bruno has been idle longer than alice, so bruno gives up first and cara gets
// that place. In the next round bruno is waiting and takes alice's.
func TestIdlestGivesUpFirst(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.signIn("zzfx_alice", "zzfx_bruno", "zzfx_cara")
	c := w.runPlaces(2)
	w.ready("zzfx_alice", 1)
	w.ready("zzfx_bruno", 1)

	c.advance(10 * time.Minute)
	w.follower.State("zzfx_bruno")
	c.advance(10 * time.Minute)
	w.follower.State("zzfx_alice")
	c.advance(2 * idleHour) // both are idle now
	w.logged(`msg="follow places moved" count=1`, 2)
	w.holds("zzfx_bruno", "zzfx_cara")
}

// Only as many places move in a round as there are players waiting, and nobody
// gets one back in the round that took it.
func TestManyIdle(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.signIn("zzfx_alice", "zzfx_bruno", "zzfx_cara")
	c := w.runPlaces(2)
	w.ready("zzfx_alice", 1)
	w.ready("zzfx_bruno", 1)

	// One waits: alice gives up for cara, then bruno for alice, one at a time.
	c.advance(idleHour)
	w.logged(`msg="follow places moved" count=1`, 2)
	w.holds("zzfx_alice", "zzfx_cara")
	settle() // everyone with a place has a fresh hour
	if n := strings.Count(w.logs.String(), "follow places moved"); n != 2 {
		t.Errorf("places moved in %d rounds, want 2:\n%s", n, &w.logs)
	}

	// Two wait: both places move in one round.
	w.signIn("zzfx_dan")
	w.logged("not_followed=2", 1)
	c.advance(idleHour)
	w.holds("zzfx_bruno", "zzfx_dan")
	w.logged(`msg="follow places moved" count=2`, 1)
}

// bruno began to wait before cara, and who gets the next place depends on who
// was just looking.
func TestOrderOfThoseWaiting(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		before time.Duration // how long before the place is free cara looks
		want   string
	}{
		"the page was just open": {time.Minute, "zzfx_cara"},
		"the look is old":        {3 * time.Minute, "zzfx_bruno"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.signIn("zzfx_alice", "zzfx_bruno")
			c := w.runPlaces(1)
			w.ready("zzfx_alice", 1)
			w.signIn("zzfx_cara")
			w.logged("not_followed=2", 1)

			c.advance(idleHour - tc.before)
			w.follower.State("zzfx_cara")
			c.advance(tc.before)
			w.holds(tc.want)
		})
	}
}

// Turning following off forgets the player: a look from before does not count.
func TestForgottenAfterFollowingOff(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.signIn("zzfx_alice", "zzfx_bruno", "zzfx_cara")
	c := w.runPlaces(1)
	w.ready("zzfx_alice", 1)
	w.logged("not_followed=2", 1)

	c.advance(idleHour - time.Minute)
	w.follower.State("zzfx_bruno")
	w.setFollowing("zzfx_bruno", false)
	w.logged("not_followed=1", 1)
	w.setFollowing("zzfx_bruno", true)
	w.logged("not_followed=2", 2)
	c.advance(time.Minute)
	w.holds("zzfx_cara")
}

func TestLeavingTheLineAndThePlace(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.signIn("zzfx_alice", "zzfx_bruno", "zzfx_cara")
	c := w.runPlaces(1)
	w.ready("zzfx_alice", 1)
	w.state("zzfx_bruno", follow.Full)

	if err := w.store.DeleteUser(t.Context(), "zzfx_bruno"); err != nil {
		t.Fatal(err)
	}
	w.logged("not_followed=1", 1)
	w.setFollowing("zzfx_alice", false)
	w.holds("zzfx_cara")
	c.advance(10 * idleHour)
	settle()
	if n := w.lichess.streamsOpened("zzfx_bruno"); n != 0 {
		t.Errorf("a player deleted while waiting opened %d streams", n)
	}
	w.state("zzfx_bruno", follow.Connecting)
}
