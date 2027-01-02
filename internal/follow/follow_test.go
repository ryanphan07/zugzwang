package follow_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/ryanphan07/zugzwang/internal/auth"
	"github.com/ryanphan07/zugzwang/internal/features"
	"github.com/ryanphan07/zugzwang/internal/follow"
	"github.com/ryanphan07/zugzwang/internal/sources"
	"github.com/ryanphan07/zugzwang/internal/store"
	"github.com/ryanphan07/zugzwang/internal/store/storetest"
	"github.com/ryanphan07/zugzwang/internal/stream"
	"github.com/ryanphan07/zugzwang/internal/stream/streamtest"
	_ "github.com/ryanphan07/zugzwang/internal/testflag" // defines -update
)

const salt = "follow-test-salt"

// following is when following began, before every test game.
var (
	following = time.Date(2026, 10, 2, 11, 0, 0, 0, time.UTC)
	noon      = following.Add(time.Hour)
)

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// world is a real database and topic with a fake Lichess.
type world struct {
	t       *testing.T
	lichess *lichess
	store   *store.Store
	db      *pgx.Conn
	sealer  *auth.Sealer
	brokers []string
	topic   string
	logs    syncBuffer
	users   []string

	follower *follow.Follower // the last one run started

	mu    sync.Mutex
	waits []time.Duration // the client's waits after a 429
}

func newWorld(t *testing.T) *world {
	t.Helper()
	brokers, _, topic := streamtest.Topic(t)
	s, db := storetest.New(t)
	sealer, err := auth.NewSealer(bytes.Repeat([]byte{3}, 32))
	if err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, store: s, db: db, sealer: sealer, brokers: brokers, topic: topic}
	t.Cleanup(func() { // D10: no log names a player
		for _, u := range w.users {
			if strings.Contains(strings.ToLower(w.logs.String()), u) {
				t.Errorf("the log names %s:\n%s", u, &w.logs)
			}
		}
	})
	w.lichess = newLichess(t)
	return w
}

// signIn adds a user as sign-in would, then turns following on by hand. Each
// call is a later account.
func (w *world) signIn(users ...string) {
	w.t.Helper()
	ctx := context.Background()
	for _, user := range users {
		token := "token-" + user
		if _, err := w.store.SignIn(ctx, user, w.sealer.Seal([]byte(token), user), []byte("session-"+user), time.Now().Add(time.Hour)); err != nil {
			w.t.Fatal(err)
		}
		w.setFollowing(user, true)
		w.lichess.mu.Lock()
		w.lichess.tokens[token] = user
		w.lichess.mu.Unlock()
		w.users = append(w.users, user)
	}
}

func (w *world) setFollowing(user string, on bool) {
	w.t.Helper()
	if _, err := w.db.Exec(context.Background(), `UPDATE users SET following = $2 WHERE lichess_id = $1`, user, on); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) following(user string) bool {
	w.t.Helper()
	ok, err := w.store.Following(context.Background(), user)
	if err != nil {
		w.t.Fatal(err)
	}
	return ok
}

func (w *world) mark(user string) (at time.Time) {
	w.t.Helper()
	if err := w.db.QueryRow(context.Background(), `SELECT last_game_at FROM follow_marks WHERE user_id = $1`, user).Scan(&at); err != nil {
		w.t.Fatal(err)
	}
	return at.UTC()
}

// run starts a follower and returns what stops it, which the test's end does too.
func (w *world) run(change ...func(*follow.Options)) (stop func()) {
	w.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	producer, err := stream.NewProducer(ctx, w.brokers, w.topic)
	if err != nil {
		w.t.Fatal(err)
	}
	client := sources.New("dev@zugzwang.test").WithSleep(func(_ context.Context, d time.Duration) error {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.waits = append(w.waits, d)
		return nil
	})
	opts := follow.Options{
		Store: w.store, Client: client, Producer: producer, Sealer: w.sealer, Salt: salt, BaseURL: w.lichess.url,
		Poll: 20 * time.Millisecond, MinBackoff: 10 * time.Millisecond, MaxBackoff: 50 * time.Millisecond,
		Now:    func() time.Time { return following },
		Logger: slog.New(slog.NewTextHandler(&w.logs, nil)),
	}
	for _, f := range change {
		f(&opts)
	}
	done := make(chan error, 1)
	w.follower = follow.New(opts)
	go func() { done <- w.follower.Run(ctx) }()
	stop = sync.OnceFunc(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				w.t.Errorf("Run = %v", err)
			}
		case <-time.After(20 * time.Second):
			w.t.Error("the follower did not stop")
		}
		producer.Close()
	})
	w.t.Cleanup(stop)
	return stop
}

func (w *world) until(what string, ok func() bool) {
	w.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			w.t.Fatalf("timed out waiting until %s; the log:\n%s", what, &w.logs)
		}
	}
}

// ready waits until the user's stream is open and the export after it is done
// or under way, so a game added from now on is not in it.
func (w *world) ready(user string, connections int) {
	w.t.Helper()
	w.until(user+" is followed", func() bool {
		return w.lichess.streamsOpened(user) >= connections && len(w.lichess.since(user)) >= connections && w.lichess.streaming(user)
	})
}

type sent struct {
	user, game, color string
	own               bool // the followed player's row
}

// messages reads the first n messages of the topic. Keys and users are checked
// here; partitions keep each player's order.
func (w *world) messages(n int) map[string][]sent {
	w.t.Helper()
	cl, err := kgo.NewClient(kgo.SeedBrokers(w.brokers...), kgo.ConsumeTopics(w.topic))
	if err != nil {
		w.t.Fatal(err)
	}
	defer cl.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out := map[string][]sent{}
	for got := 0; got < n; {
		fetches := cl.PollFetches(ctx)
		if ctx.Err() != nil {
			w.t.Fatalf("the topic has %d messages, want %d; the log:\n%s", got, n, &w.logs)
		}
		fetches.EachRecord(func(r *kgo.Record) {
			var m struct {
				V      int
				UserID string `json:"user_id"`
				Site   string
				Row    features.Row
			}
			if err := json.Unmarshal(r.Value, &m); err != nil {
				w.t.Fatal(err)
			}
			if m.V != 1 || m.Site != "lichess" || string(r.Key) != "lichess:"+m.UserID {
				w.t.Errorf("message key %q, version %d, site %q", r.Key, m.V, m.Site)
			}
			if m.Row.ClockStartS == nil || m.Row.Opening == "" {
				w.t.Error("a row without clocks or opening")
			}
			out[m.UserID] = append(out[m.UserID], sent{m.UserID, m.Row.GameID, m.Row.Color, m.Row.PlayerKey == features.PlayerKey(salt, m.UserID)})
			got++
		})
	}
	return out
}

// games lists the games in a player's messages in order, checking that each is
// two messages: the player's own row and the opponent's.
func (w *world) games(msgs []sent) (ids []string) {
	w.t.Helper()
	for pair := range slices.Chunk(msgs, 2) {
		if len(pair) != 2 || pair[0].game != pair[1].game || pair[0].own == pair[1].own {
			w.t.Fatalf("messages are not pairs of one game's rows: %+v", msgs)
		}
		ids = append(ids, pair[0].game)
	}
	return ids
}

func TestFinishedGame(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.signIn("zzfx_alice")
	w.run()
	w.ready("zzfx_alice", 1)

	w.lichess.add(game{id: "game0001", white: "zzfx_alice", black: "zzfx_oak", at: noon})
	w.lichess.start("zzfx_alice", "game0001")
	w.lichess.finish("zzfx_alice", "game0001")
	w.messages(2)
	w.until("the mark moves to the game", func() bool { return w.mark("zzfx_alice").Equal(noon) })

	// The same event again, then a second game: the first is not fetched again.
	w.lichess.add(game{id: "game0002", white: "zzfx_oak", black: "zzfx_alice", at: noon.Add(5 * time.Minute)})
	w.lichess.finish("zzfx_alice", "game0001")
	w.lichess.finish("zzfx_alice", "game0002")
	if got := w.games(w.messages(4)["zzfx_alice"]); !slices.Equal(got, []string{"game0001", "game0002"}) {
		t.Errorf("games on the topic = %v", got)
	}
	for _, id := range []string{"game0001", "game0002"} {
		if n := w.lichess.count("/game/export/" + id + "?clocks=true&opening=true"); n != 1 {
			t.Errorf("%s fetched %d times, want once", id, n)
		}
	}
}

func TestReconnectSendsMissedGames(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.signIn("zzfx_alice")
	w.run()
	w.ready("zzfx_alice", 1)
	w.lichess.add(game{id: "game0001", white: "zzfx_alice", black: "zzfx_oak", at: noon})
	w.lichess.finish("zzfx_alice", "game0001")
	w.messages(2)
	w.until("the mark moves", func() bool { return w.mark("zzfx_alice").Equal(noon) })

	// Two games end while the stream is down.
	w.lichess.add(
		game{id: "game0002", white: "zzfx_oak", black: "zzfx_alice", at: noon.Add(5 * time.Minute)},
		game{id: "game0003", white: "zzfx_alice", black: "zzfx_ash", at: noon.Add(10 * time.Minute)},
	)
	w.lichess.drop("zzfx_alice")

	// The export starts at the last game sent, so that one comes again, and in
	// time order although Lichess sends the newest first.
	got := w.games(w.messages(8)["zzfx_alice"])
	if want := []string{"game0001", "game0001", "game0002", "game0003"}; !slices.Equal(got, want) {
		t.Errorf("games on the topic = %v, want %v", got, want)
	}
	since := w.lichess.since("zzfx_alice")
	want := []string{strconv.FormatInt(following.UnixMilli(), 10), strconv.FormatInt(noon.UnixMilli(), 10)}
	if !slices.Equal(since, want) {
		t.Errorf("exports since %v, want %v", since, want)
	}
	if n := w.lichess.count("/game/export/"); n != 1 {
		t.Errorf("%d games fetched by ID, want only the first", n)
	}
	w.until("the mark moves to the last game", func() bool { return w.mark("zzfx_alice").Equal(noon.Add(10 * time.Minute)) })
}

func TestRateLimited(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.signIn("zzfx_alice")
	w.lichess.add(game{id: "game0001", white: "zzfx_alice", black: "zzfx_oak", at: following.Add(-time.Hour)})
	w.lichess.refuse["/api/stream/event"] = 1
	w.lichess.refuse["/game/export/game0001"] = 1
	w.run()
	w.ready("zzfx_alice", 1)
	w.lichess.finish("zzfx_alice", "game0001")
	w.messages(2)

	w.mu.Lock()
	defer w.mu.Unlock()
	if !slices.Equal(w.waits, []time.Duration{time.Minute, time.Minute}) {
		t.Errorf("waited %v, want a full minute after each 429", w.waits)
	}
	if n := w.lichess.count("/game/export/game0001"); n != 2 {
		t.Errorf("game fetched %d times, want the 429 and one retry", n)
	}
}

func TestRevokedToken(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.signIn("zzfx_alice", "zzfx_bruno")
	w.run()
	w.ready("zzfx_alice", 1)
	w.ready("zzfx_bruno", 1)

	w.lichess.mu.Lock()
	delete(w.lichess.tokens, "token-zzfx_alice") // revoked at Lichess
	w.lichess.mu.Unlock()
	w.lichess.drop("zzfx_alice")
	w.until("following is turned off", func() bool { return !w.following("zzfx_alice") })

	// The other player is unaffected, and the revoked one is left alone.
	w.lichess.add(game{id: "game0001", white: "zzfx_bruno", black: "zzfx_oak", at: noon})
	w.lichess.finish("zzfx_bruno", "game0001")
	w.messages(2)
	time.Sleep(200 * time.Millisecond) // several polls
	if n := w.lichess.count("/api/stream/event"); n != 3 {
		t.Errorf("%d stream requests, want two opens and the refused one", n)
	}
	sealed, err := w.store.Token(context.Background(), "zzfx_alice")
	if err != nil || !w.follower.Refused("zzfx_alice", sealed) {
		t.Errorf("the refused token is not reported: %v", err)
	}
	if !w.following("zzfx_bruno") {
		t.Error("the other player's flag was cleared")
	}
	if log := w.logs.String(); !strings.Contains(log, "token refused") || !strings.Contains(log, "status=401") {
		t.Errorf("the log does not say why following stopped:\n%s", log)
	}
}

func TestUnfinishedGame(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.signIn("zzfx_alice")
	w.run()
	w.ready("zzfx_alice", 1)

	// A game in progress is announced and never fetched (D10). A finish event
	// whose export is not over yet sends nothing and leaves the mark.
	w.lichess.add(
		game{id: "game0001", white: "zzfx_alice", black: "zzfx_oak", at: noon, result: "*"},
		game{id: "game0002", white: "zzfx_alice", black: "zzfx_ash", at: noon.Add(time.Minute), result: "*"},
	)
	w.lichess.start("zzfx_alice", "game0001")
	w.lichess.finish("zzfx_alice", "game0002")
	w.ready("zzfx_alice", 2)
	if at := w.mark("zzfx_alice"); !at.Equal(following) {
		t.Errorf("mark = %v after an unfinished game", at)
	}

	w.lichess.setResult("game0002", "0-1") // the export has caught up
	w.lichess.drop("zzfx_alice")
	if got := w.games(w.messages(2)["zzfx_alice"]); !slices.Equal(got, []string{"game0002"}) {
		t.Errorf("games on the topic = %v", got)
	}
	if n := w.lichess.count("/game/export/game0001"); n != 0 {
		t.Errorf("the game in progress was fetched %d times", n)
	}
}

func TestVariantGame(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.signIn("zzfx_alice")
	w.run()
	w.ready("zzfx_alice", 1)
	w.lichess.add(
		game{id: "game0001", white: "zzfx_alice", black: "zzfx_oak", at: noon, variant: "Chess960"},
		game{id: "game0002", white: "zzfx_alice", black: "zzfx_oak", at: noon.Add(time.Minute)},
	)
	w.lichess.finish("zzfx_alice", "game0001")
	w.lichess.finish("zzfx_alice", "game0002")
	if got := w.games(w.messages(2)["zzfx_alice"]); !slices.Equal(got, []string{"game0002"}) {
		t.Errorf("games on the topic = %v, want the standard one only", got)
	}
	if n := w.lichess.count("/game/export/game0001"); n != 1 {
		t.Errorf("variant game fetched %d times, want once", n)
	}
	if w.lichess.streamsOpened("zzfx_alice") != 1 {
		t.Error("a variant game broke the connection")
	}
}

func TestTwoPlayersAtOnce(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.signIn("zzfx_alice", "zzfx_bruno")
	w.run()
	w.ready("zzfx_alice", 1)
	w.ready("zzfx_bruno", 1) // both streams open: neither holds the request slot
	w.lichess.add(
		game{id: "game0001", white: "zzfx_alice", black: "zzfx_bruno", at: noon},
		game{id: "game0002", white: "zzfx_bruno", black: "zzfx_oak", at: noon.Add(time.Minute)},
	)
	w.lichess.finish("zzfx_alice", "game0001")
	w.lichess.finish("zzfx_bruno", "game0001")
	w.lichess.finish("zzfx_bruno", "game0002")
	msgs := w.messages(6)
	for user, want := range map[string][]string{"zzfx_alice": {"game0001"}, "zzfx_bruno": {"game0001", "game0002"}} {
		if got := w.games(msgs[user]); !slices.Equal(got, want) {
			t.Errorf("%s's games = %v, want %v", user, got, want)
		}
	}
	if !w.lichess.streaming("zzfx_alice") || !w.lichess.streaming("zzfx_bruno") {
		t.Error("a stream closed")
	}
}

func TestLimitAndFlag(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.signIn("zzfx_alice", "zzfx_bruno")
	stop := w.run(func(o *follow.Options) { o.Max = 1 })
	w.ready("zzfx_alice", 1)
	w.until("the limit is logged", func() bool { return strings.Contains(w.logs.String(), "not_followed=1") })
	if w.lichess.streamsOpened("zzfx_bruno") != 0 {
		t.Error("more players followed than the limit")
	}

	w.setFollowing("zzfx_alice", false)
	w.ready("zzfx_bruno", 1)
	w.until("the stream of the player switched off closes", func() bool { return !w.lichess.streaming("zzfx_alice") })

	// Deleting a user's data stops their stream too.
	if err := w.store.DeleteUser(context.Background(), "zzfx_bruno"); err != nil {
		t.Fatal(err)
	}
	w.until("the deleted player's stream closes", func() bool { return !w.lichess.streaming("zzfx_bruno") })

	stop()
	if strings.Contains(w.logs.String(), "follow interrupted") {
		t.Errorf("stopping is not an interruption:\n%s", &w.logs)
	}
}

func TestState(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.signIn("zzfx_alice", "zzfx_bruno")
	hold := make(chan struct{})
	w.run(func(o *follow.Options) {
		o.Max = 1
		o.Sleep = func(ctx context.Context, _ time.Duration) error { // the wait before a reconnect
			select {
			case <-hold:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	})
	is := func(user string, want follow.State) {
		t.Helper()
		w.until(fmt.Sprintf("%s has state %d", user, want), func() bool { return w.follower.State(user) == want })
	}
	is("zzfx_alice", follow.Connected)
	is("zzfx_bruno", follow.Full)
	if n := w.follower.Open(); n != 1 {
		t.Errorf("%d streams open with one place, want 1", n)
	}
	if got := w.follower.State("zzfx_stranger"); got != follow.Connecting {
		t.Errorf("a user who is not followed has state %d", got)
	}

	w.ready("zzfx_alice", 1)
	w.lichess.drop("zzfx_alice")
	is("zzfx_alice", follow.Connecting) // and it stays so until hold closes
	if n := w.follower.Open(); n != 0 {
		t.Errorf("%d streams open after the only one broke, want 0", n)
	}
	close(hold)
	is("zzfx_alice", follow.Connected)

	w.setFollowing("zzfx_alice", false)
	is("zzfx_bruno", follow.Connected)
	is("zzfx_alice", follow.Connecting)

	// One who stops waiting is forgotten too.
	w.setFollowing("zzfx_alice", true)
	is("zzfx_alice", follow.Full)
	w.setFollowing("zzfx_alice", false)
	is("zzfx_alice", follow.Connecting)
}

func TestSilentStreamReconnects(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.signIn("zzfx_alice")
	w.run(func(o *follow.Options) { o.IdleTimeout = time.Second })
	w.ready("zzfx_alice", 1)
	for range 25 { // 2.5 s of keep-alives, well over the timeout
		w.lichess.send("zzfx_alice", "")
		time.Sleep(100 * time.Millisecond)
	}
	if n := w.lichess.streamsOpened("zzfx_alice"); n != 1 {
		t.Fatalf("%d streams opened while the keep-alives came", n)
	}
	w.ready("zzfx_alice", 2) // they have stopped
}

// Fake Lichess, the follower, Kafka, the tracker and Postgres, with a
// reconnect in the middle.
func TestEndToEnd(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.signIn("zzfx_alice")
	w.run()

	ctx, cancel := context.WithCancel(context.Background())
	tracker := stream.NewTracker(stream.Options{
		Brokers: w.brokers, Topic: w.topic, Group: w.topic, Store: w.store, SessionTimeout: 6 * time.Second,
		PlayerKey: func(user, _ string) (string, bool) { return features.PlayerKey(salt, user), true },
	})
	done := make(chan error, 1)
	go func() { done <- tracker.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("tracker: %v", err)
		}
	})
	points := func() (n int) {
		if err := w.db.QueryRow(context.Background(), `SELECT count(*) FROM game_points`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	w.ready("zzfx_alice", 1)
	at := func(i int) time.Time { return noon.Add(time.Duration(i) * 5 * time.Minute) }
	w.lichess.add(game{id: "game0001", white: "zzfx_alice", black: "zzfx_oak", at: at(0)}) // a win
	w.lichess.finish("zzfx_alice", "game0001")
	w.lichess.add(game{id: "game0002", white: "zzfx_elm", black: "zzfx_alice", at: at(1)}) // a loss
	w.lichess.finish("zzfx_alice", "game0002")
	w.until("two games are scored", func() bool { return points() == 2 })

	w.lichess.add(
		game{id: "game0003", white: "zzfx_alice", black: "zzfx_ash", at: at(2), result: "0-1"},     // a loss
		game{id: "game0004", white: "zzfx_fir", black: "zzfx_alice", at: at(3), result: "1/2-1/2"}, // a draw
	)
	w.lichess.drop("zzfx_alice")
	w.until("the missed games are scored", func() bool { return points() == 4 })

	rows, err := w.db.Query(context.Background(), `SELECT game_id || ' ' || color || ' ' || score || ' ' || streak_before || ' ' || session_no
		|| ' ' || round(expected::numeric, 4) FROM game_points WHERE user_id = 'zzfx_alice' AND site = 'lichess' ORDER BY utc_start`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	// White is rated 1500 and black 1490 in every fake game.
	want := []string{
		"game0001 white 1 0 1 0.5144",
		"game0002 black 0 0 1 0.4856",
		"game0003 white 0 1 1 0.5144",
		"game0004 black 0.5 2 1 0.4856",
	}
	if !slices.Equal(got, want) {
		t.Errorf("game_points = %q, want %q", got, want)
	}
	var rejected int
	if err := w.db.QueryRow(context.Background(), `SELECT count(*) FROM stream_rejects`).Scan(&rejected); err != nil || rejected != 0 {
		t.Errorf("%d messages rejected, %v", rejected, err)
	}
}

// An export that takes longer than the limit must still get somewhere: what came
// before the limit is sent, and the next one starts there.
func TestSlowExportGoesOn(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.signIn("zzfx_alice")
	var want []string
	for i := range 12 {
		id := fmt.Sprintf("game%04d", i+1)
		w.lichess.add(game{id: id, white: "zzfx_alice", black: "zzfx_oak", at: noon.Add(time.Duration(i) * time.Minute)})
		want = append(want, id)
	}
	w.lichess.pace = 200 * time.Millisecond // all 12 take 2.4 s
	w.run(func(o *follow.Options) { o.FetchTimeout = time.Second })
	w.until("the mark reaches the last game", func() bool {
		var at time.Time
		err := w.db.QueryRow(context.Background(), `SELECT last_game_at FROM follow_marks WHERE user_id = $1`, "zzfx_alice").Scan(&at)
		return err == nil && at.Equal(noon.Add(11*time.Minute))
	})

	since := w.lichess.since("zzfx_alice")
	if len(since) < 2 || since[0] == since[1] {
		t.Errorf("exports since %v, want each to start later than the one before", since)
	}
	// The game a part ends with comes again in the next one.
	n := 12 + len(since) - 1
	if got := slices.Compact(w.games(w.messages(2 * n)["zzfx_alice"])); !slices.Equal(got, want) {
		t.Errorf("games on the topic = %v, want %v", got, want)
	}
}

// A token sealed with another key can never be opened: following is turned off
// as for a refused one, with one warning and no second try.
func TestUnopenableToken(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.signIn("zzfx_alice")
	other, err := auth.NewSealer(bytes.Repeat([]byte{4}, 32))
	if err != nil {
		t.Fatal(err)
	}
	sealed := other.Seal([]byte("token-zzfx_alice"), "zzfx_alice")
	if _, err := w.store.SignIn(context.Background(), "zzfx_alice", sealed, []byte("session-2"), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	w.run()
	w.until("following is turned off", func() bool { return !w.following("zzfx_alice") })
	time.Sleep(200 * time.Millisecond) // several polls and backoffs

	log := w.logs.String()
	if n := strings.Count(log, "level=WARN"); n != 1 || !strings.Contains(log, "cannot be opened") {
		t.Errorf("want one warning that says why:\n%s", log)
	}
	if strings.Contains(log, "token-zzfx") {
		t.Error("the log holds the token")
	}
	if n := w.lichess.count("/api/"); n != 0 {
		t.Errorf("%d requests to Lichess, want none", n)
	}
	if !w.follower.Refused("zzfx_alice", sealed) || w.follower.Refused("zzfx_alice", []byte("newer")) {
		t.Error("the follower should report this token as refused, and no other")
	}
}

// The counts of finished games, games caught up and interruptions.
func TestMetrics(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.signIn("zzfx_alice")
	m := &follow.Metrics{}
	w.run(func(o *follow.Options) { o.Metrics = m })
	w.ready("zzfx_alice", 1)

	// The variant's event comes first, so it has been handled once the other has.
	w.lichess.add(
		game{id: "game0001", white: "zzfx_alice", black: "zzfx_oak", at: noon, variant: "Chess960"},
		game{id: "game0002", white: "zzfx_alice", black: "zzfx_oak", at: noon.Add(time.Minute)},
	)
	w.lichess.finish("zzfx_alice", "game0001")
	w.lichess.finish("zzfx_alice", "game0002")
	w.until("the game is counted", func() bool { return m.Counts().Events > 0 })
	got := m.Counts()
	var bucketed int64
	for _, n := range got.Buckets {
		bucketed += n
	}
	if got.Events != 1 || bucketed != 1 || got.Seconds <= 0 || got.CatchUp != 0 || got.Interruptions != 0 {
		t.Errorf("after a variant and a game: %+v, want one timed game", got)
	}
	timed := got

	// Two games end while the stream is down. The export repeats the last one sent.
	w.lichess.add(
		game{id: "game0003", white: "zzfx_oak", black: "zzfx_alice", at: noon.Add(5 * time.Minute)},
		game{id: "game0004", white: "zzfx_alice", black: "zzfx_ash", at: noon.Add(10 * time.Minute)},
	)
	w.lichess.drop("zzfx_alice")
	w.until("the missed games are counted", func() bool { return m.Counts().CatchUp > 0 })
	want := timed
	want.CatchUp, want.Interruptions = 2, 1
	if got := m.Counts(); got != want {
		t.Errorf("after catching up: %+v, want %+v", got, want)
	}
}

// A restarted follower gets the game at the mark back and does not count it
// again; a game that ended while none was running is counted once.
func TestCatchUpCountAfterRestart(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.signIn("zzfx_alice")
	m := &follow.Metrics{}
	shared := func(o *follow.Options) { o.Metrics = m }

	stop := w.run(shared)
	w.ready("zzfx_alice", 1)
	w.finishGame("zzfx_alice", "game0001", noon)
	w.logged(`msg="games sent"`, 1)
	stop()

	stop = w.run(shared)
	w.logged(`msg="games sent"`, 2) // the export, which holds only the game at the mark
	stop()
	if got := m.Counts().CatchUp; got != 0 {
		t.Errorf("after a restart with nothing new: CatchUp = %d, want 0", got)
	}

	w.lichess.add(game{id: "game0002", white: "zzfx_oak", black: "zzfx_alice", at: noon.Add(5 * time.Minute)})
	stop = w.run(shared)
	w.logged(`msg="games sent"`, 3)
	stop()
	if got := m.Counts().CatchUp; got != 1 {
		t.Errorf("after a game ended while stopped: CatchUp = %d, want 1", got)
	}
}

// Nothing is lost when Kafka takes none of the games being caught up: the mark
// stays, so a later follower exports them all again.
func TestSendFailsWhileCatchingUp(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.signIn("zzfx_alice")
	want := []string{"game0001", "game0002", "game0003"}
	for i, id := range want {
		w.lichess.add(game{id: id, white: "zzfx_alice", black: "zzfx_oak", at: noon.Add(time.Duration(i) * time.Minute)})
	}
	m := &follow.Metrics{}
	stop := w.run(func(o *follow.Options) {
		o.Metrics = m
		o.Producer.Close() // every send fails
	})
	w.until("two connections have failed", func() bool { return m.Counts().Interruptions >= 2 })
	stop()
	if at := w.mark("zzfx_alice"); !at.Equal(following) {
		t.Errorf("mark = %v, want it unmoved at %v", at, following)
	}
	if got := m.Counts(); got.CatchUp != 0 || got.Events != 0 {
		t.Errorf("games counted as sent although none was: %+v", got)
	}

	w.run()
	if got := w.games(w.messages(6)["zzfx_alice"]); !slices.Equal(got, want) {
		t.Errorf("games on the topic = %v, want %v", got, want)
	}
}
