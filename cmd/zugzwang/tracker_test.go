package main

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/twmb/franz-go/pkg/kadm"

	"github.com/ryanphan07/zugzwang/internal/config"
	"github.com/ryanphan07/zugzwang/internal/features"
	"github.com/ryanphan07/zugzwang/internal/parquetout"
	"github.com/ryanphan07/zugzwang/internal/store/storetest"
	"github.com/ryanphan07/zugzwang/internal/stream/streamtest"
)

// TestMain lets a test start this binary as the real command: with ZZ_TEST_MAIN
// set it is zugzwang, race detector included.
func TestMain(m *testing.M) {
	if os.Getenv("ZZ_TEST_MAIN") != "" {
		// serve talks to the test's fake, and without one to a closed port:
		// no test reaches lichess.org.
		lichessBaseURL = cmp.Or(os.Getenv("ZZ_TEST_LICHESS_URL"), "http://127.0.0.1:1")
		followTopic = cmp.Or(os.Getenv("ZZ_TEST_TOPIC"), followTopic)
		main()
		return
	}
	os.Exit(m.Run())
}

const testSalt = "crash-test-salt"

// zugzwang is the command as its own process, in an empty directory so that it
// finds no .env, with only the variables a test gives it.
func zugzwang(t *testing.T, dbURL string, args ...string) (*exec.Cmd, *bytes.Buffer) {
	t.Helper()
	cmd := exec.Command(os.Args[0], args...)
	cmd.Dir = t.TempDir()
	cmd.Env = []string{"ZZ_TEST_MAIN=1", "ZZ_PLAYER_SALT=" + testSalt, "ZZ_DATABASE_URL=" + dbURL,
		"ZZ_KAFKA_BROKERS=" + os.Getenv("ZZ_TEST_KAFKA_BROKERS"), "PATH=" + os.Getenv("PATH")}
	out := &bytes.Buffer{}
	cmd.Stdout, cmd.Stderr = out, out
	return cmd, out
}

// tracker starts a tracker process with small batches, so a replay takes many
// transactions, and the shortest session timeout the broker allows, so a killed
// tracker's partitions are free again after a second.
func tracker(t *testing.T, dbURL, topic, group string) (*exec.Cmd, *bytes.Buffer) {
	t.Helper()
	cmd, out := zugzwang(t, dbURL, "tracker", "-topic", topic, "-group", group, "-batch", "10", "-session-timeout", "1s")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill() }) // an error if it has ended, as it should have
	return cmd, out
}

func users(t *testing.T, db *pgx.Conn, ids []string) {
	t.Helper()
	if _, err := db.Exec(context.Background(), `INSERT INTO users (lichess_id) SELECT unnest($1::text[])`, ids); err != nil {
		t.Fatal(err)
	}
}

// waitApplied polls until the stored offsets add up to at least n.
func waitApplied(t *testing.T, db *pgx.Conn, n int, out *bytes.Buffer) {
	t.Helper()
	for deadline := time.Now().Add(60 * time.Second); applied(t, db) < n; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out at %d of %d messages; the tracker said:\n%s", applied(t, db), n, out)
		}
	}
}

func applied(t *testing.T, db *pgx.Conn) (n int) {
	t.Helper()
	if err := db.QueryRow(context.Background(), `SELECT coalesce(sum(next_offset), 0)::int FROM stream_offsets`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// results is every row the tracker writes. updated_at is a wall clock and is
// left out; everything else must be equal between two runs.
func results(t *testing.T, db *pgx.Conn) []string {
	t.Helper()
	rows, err := db.Query(context.Background(), `
		SELECT 'point ' || to_jsonb(p)::text FROM game_points p
		UNION ALL SELECT 'state ' || (to_jsonb(s) - 'updated_at')::text FROM player_state s
		UNION ALL SELECT 'offset ' || to_jsonb(o)::text FROM stream_offsets o
		UNION ALL SELECT 'reject ' || (to_jsonb(r) - 'rejected_at')::text FROM stream_rejects r
		ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// finish stops a tracker with SIGTERM and checks that it ended by itself and
// left its group.
func finish(t *testing.T, cmd *exec.Cmd, out *bytes.Buffer, adm *kadm.Client, group string) {
	t.Helper()
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("after SIGTERM: %v\n%s", err, out)
	}
	groups, err := adm.DescribeGroups(context.Background(), group)
	if err != nil || len(groups[group].Members) != 0 {
		t.Errorf("the group still has %d members, %v", len(groups[group].Members), err)
	}
}

// TestTrackerSurvivesSIGKILL replays the same messages through an uninterrupted
// tracker and through trackers killed at random points and restarted. Every row
// they leave must be equal. ZZ_CRASH_SEED repeats a failed run's kill points.
func TestTrackerSurvivesSIGKILL(t *testing.T) {
	t.Parallel()
	const seeds, players, games = 10, 12, 120
	base := rand.Uint64N(1_000_000)
	if v := os.Getenv("ZZ_CRASH_SEED"); v != "" {
		var err error
		if base, err = strconv.ParseUint(v, 10, 64); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("seeds %d to %d; repeat with ZZ_CRASH_SEED=%d", base, base+seeds-1, base)

	_, adm, topic := streamtest.Topic(t)
	_, conn := storetest.New(t)
	url := conn.Config().ConnString()

	// The input, once, through the real replay-games command.
	ids := make([]string, players)
	var rows []features.Row
	for i := range ids {
		ids[i] = fmt.Sprintf("player%02d", i)
		for _, r := range streamtest.Games(rand.New(rand.NewPCG(uint64(i), 0)), features.PlayerKey(testSalt, ids[i]), games) {
			r.GameID = ids[i] + r.GameID // unique across players, as a real directory's are
			rows = append(rows, r)
		}
	}
	dir := t.TempDir()
	w, err := parquetout.New[features.Row](dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Write(rows); err != nil {
		t.Fatal(err)
	}
	if err := w.Commit(); err != nil {
		t.Fatal(err)
	}
	users(t, conn, ids)
	for some := range slices.Chunk(ids, 4) { // four players at once
		var cmds []*exec.Cmd
		var outs []*bytes.Buffer
		for _, id := range some {
			cmd, out := zugzwang(t, url, "replay-games", "-in", dir, "-user", id, "-topic", topic)
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			cmds, outs = append(cmds, cmd), append(outs, out)
		}
		for i, cmd := range cmds {
			if err := cmd.Wait(); err != nil || !strings.Contains(outs[i].String(), fmt.Sprintf("messages=%d\n", 2*games)) {
				t.Errorf("replay-games: %v\n%s", err, outs[i])
			}
		}
	}
	if t.Failed() {
		return
	}
	total := players * games * 2

	cmd, out := tracker(t, url, topic, topic+"-whole")
	waitApplied(t, conn, total, out)
	finish(t, cmd, out, adm, topic+"-whole")
	want := results(t, conn)
	if n := players * (games + 1); len(want) <= n {
		t.Fatalf("the uninterrupted run left %d rows, want more than %d", len(want), n)
	}

	slots := make(chan struct{}, 5) // trackers at a time: CI has few cores, and the laptop is shared
	for i := range uint64(seeds) {
		seed := base + i
		t.Run(fmt.Sprintf("seed=%d", seed), func(t *testing.T) {
			t.Parallel()
			slots <- struct{}{}
			defer func() { <-slots }()
			r := rand.New(rand.NewPCG(seed, 0))
			_, conn := storetest.New(t)
			users(t, conn, ids)
			url, group := conn.Config().ConnString(), fmt.Sprintf("%s-%d", topic, seed)

			// Kill once this many messages are applied; 0 is before the first commit.
			at := make([]int, 3+r.IntN(2))
			for i := range at {
				at[i] = r.IntN(total * 8 / 10)
			}
			slices.Sort(at)
			midway := 0
			for _, n := range at {
				cmd, out := tracker(t, url, topic, group)
				waitApplied(t, conn, n, out)
				time.Sleep(time.Duration(r.IntN(3000)) * time.Microsecond)
				cmd.Process.Kill() // SIGKILL
				cmd.Wait()
				if done := applied(t, conn); done > 0 && done < total {
					midway++
				}
			}
			if midway == 0 {
				t.Error("no kill landed inside the replay, so this seed tested nothing")
			}
			cmd, out := tracker(t, url, topic, group)
			waitApplied(t, conn, total, out)
			finish(t, cmd, out, adm, group)

			got := results(t, conn)
			if !slices.Equal(got, want) {
				t.Errorf("%d rows, the uninterrupted run left %d; killed at about %v messages", len(got), len(want), at)
				for i := range min(len(got), len(want)) {
					if got[i] != want[i] {
						t.Errorf("first difference:\n got  %s\n want %s", got[i], want[i])
						break
					}
				}
			}
			t.Logf("killed %d times, %d inside the replay, at about %v of %d messages", len(at), midway, at, total)
		})
	}
}

// replay-games refuses a player who has not signed in (D10), and Chess.com for
// anyone but the owner (D78), before it reads or sends anything.
func TestReplayGamesOnlyForSignedInPlayers(t *testing.T) {
	t.Parallel()
	_, _, topic := streamtest.Topic(t)
	_, conn := storetest.New(t)
	for _, args := range [][]string{{"-user", "stranger"}, {"-user", "stranger", "-site", "chesscom"}} {
		cmd, out := zugzwang(t, conn.Config().ConnString(), append([]string{"replay-games", "-in", t.TempDir(), "-topic", topic}, args...)...)
		if err := cmd.Run(); err == nil || !strings.Contains(out.String(), "replay-games: this user has n") || strings.Contains(out.String(), "stranger") {
			t.Errorf("%v: %v, %s", args, err, out)
		}
	}
}

func TestPlayerKeys(t *testing.T) {
	keys := playerKeys(config.Config{PlayerSalt: testSalt, LichessUser: "Owner", ChessComUser: "owner_cc"})
	for _, tc := range []struct{ user, site, account string }{ // an empty account: not trackable
		{"ann", "lichess", "ann"},
		{"owner", "lichess", "owner"},
		{"owner", "chesscom", "owner_cc"},
		{"ann", "chesscom", ""},
		{"owner_cc", "chesscom", ""},
		{"ann", "fics", ""},
	} {
		want := ""
		if tc.account != "" {
			want = features.PlayerKey(testSalt, tc.account)
		}
		if got, ok := keys(tc.user, tc.site); got != want || ok != (want != "") {
			t.Errorf("%s on %s: %q, %v; want the key of %q", tc.user, tc.site, got, ok, tc.account)
		}
	}
}
