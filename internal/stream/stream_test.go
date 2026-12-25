package stream

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"log/slog"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/parquet-go/parquet-go"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/ryanphan07/zugzwang/internal/features"
	"github.com/ryanphan07/zugzwang/internal/store"
	"github.com/ryanphan07/zugzwang/internal/store/storetest"
	"github.com/ryanphan07/zugzwang/internal/stream/streamtest"
	"github.com/ryanphan07/zugzwang/internal/tilt"
)

var ctx = context.Background()

func addUsers(t *testing.T, db *pgx.Conn, ids ...string) {
	t.Helper()
	for _, id := range ids {
		if _, err := db.Exec(ctx, `INSERT INTO users (lichess_id) VALUES ($1)`, id); err != nil {
			t.Fatal(err)
		}
	}
}

// ownKey stands in for the salted hash: in these tests a user's ID is their key.
func ownKey(userID, _ string) (string, bool) { return userID, true }

func producer(t *testing.T, brokers []string, topic string) *Producer {
	t.Helper()
	p, err := NewProducer(ctx, brokers, topic)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

func send(t *testing.T, p *Producer, user, site string, rows []features.Row) {
	t.Helper()
	if err := p.Send(ctx, user, site, rows); err != nil {
		t.Fatal(err)
	}
}

// run starts a tracker and returns it with a function that stops it cleanly.
func run(t *testing.T, opts Options) (tr *Tracker, stop func()) {
	t.Helper()
	opts.PlayerKey, opts.SessionTimeout = ownKey, 6*time.Second // so a rebalance is noticed in 0.4 s
	if opts.Group == "" {
		opts.Group = opts.Topic
	}
	tr = NewTracker(opts)
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- tr.Run(runCtx) }()
	stopped := false
	stop = func() {
		t.Helper()
		if stopped {
			return
		}
		stopped = true
		cancel()
		if err := <-done; err != nil {
			t.Errorf("tracker: %v", err)
		}
	}
	t.Cleanup(stop)
	return tr, stop
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting until %s", what)
		}
	}
}

// consumed waits until the tracker's stored offsets cover n messages.
func consumed(t *testing.T, db *store.Store, topic string, n int) {
	t.Helper()
	eventually(t, fmt.Sprintf("%d messages are applied", n), func() bool {
		offsets, err := db.StreamOffsets(ctx, topic)
		if err != nil {
			t.Fatal(err)
		}
		var sum int64
		for _, next := range offsets {
			sum += next
		}
		return sum >= int64(n)
	})
}

func points(t *testing.T, db *pgx.Conn) map[store.GameKey]store.GamePoint {
	t.Helper()
	rows, err := db.Query(ctx, `SELECT user_id, site, game_id, color, utc_start, speed_class, expected, score, residual, streak_before, session_no, in_analysis FROM game_points`)
	if err != nil {
		t.Fatal(err)
	}
	all, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (p store.GamePoint, err error) {
		err = row.Scan(&p.UserID, &p.Site, &p.GameID, &p.Color, &p.Start, &p.SpeedClass, &p.Expected, &p.Score, &p.Residual, &p.StreakBefore, &p.SessionNo, &p.InAnalysis)
		p.Start = p.Start.UTC()
		return p, err
	})
	if err != nil {
		t.Fatal(err)
	}
	out := map[store.GameKey]store.GamePoint{}
	for _, p := range all {
		out[p.GameKey] = p
	}
	if len(out) != len(all) {
		t.Errorf("%d rows for %d games: a game has two sides scored", len(all), len(out))
	}
	return out
}

// checkPoints compares a user's points with tilt.Build over all their rows, and
// expects one more, out of the analysis, for each excluded loss.
func checkPoints(t *testing.T, got map[store.GameKey]store.GamePoint, user, site string, rows []features.Row) {
	t.Helper()
	want := expected(rows, user)
	excluded, extra := 0, 0
	for i := range rows {
		if rows[i].PlayerKey == user && tilt.Excluded(&rows[i]) {
			excluded++
		}
	}
	for k, p := range got {
		if k.UserID != user {
			continue
		}
		if !p.InAnalysis {
			extra++
			continue
		}
		w, ok := want[k.GameID]
		w.GameKey = k
		if !ok || k.Site != site || !reflect.DeepEqual(p, w) {
			t.Errorf("%s: got %+v, want %+v", k.GameID, p, w)
		}
		delete(want, k.GameID)
	}
	if len(want) > 0 || extra != excluded {
		t.Errorf("%d games are missing and %d are out of the analysis, want 0 and %d", len(want), extra, excluded)
	}
}

// The committed tilt inputs, through Kafka, score like the research job:
// testdata/golden/tilt_sessions.json is sessions.py's own output (D80). Each
// player of an input is a user, because the golden covers all of them.
func TestParityThroughKafka(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("../../testdata/golden/tilt_sessions.json")
	if err != nil {
		t.Fatal(err)
	}
	var golden map[string][]struct {
		GameID    string  `json:"game_id"`
		Color     string  `json:"color"`
		PlayerKey string  `json:"player_key"`
		Speed     string  `json:"speed_class"`
		SessionID string  `json:"session_id"`
		Streak    int     `json:"prior_loss_streak"`
		Expected  float64 `json:"expected_score"`
		Residual  float64 `json:"residual"`
	}
	if err := json.Unmarshal(data, &golden); err != nil {
		t.Fatal(err)
	}
	if len(golden) != 3 {
		t.Fatalf("golden has %d inputs, want 3", len(golden))
	}
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-12 } // as internal/tilt's parity test
	for name, games := range golden {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			brokers, _, topic := streamtest.Topic(t)
			db, conn := storetest.New(t)
			dir := filepath.Join("../../testdata/parquet/tilt", name)
			all, err := parquet.ReadFile[features.Row](filepath.Join(dir, "part-00000.parquet"))
			if err != nil {
				t.Fatal(err)
			}
			site := "lichess"
			if name == "chesscom" {
				site = "chesscom"
			}
			p := producer(t, brokers, topic)
			var users []string
			sent := 0
			for i := range all {
				user := all[i].PlayerKey
				if slices.Contains(users, user) {
					continue
				}
				users = append(users, user)
				addUsers(t, conn, user)
				rows, err := PlayerRows(ctx, dir, user)
				if err != nil {
					t.Fatal(err)
				}
				send(t, p, user, site, rows)
				sent += len(rows)
			}
			_, stop := run(t, Options{Brokers: brokers, Topic: topic, Store: db})
			consumed(t, db, topic, sent)
			stop()

			got := points(t, conn)
			session, last := map[string]int{}, map[string]string{} // the golden is in time order per player
			for _, w := range games {
				if w.SessionID != last[w.PlayerKey] {
					session[w.PlayerKey]++
					last[w.PlayerKey] = w.SessionID
				}
				k := store.GameKey{PlayerSite: store.PlayerSite{UserID: w.PlayerKey, Site: site}, GameID: w.GameID}
				g, ok := got[k]
				if !ok || !g.InAnalysis || g.Color != w.Color || g.SpeedClass != w.Speed || !near(g.Expected, w.Expected) ||
					!near(g.Residual, w.Residual) || *g.StreakBefore != w.Streak || *g.SessionNo != session[w.PlayerKey] {
					t.Errorf("%s:\n got   %+v\n spark %+v, session %d", w.GameID, g, w, session[w.PlayerKey])
				}
				delete(got, k)
			}
			for k, g := range got { // what is left are the losses sessions.py excludes
				if g.InAnalysis {
					t.Errorf("%s is scored, but not in the golden", k.GameID)
				}
			}
			if name == "cases" && len(got) != 3 {
				t.Errorf("%d excluded losses, want c10, c11 and the loser's side of c12", len(got))
			}
		})
	}
}

// Two trackers in one group split the partitions; when one stops, its players
// move to the other with no row lost, doubled or scored from a stale state.
func TestRebalanceMovesPlayers(t *testing.T) {
	t.Parallel()
	brokers, _, topic := streamtest.Topic(t)
	db, conn := storetest.New(t)
	p := producer(t, brokers, topic)
	const users, games = 24, 60
	history := map[string][]features.Row{}
	for i := range users {
		user := fmt.Sprintf("user%02d", i)
		addUsers(t, conn, user)
		history[user] = streamtest.Games(rand.New(rand.NewPCG(uint64(i), 1)), user, games)
	}
	sendPart := func(from, to int) {
		for user, rows := range history {
			send(t, p, user, "lichess", rows[from:to])
		}
	}
	owned := func(tr *Tracker) int {
		tr.mu.Lock()
		defer tr.mu.Unlock()
		return len(tr.parts)
	}

	opts := Options{Brokers: brokers, Topic: topic, Store: db, Batch: 7}
	a, stopA := run(t, opts)
	sendPart(0, 40) // a owns everything and is scoring when b joins
	b, stopB := run(t, opts)
	eventually(t, "each tracker has three partitions", func() bool { return owned(a) == 3 && owned(b) == 3 })
	sendPart(40, 79) // odd: every player's 40th game is cut in half
	consumed(t, db, topic, users*79)
	if a.Counts().Scored == 0 || b.Counts().Scored == 0 {
		t.Errorf("one tracker did all the work: %+v and %+v", a.Counts(), b.Counts())
	}
	stopA()
	eventually(t, "the other tracker has every partition", func() bool { return owned(b) == partitions })
	sendPart(79, 2*games)
	consumed(t, db, topic, users*2*games)
	stopB()

	var total Counts
	total.add(a.Counts())
	total.add(b.Counts())
	if total.Scored+total.Excluded != users*games || total != (Counts{Scored: total.Scored, Excluded: total.Excluded}) {
		t.Errorf("counts %+v, want %d games once each", total, users*games)
	}
	got := points(t, conn)
	if len(got) != users*games {
		t.Errorf("game_points has %d rows, want %d", len(got), users*games)
	}
	for user, rows := range history {
		checkPoints(t, got, user, "lichess", rows)
	}
}

// snapshot is every stored result, for comparing before and after.
func snapshot(t *testing.T, db *pgx.Conn) string {
	t.Helper()
	var out string
	if err := db.QueryRow(ctx, `SELECT jsonb_build_object(
		'points', (SELECT jsonb_agg(p ORDER BY user_id, site, game_id) FROM game_points p),
		'states', (SELECT jsonb_agg(s ORDER BY user_id, site) FROM player_state s))::text`).Scan(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestRepeatsRejectsAndDeletedUsers(t *testing.T) {
	t.Parallel()
	brokers, _, topic := streamtest.Topic(t)
	db, conn := storetest.New(t)
	addUsers(t, conn, "ann", "bob")
	p := producer(t, brokers, topic)
	rows := streamtest.Games(rand.New(rand.NewPCG(3, 4)), "ann", 30)
	send(t, p, "ann", "lichess", rows[2:]) // the first game comes late
	tr, stop := run(t, Options{Brokers: brokers, Topic: topic, Store: db})
	consumed(t, db, topic, 58)
	before := snapshot(t, conn) // updated_at included: a repeat must not even touch the row

	send(t, p, "ann", "lichess", rows)
	consumed(t, db, topic, 118)
	if after := snapshot(t, conn); after != before {
		t.Errorf("a repeat changed the results:\n%s\n%s", before, after)
	}
	eventually(t, "the counts are in", func() bool { return tr.Counts().Duplicate == 29 })
	if n := tr.Counts(); n.Late != 1 || n.Scored+n.Excluded != 29 {
		t.Errorf("counts %+v, want 29 games, then 29 duplicates and 1 late", n)
	}

	// Bad messages in the middle of good ones, all on ann's partition.
	secret := `{"v":9,"note":"private"}`
	key := recordKey("ann", "lichess")
	next := streamtest.Games(rand.New(rand.NewPCG(3, 4)), "ann", 31)[60:]
	good := make([]*kgo.Record, 2)
	for i := range next {
		value, err := json.Marshal(message{version, "ann", "lichess", &next[i]})
		if err != nil {
			t.Fatal(err)
		}
		good[i] = &kgo.Record{Key: key, Value: value}
	}
	bobs, _ := pair("z", 0, 1)
	foreign, err := json.Marshal(message{version, "ann", "lichess", &bobs}) // neither player is ann
	if err != nil {
		t.Fatal(err)
	}
	if err := p.cl.ProduceSync(ctx, &kgo.Record{Key: key, Value: []byte("e4")}, good[0], &kgo.Record{Key: key, Value: []byte(secret)},
		&kgo.Record{Key: key, Value: foreign}, good[1]).FirstErr(); err != nil {
		t.Fatal(err)
	}
	send(t, p, "nobody", "lichess", streamtest.Games(rand.New(rand.NewPCG(5, 6)), "nobody", 1))
	send(t, p, "bob", "lichess", streamtest.Games(rand.New(rand.NewPCG(7, 8)), "bob", 10))
	consumed(t, db, topic, 118+5+2+20)
	got := points(t, conn)
	if len(got) != 29+1+10 {
		t.Errorf("game_points has %d rows, want ann's 30 and bob's 10", len(got))
	}
	rejects, err := conn.Query(ctx, `SELECT reason, count(*)::int FROM stream_rejects WHERE topic = $1 GROUP BY reason`, topic)
	if err != nil {
		t.Fatal(err)
	}
	reasons := map[string]int{}
	var reason string
	var n int
	if _, err := pgx.ForEachRow(rejects, []any{&reason, &n}, func() error { reasons[reason] = n; return nil }); err != nil {
		t.Fatal(err)
	}
	want := map[string]int{rejectUndecodable: 1, rejectVersion: 1, rejectPlayer: 1, rejectNoUser: 2}
	if !reflect.DeepEqual(reasons, want) {
		t.Errorf("rejects %v, want %v", reasons, want)
	}

	// Bob deletes his data and signs in again: nothing of the old state remains,
	// in Postgres or in the running tracker's memory.
	if err := db.DeleteUser(ctx, "bob"); err != nil {
		t.Fatal(err)
	}
	addUsers(t, conn, "bob")
	again := streamtest.Games(rand.New(rand.NewPCG(9, 9)), "bob", 5)
	send(t, p, "bob", "lichess", again)
	consumed(t, db, topic, 145+10)
	stop()
	checkPoints(t, points(t, conn), "bob", "lichess", again)
	if n := tr.Counts(); n.Rejected != 3 || n.Gone != 2 {
		t.Errorf("counts %+v, want 3 rejected and 2 gone", n)
	}
}

// A player who deletes their data while more of their games are on the way is
// gone, not a fault: nothing counts as rejected, and the others are scored.
func TestDeletedPlayerIsGoneNotRejected(t *testing.T) {
	t.Parallel()
	brokers, _, topic := streamtest.Topic(t)
	db, conn := storetest.New(t)
	addUsers(t, conn, "ann", "bob")
	p := producer(t, brokers, topic)
	ann := streamtest.Games(rand.New(rand.NewPCG(13, 14)), "ann", 20)
	bob := streamtest.Games(rand.New(rand.NewPCG(15, 16)), "bob", 20)
	send(t, p, "ann", "lichess", ann[:20])
	send(t, p, "bob", "lichess", bob[:20])
	tr, stop := run(t, Options{Brokers: brokers, Topic: topic, Store: db})
	consumed(t, db, topic, 40)
	if got := len(points(t, conn)); got != 20 {
		t.Fatalf("game_points has %d rows before the deletion, want 20", got)
	}

	if err := db.DeleteUser(ctx, "bob"); err != nil {
		t.Fatal(err)
	}
	send(t, p, "bob", "lichess", bob[20:])
	send(t, p, "ann", "lichess", ann[20:])
	consumed(t, db, topic, 80)
	stop()
	if n := tr.Counts(); n.Rejected != 0 || n.Gone != 20 {
		t.Errorf("counts %+v, want 0 rejected and 20 gone", n)
	}
	got := points(t, conn)
	if len(got) != 20 {
		t.Errorf("game_points has %d rows, want ann's 20 and none of bob's", len(got))
	}
	checkPoints(t, got, "ann", "lichess", ann)
}

// The same records again are neither counted nor logged a second time. It is not
// parallel, because it takes over the default logger: Go runs it while the
// parallel tests of this package wait.
func TestRedeliveredRejectsAreNotCountedAgain(t *testing.T) {
	db, _ := storetest.New(t)
	const secret = "recognisable-private-text"
	gone, err := json.Marshal(message{version, "nobody", "lichess", &streamtest.Games(rand.New(rand.NewPCG(1, 2)), "nobody", 1)[0]})
	if err != nil {
		t.Fatal(err)
	}
	records := []*kgo.Record{
		{Key: recordKey("nobody", "lichess"), Value: []byte(secret), Offset: 0},
		{Key: recordKey("nobody", "lichess"), Value: gone, Offset: 1},
	}

	var logged bytes.Buffer
	old, out, flags := slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	t.Cleanup(func() { // SetDefault also redirects package log, and does not undo that
		slog.SetDefault(old)
		log.SetOutput(out)
		log.SetFlags(flags)
	})

	tr := NewTracker(Options{Topic: "t", Store: db, PlayerKey: ownKey})
	first := &partition{next: -1, players: map[store.PlayerSite]player{}}
	restarted := &partition{next: -1, players: map[store.PlayerSite]player{}}
	for _, p := range []*partition{first, first, restarted} {
		if err := tr.apply(ctx, p, records); err != nil {
			t.Fatal(err)
		}
	}
	if n := tr.Counts(); n.Rejected != 1 || n.Gone != 1 {
		t.Errorf("counts %+v, want 1 rejected and 1 gone", n)
	}
	text := logged.String()
	want := `level=WARN msg="messages not scored" partition=0 first_offset=0 last_offset=1 no_user=1 undecodable=1`
	if strings.Count(text, "\n") != 1 || !strings.Contains(text, want) {
		t.Errorf("logged %q, want one line with %q", text, want)
	}
	if strings.Contains(text, secret) || strings.Contains(text, "nobody") {
		t.Errorf("the log has the message or the user: %q", text)
	}
}

func TestRejectSummary(t *testing.T) {
	t.Parallel()
	at := func(offset int64, reason string) store.Reject { return store.Reject{Offset: offset, Reason: reason} }
	for _, tc := range []struct {
		name    string
		rejects []store.Reject
		level   slog.Level
		want    string // the attributes; empty means no line
	}{
		{"none", nil, 0, ""},
		{"only no_user", []store.Reject{at(4, rejectNoUser), at(9, rejectNoUser)}, slog.LevelInfo,
			"[partition=3 first_offset=4 last_offset=9 no_user=2]"},
		{"only broken", []store.Reject{at(7, rejectInvalid)}, slog.LevelWarn,
			"[partition=3 first_offset=7 last_offset=7 invalid_message=1]"},
		// The tracker finds no_user last, so the offsets come out of order.
		{"mixed", []store.Reject{
			at(5, rejectUndecodable), at(6, rejectVersion), at(8, rejectPlayer), at(9, rejectUndecodable),
			at(2, rejectNoUser), at(11, rejectNoUser), at(3, rejectNoUser),
		}, slog.LevelWarn, "[partition=3 first_offset=2 last_offset=11 no_user=3 undecodable=2 unknown_player=1 unknown_version=1]"},
	} {
		level, attrs, ok := rejectSummary(3, tc.rejects)
		if ok != (tc.want != "") || ok && (level != tc.level || fmt.Sprint(attrs) != tc.want) {
			t.Errorf("%s: %v %v %v, want %v %s", tc.name, level, attrs, ok, tc.level, tc.want)
		}
	}
}

// Nothing of a broken message, its key included, reaches the summary.
func TestRejectSummaryLeavesOutTheMessage(t *testing.T) {
	t.Parallel()
	const secret = "recognisable-private-text"
	for _, value := range []string{secret, `{"v":9,"note":"` + secret + `"}`, `{"v":1,"user_id":"` + secret + `"}`} {
		_, reason := decode(&kgo.Record{Key: []byte(secret), Value: []byte(value)})
		_, attrs, ok := rejectSummary(0, []store.Reject{{Reason: reason}})
		if text := fmt.Sprint(attrs); reason == "" || !ok || strings.Contains(text, secret) {
			t.Errorf("reason %q gives %s", reason, text)
		}
	}
}

// A tracker the group has given up on may still be running. It cannot write
// twice, and what it cached before the other tracker moved on is not used.
func TestStaleTrackerCannotDoubleWrite(t *testing.T) {
	t.Parallel()
	db, conn := storetest.New(t)
	addUsers(t, conn, "ann")
	rows := streamtest.Games(rand.New(rand.NewPCG(11, 12)), "ann", 40)
	records := make([]*kgo.Record, len(rows))
	for i := range rows {
		value, err := json.Marshal(message{version, "ann", "lichess", &rows[i]})
		if err != nil {
			t.Fatal(err)
		}
		records[i] = &kgo.Record{Key: recordKey("ann", "lichess"), Value: value, Offset: int64(i)}
	}
	tr := NewTracker(Options{Topic: "t", Store: db, PlayerKey: ownKey})
	fresh := func() *partition { return &partition{next: -1, players: map[store.PlayerSite]player{}} }
	stale, owner := fresh(), fresh()
	for _, step := range []struct {
		p        *partition
		from, to int
	}{
		{stale, 0, 21}, // ends inside a game
		{owner, 21, 45},
		{stale, 21, 30}, // all applied already
		{stale, 30, 60}, // half applied already
		{owner, 45, 80},
		{stale, 60, 80},
	} {
		if err := tr.apply(ctx, step.p, records[step.from:step.to]); err != nil {
			t.Fatal(err)
		}
	}
	if n := tr.Counts(); n.Scored+n.Excluded != 40 || n.Duplicate+n.Late+n.Unpaired+n.Rejected != 0 {
		t.Errorf("counts %+v, want 40 games once each", n)
	}
	checkPoints(t, points(t, conn), "ann", "lichess", rows)
	if offsets, err := db.StreamOffsets(ctx, "t"); err != nil || offsets[0] != 80 {
		t.Errorf("offsets %v, %v; want 80", offsets, err)
	}
	// Going back means the table was restored or edited: stop, do not guess.
	if _, err := conn.Exec(ctx, `UPDATE stream_offsets SET next_offset = 3`); err != nil {
		t.Fatal(err)
	}
	if err := tr.apply(ctx, owner, records[3:]); err == nil {
		t.Error("an offset that went back was accepted")
	}
}

// An offset the topic does not have stops the tracker with an error instead of
// skipping games or reading old ones again.
func TestMissingOffsetIsAnError(t *testing.T) {
	t.Parallel()
	brokers, _, topic := streamtest.Topic(t)
	db, conn := storetest.New(t)
	if _, err := conn.Exec(ctx, `INSERT INTO stream_offsets SELECT $1, p, 1000 FROM generate_series(0, 5) p`, topic); err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := NewTracker(Options{Brokers: brokers, Topic: topic, Group: topic, Store: db, PlayerKey: ownKey}).Run(runCtx); err == nil {
		t.Error("the tracker ran on with an offset the topic does not have")
	}
}

func TestEnsureTopic(t *testing.T) {
	t.Parallel()
	brokers, adm, topic := streamtest.Topic(t)
	for range 2 { // creating and finding it
		if err := EnsureTopic(ctx, brokers, topic); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := adm.CreatePartitions(ctx, 1, topic); err != nil {
		t.Fatal(err)
	}
	eventually(t, "a topic with 7 partitions is refused", func() bool { return EnsureTopic(ctx, brokers, topic) != nil })
}
