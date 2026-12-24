package load

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ryanphan07/zugzwang/internal/features"
	"github.com/ryanphan07/zugzwang/internal/parquetout"
	"github.com/ryanphan07/zugzwang/internal/tilt"
)

var ctx = context.Background()

func generate(t *testing.T, players, games int, seed uint64) string {
	t.Helper()
	dir := t.TempDir()
	rows, err := Generate(ctx, GenOptions{Out: dir, Players: players, Games: games, Seed: seed})
	if err != nil || rows != 2*games {
		t.Fatalf("generate: %d rows, %v", rows, err)
	}
	return dir
}

func rows(t *testing.T, dir string) (all []features.Row, mine []int) {
	t.Helper()
	if err := readGames(ctx, dir, func(game *[2]features.Row, i int) (bool, error) {
		all, mine = append(all, game[0], game[1]), append(mine, i)
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	return all, mine
}

func TestGenerateRepeatsItself(t *testing.T) {
	a, _ := rows(t, generate(t, 20, 500, 7))
	b, _ := rows(t, generate(t, 20, 500, 7))
	c, _ := rows(t, generate(t, 20, 500, 8))
	if !reflect.DeepEqual(a, b) {
		t.Error("the same seed gave other games")
	}
	if reflect.DeepEqual(a, c) {
		t.Error("another seed gave the same games")
	}
}

// The games must look like players at work to the tracker: in time order, no one
// in two games at once, sessions that go on and end, and every kind of loss.
func TestGenerateShape(t *testing.T) {
	const players, games = 50, 5000
	all, mine := rows(t, generate(t, players, games, 1)) // readGames checks the order and the pairs
	if len(mine) != games {
		t.Fatalf("%d games", len(mine))
	}
	for i := range all {
		if k := all[i].PlayerKey; !strings.HasPrefix(k, Prefix) && !strings.HasPrefix(k, opponentPrefix) {
			t.Fatalf("player key %q is not synthetic", k)
		}
		if all[i].Score+all[i^1].Score != 1 || all[i].Termination != all[i^1].Termination {
			t.Fatalf("game %s: its rows disagree", all[i].GameID)
		}
	}

	seen := map[string]bool{}
	var requeued, breaks, timeouts, excluded, draws int
	last := map[string]tilt.Game{}
	sessions := map[string]*tilt.Session{}
	for i, side := range mine {
		me, opp := all[2*i+side], all[2*i+1-side]
		seen[me.PlayerKey] = true
		g := tilt.NewGame(&me, &opp)
		if sessions[me.PlayerKey] == nil {
			sessions[me.PlayerKey] = &tilt.Session{}
		}
		sessions[me.PlayerKey].Next(&g)
		if _, ok := last[me.PlayerKey]; ok {
			switch gap := *g.RequeueGapS; {
			case gap < 0:
				t.Fatalf("game %s starts %.0f s before the one before it ends", g.GameID, -gap)
			case gap < tilt.SessionGapS:
				requeued++
			default:
				breaks++
			}
		}
		last[me.PlayerKey] = g
		if me.LostOnTime {
			timeouts++
		}
		if tilt.Excluded(&me) {
			excluded++
		}
		if me.Score == 0.5 {
			draws++
		}
	}
	if len(seen) != players {
		t.Errorf("%d players of %d played", len(seen), players)
	}
	for name, n := range map[string]int{"requeues": requeued, "breaks": breaks, "losses on time": timeouts, "excluded losses": excluded, "draws": draws} {
		if n == 0 {
			t.Errorf("no %s", name)
		}
	}
	if requeued < 3*breaks {
		t.Errorf("%d requeues and %d breaks: sessions are too short", requeued, breaks)
	}
}

func TestReadGamesRefuses(t *testing.T) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	row := func(game, color, player string, after time.Duration) features.Row {
		return features.Row{GameID: game, Color: color, PlayerKey: player, UTCStart: at.Add(after)}
	}
	white, black := row("a", "white", "load.1", time.Minute), row("a", "black", "opp.1", time.Minute)
	for name, c := range map[string]struct {
		rows []features.Row
		want string
	}{
		"real players":          {[]features.Row{row("a", "white", "3f9a", 0), row("a", "black", "81c2", 0)}, "only loadgen's output"},
		"two synthetic players": {[]features.Row{white, row("a", "black", "load.2", time.Minute)}, "only loadgen's output"},
		"rows apart":            {[]features.Row{white, row("b", "black", "opp.1", time.Minute)}, "not next to each other"},
		"one colour twice":      {[]features.Row{white, white}, "not next to each other"},
		"out of time order":     {[]features.Row{white, black, row("b", "white", "load.2", 0), row("b", "black", "opp.2", 0)}, "time order"},
		"half a game":           {[]features.Row{white, black, white}, "only one row"},
		"no games":              {nil, "no games"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			w, err := parquetout.New[features.Row](dir, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer w.Abort()
			if err := w.Write(c.rows); err != nil {
				t.Fatal(err)
			}
			if err := w.Commit(); err != nil {
				t.Fatal(err)
			}
			if _, err := players(ctx, dir); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("got %v, want %q", err, c.want)
			}
		})
	}
	if _, err := players(ctx, t.TempDir()); err == nil {
		t.Error("an empty directory passed")
	}
}

// A game may straddle two part files.
func TestReadGamesAcrossFiles(t *testing.T) {
	dir := t.TempDir()
	w, err := parquetout.New[features.Row](dir, 3)
	if err != nil {
		t.Fatal(err)
	}
	all, _ := rows(t, generate(t, 3, 4, 1))
	if err := w.Write(all); err != nil {
		t.Fatal(err)
	}
	if err := w.Commit(); err != nil {
		t.Fatal(err)
	}
	if parts, _ := filepath.Glob(filepath.Join(dir, "part-*.parquet")); len(parts) != 3 {
		t.Fatalf("%d parts", len(parts))
	}
	if got, _ := rows(t, dir); !reflect.DeepEqual(got, all) {
		t.Error("the rows read are not the rows written")
	}
}

func TestDue(t *testing.T) {
	for _, c := range []struct {
		event int64
		rate  float64
		want  time.Duration
	}{
		{0, 100, 0}, {50, 100, 500 * time.Millisecond}, {60000, 2000, 30 * time.Second}, {1000, 0, 0},
	} {
		if got := due(c.event, c.rate); got != c.want {
			t.Errorf("due(%d, %g) = %s, want %s", c.event, c.rate, got, c.want)
		}
	}
}

// A failed run leaves no report that could be read as its own.
func TestRunRemovesAnEarlierReport(t *testing.T) {
	out := t.TempDir()
	path := filepath.Join(out, ReportFile)
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(ctx, Options{In: t.TempDir(), Out: out}); err == nil {
		t.Fatal("a replay of nothing succeeded")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("the earlier report is still there: %v", err)
	}
}
