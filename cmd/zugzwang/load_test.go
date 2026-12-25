package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/parquet-go/parquet-go"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/ryanphan07/zugzwang/internal/features"
	"github.com/ryanphan07/zugzwang/internal/load"
	"github.com/ryanphan07/zugzwang/internal/store/storetest"
	"github.com/ryanphan07/zugzwang/internal/stream"
	"github.com/ryanphan07/zugzwang/internal/stream/streamtest"
	"github.com/ryanphan07/zugzwang/internal/tilt"
)

// replay runs the real command, which starts the real tracker, and returns its
// report.
func replay(t *testing.T, dbURL, in string, args ...string) load.Report {
	t.Helper()
	out := t.TempDir()
	cmd, output := zugzwang(t, dbURL, append([]string{"replay", "-in", in, "-out", out}, args...)...)
	if err := cmd.Run(); err != nil {
		t.Fatalf("replay: %v\n%s", err, output)
	}
	data, err := os.ReadFile(filepath.Join(out, load.ReportFile))
	if err != nil {
		t.Fatal(err)
	}
	var rep load.Report
	if err := json.Unmarshal(data, &rep); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "end-to-end lag, s") {
		t.Errorf("no table:\n%s", output)
	}
	return rep
}

// Every event replayed is committed exactly once, and each player's games reach
// the tracker in order.
func TestReplayKeepsOrderAndCommitsOnce(t *testing.T) {
	t.Parallel()
	const players, games = 40, 1500
	const events = 2 * games
	brokers, adm, topic := streamtest.Topic(t)
	_, conn := storetest.New(t)
	dbURL := conn.Config().ConnString()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	in := t.TempDir()
	if _, err := load.Generate(ctx, load.GenOptions{Out: in, Players: players, Games: games, Seed: 3}); err != nil {
		t.Fatal(err)
	}
	// Small batches, so the replay takes many transactions.
	rep := replay(t, dbURL, in, "-topic", topic, "-rate", "0", "-duration", "0", "-batch", "50")

	if rep.Players != players || rep.Produced.Events != events || rep.Tracker.Events != events || !rep.Produced.Exhausted {
		t.Errorf("players %d, produced %+v, tracker %d", rep.Players, rep.Produced, rep.Tracker.Events)
	}
	n := rep.Tracker.Counts
	if n.Scored+n.Excluded != games || n.Excluded == 0 || n.Duplicate+n.Late+n.Unpaired+n.Rejected+n.Gone != 0 {
		t.Errorf("counts %+v", n)
	}
	lag := rep.Tracker.LagSeconds
	if lag.P50 <= 0 || lag.P50 > lag.P95 || lag.P95 > lag.P99 || lag.P99 > lag.Max || rep.Tracker.EventsPerSecond <= 0 {
		t.Errorf("lag %+v, %g events/s", lag, rep.Tracker.EventsPerSecond)
	}

	// Committed exactly once: the stored offsets are the topic's ends, and there
	// are as many messages as events.
	ends, err := adm.ListEndOffsets(ctx, topic)
	if err != nil {
		t.Fatal(err)
	}
	var inTopic int64
	for id, end := range ends[topic] {
		inTopic += end.Offset
		var next int64
		err := conn.QueryRow(ctx, `SELECT next_offset FROM stream_offsets WHERE topic = $1 AND partition = $2`, topic, id).Scan(&next)
		if err != nil && err != pgx.ErrNoRows || next != end.Offset {
			t.Errorf("partition %d: offset %d, end %d (%v)", id, next, end.Offset, err)
		}
	}
	if inTopic != events {
		t.Errorf("%d messages in the topic, want %d", inTopic, events)
	}

	// Order, as the topic holds it: a player's games are on one partition, in the
	// order of the dataset.
	want := dataset(t, in)
	got := published(ctx, t, brokers, topic, events)
	if len(got) != len(want) {
		t.Fatalf("%d players in the topic, want %d", len(got), len(want))
	}
	for id, rows := range want {
		ids := make([]string, len(rows))
		for i := range rows {
			ids[i] = rows[i].GameID
		}
		if !slices.Equal(got["lichess:"+id], ids) {
			t.Errorf("%s: the topic has the games in another order, or not all of them", id)
		}
	}

	// Order, as the tracker saw it: the same streaks and sessions as scoring each
	// player's whole history at once.
	points := 0
	for id, rows := range want {
		keyed := slices.Clone(rows)
		key := features.PlayerKey(testSalt, id)
		var scored []tilt.Game
		for i := range keyed {
			if keyed[i].PlayerKey == id {
				keyed[i].PlayerKey = key
			} else {
				keyed[i].OpponentKey = key
			}
		}
		for _, g := range tilt.Build(keyed) {
			if g.PlayerKey == key {
				scored = append(scored, g)
			}
		}
		res, err := conn.Query(ctx, `SELECT game_id, streak_before, session_no FROM game_points WHERE user_id = $1 AND in_analysis ORDER BY utc_start, game_id`, id)
		if err != nil {
			t.Fatal(err)
		}
		i, session, last := 0, 0, ""
		var gameID string
		var streak, no int
		if _, err := pgx.ForEachRow(res, []any{&gameID, &streak, &no}, func() error {
			if i < len(scored) {
				g := scored[i]
				if g.SessionID != last {
					session, last = session+1, g.SessionID
				}
				if gameID != g.GameID || streak != g.Streak || no != session {
					t.Errorf("%s game %d: %s streak %d session %d, want %s %d %d", id, i, gameID, streak, no, g.GameID, g.Streak, session)
				}
			}
			i++
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if i != len(scored) {
			t.Errorf("%s: %d points, want %d", id, i, len(scored))
		}
		points += i
	}
	if points != int(n.Scored) {
		t.Errorf("%d points, %d scored", points, n.Scored)
	}

	// A second run on the same database starts clean, and keeps to its rate. A
	// slow machine may send fewer in the second, never more.
	rep = replay(t, dbURL, in, "-rate", "500", "-duration", "1s")
	if rep.Produced.Events < 2 || rep.Produced.Events > 500 || rep.Produced.Exhausted || rep.Produced.Seconds < 1 {
		t.Errorf("at 500 events/s for 1 s: %+v", rep.Produced)
	}
	if rep.Tracker.Events != rep.Produced.Events || rep.Tracker.Counts.Duplicate != 0 {
		t.Errorf("tracker %d events, counts %+v", rep.Tracker.Events, rep.Tracker.Counts)
	}
}

// dataset is each synthetic player's rows, both of each game, in file order.
func dataset(t *testing.T, dir string) map[string][]features.Row {
	t.Helper()
	rows := readRows(t, dir)
	out := map[string][]features.Row{}
	for i := 0; i < len(rows); i += 2 {
		id := rows[i].PlayerKey
		if !strings.HasPrefix(id, load.Prefix) {
			id = rows[i+1].PlayerKey
		}
		out[id] = append(out[id], rows[i], rows[i+1])
	}
	return out
}

// published reads the topic back: each key's game IDs, one per message, in the
// order of its partition. It fails if a key is on two.
func published(ctx context.Context, t *testing.T, brokers []string, topic string, n int) map[string][]string {
	t.Helper()
	cl, err := kgo.NewClient(kgo.SeedBrokers(brokers...), kgo.ConsumeTopics(topic))
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	out, partition := map[string][]string{}, map[string]int32{}
	for read := 0; read < n; {
		fetches := cl.PollFetches(ctx)
		if err := fetches.Err(); err != nil {
			t.Fatal(err)
		}
		fetches.EachRecord(func(r *kgo.Record) {
			var m struct {
				Row features.Row `json:"row"`
			}
			if err := json.Unmarshal(r.Value, &m); err != nil {
				t.Fatal(err)
			}
			key := string(r.Key)
			if p, ok := partition[key]; ok && p != r.Partition {
				t.Errorf("%s is on partitions %d and %d", key, p, r.Partition)
			}
			partition[key] = r.Partition
			out[key] = append(out[key], m.Row.GameID)
			read++
		})
	}
	return out
}

func TestMetricsServerIsLocalOnly(t *testing.T) {
	m := stream.NewMetrics()
	addr, stop, err := metricsServer(0, m, func() stream.Counts { return stream.Counts{Scored: 5} })
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	tcp := addr.(*net.TCPAddr)
	if !tcp.IP.IsLoopback() || tcp.IP.String() != "127.0.0.1" {
		t.Errorf("listening on %s", addr)
	}
	for path, want := range map[string]string{
		"/metrics":             `zugzwang_tracker_outcomes_total{outcome="scored"} 5`,
		"/debug/pprof/cmdline": "zugzwang",
	} {
		res, err := http.Get("http://127.0.0.1:" + strconv.Itoa(tcp.Port) + path)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || res.StatusCode != http.StatusOK || !strings.Contains(string(body), want) {
			t.Errorf("%s: %d %v", path, res.StatusCode, err)
		}
	}
}

func readRows(t *testing.T, dir string) []features.Row {
	t.Helper()
	rows, err := parquet.ReadFile[features.Row](filepath.Join(dir, "part-00000.parquet"))
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// The replay starts the program it is told to as the tracker, and hands it the
// warm-up, whose messages have no lag figures.
func TestReplayTrackerBinAndWarmup(t *testing.T) {
	t.Parallel()
	_, _, topic := streamtest.Topic(t)
	_, conn := storetest.New(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	in, dir := t.TempDir(), t.TempDir()
	if _, err := load.Generate(ctx, load.GenOptions{Out: in, Players: 10, Games: 400, Seed: 4}); err != nil {
		t.Fatal(err)
	}
	marker, script := filepath.Join(dir, "args"), filepath.Join(dir, "tracker.sh")
	body := "#!/bin/sh\necho \"$@\" >'" + marker + "'\nexec '" + os.Args[0] + "' \"$@\"\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	// 200 events a second for 4 s, the first 2 s of them not measured.
	rep := replay(t, conn.Config().ConnString(), in, "-topic", topic, "-rate", "200", "-duration", "4s",
		"-warmup", "2s", "-tracker-bin", script)

	args, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("the program was not started: %v", err)
	}
	if !strings.HasPrefix(string(args), "tracker ") || !strings.Contains(string(args), "-warmup 2s") {
		t.Errorf("tracker arguments %q", args)
	}
	got := rep.Tracker
	// About half; the exact split depends on when each message was sent.
	if got.Events != rep.Produced.Events || got.MeasuredEvents <= got.Events/4 || got.MeasuredEvents >= got.Events*3/4 {
		t.Errorf("events %d of %d sent, measured %d", got.Events, rep.Produced.Events, got.MeasuredEvents)
	}
}
