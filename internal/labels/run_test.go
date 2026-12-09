package labels

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/parquet-go/parquet-go"

	"github.com/ryanphan07/zugzwang/internal/features"
	"github.com/ryanphan07/zugzwang/internal/parquetout"
	"github.com/ryanphan07/zugzwang/internal/uci/ucitest"
)

func TestMain(m *testing.M) {
	ucitest.ServeIfEngine()
	os.Exit(m.Run())
}

// flat answers every position with cp 0 and a winning line for fool's mate's
// last move, so labels depend on the rules, not on chance.
const flat = "../../testdata/engine/flat.uci"

func loss(id, color, term, san string, plies int32, start int) features.Row {
	return features.Row{
		GameID: id, Color: color, Termination: term, MovesSAN: san, Plies: plies, Score: 0,
		UTCStart: time.Date(2026, 11, 1, 0, start, 0, 0, time.UTC),
	}
}

const foolsMate = "f3 e5 g4 Qh4#"

func writeInput(t *testing.T, rows []features.Row) string {
	t.Helper()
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
	return dir
}

func readLabels(t *testing.T, dir string) []Row {
	t.Helper()
	rows, err := parquet.ReadFile[Row](filepath.Join(dir, "part-00000.parquet"))
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestDirSkipsAndLabels(t *testing.T) {
	engine := ucitest.Engine(t, flat)
	win := loss("w1", "black", "Normal", foolsMate, 4, 0)
	win.Score = 1
	draw := loss("d1", "white", "Normal", "e4 e5", 2, 0)
	draw.Score = 0.5
	in := writeInput(t, []features.Row{
		win, draw,
		loss("g1", "white", "Normal", foolsMate, 4, 1),
		loss("g2", "white", "Rules infraction", foolsMate, 4, 2),
		loss("g3", "white", "Unterminated", foolsMate, 4, 3),
		loss("g4", "black", "Abandoned", "e4", 1, 4),
		loss("g5", "white", "Normal", "e4 e5 Ke3 Ke6 Kd5", 5, 5),
		loss("g6", "black", "Time forfeit", "e4 e5", 2, 6),
	})
	out := t.TempDir()
	st, err := Dir(context.Background(), in, out, Options{EnginePath: engine, Workers: 3})
	if err != nil {
		t.Fatal(err)
	}
	wantSkip := map[SkipReason]int{SkipRulesInfraction: 1, SkipUnterminated: 1, SkipNoMoves: 1, SkipIllegalMoves: 1}
	if st.RowsRead != 8 || st.LossesRead != 6 || st.Labelled != 2 || len(st.Skipped) != 4 {
		t.Fatalf("stats = %+v", st)
	}
	for k, v := range wantSkip {
		if st.Skipped[k] != v {
			t.Errorf("skipped[%s] = %d, want %d", k, st.Skipped[k], v)
		}
	}
	// Fool's mate: 4 engine positions; e4 e5 lost by black: positions 1 and 2.
	if st.Positions != 6 || st.Blunders != 1 || st.Engine != "Fake 1" || st.Depth != 18 {
		t.Errorf("stats = %+v", st)
	}
	got := readLabels(t, out)
	if len(got) != 2 || got[0].GameID != "g1" || got[0].Color != "white" || !got[0].Blunder || got[0].MateMoves != 1 ||
		got[0].Positions != 4 || got[0].Engine != "Fake 1" || got[0].Depth != 18 || got[1].GameID != "g6" || got[1].Blunder {
		t.Errorf("labels = %+v", got)
	}
	if _, err := os.Stat(filepath.Join(out, StatsFile)); err != nil {
		t.Errorf("stats file: %v", err)
	}
}

// TestDirSameForAnyWorkers is the pool's race test: run under -race, every
// worker count gives byte-identical output.
func TestDirSameForAnyWorkers(t *testing.T) {
	engine := ucitest.Engine(t, flat)
	var rows []features.Row
	for i := range 40 {
		id := string(rune('a'+i%26)) + string(rune('a'+i/26))
		rows = append(rows, loss(id, "white", "Normal", foolsMate, 4, i), loss(id+"x", "black", "Normal", "e4 e5 Nf3", 3, i))
	}
	in := writeInput(t, rows)
	var first []byte
	for _, workers := range []int{1, 8} {
		out := t.TempDir()
		st, err := Dir(context.Background(), in, out, Options{EnginePath: engine, Workers: workers})
		if err != nil {
			t.Fatal(err)
		}
		if st.Labelled != 80 || st.Workers != workers {
			t.Fatalf("workers %d: stats = %+v", workers, st)
		}
		data, err := os.ReadFile(filepath.Join(out, "part-00000.parquet"))
		if err != nil {
			t.Fatal(err)
		}
		if first == nil {
			first = data
		} else if !bytes.Equal(first, data) {
			t.Errorf("workers %d: output differs from workers 1", workers)
		}
	}
}

func TestSelectLossesLimit(t *testing.T) {
	rows := []features.Row{
		loss("a", "white", "Normal", "", 1, 5),
		loss("b", "black", "Normal", "", 2, 9),
		{GameID: "won", Score: 1, UTCStart: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)},
		loss("c", "white", "Normal", "", 1, 7),
		loss("d", "white", "Normal", "", 1, 9),
	}
	ids := func(rs []features.Row) (s string) {
		for _, r := range rs {
			s += r.GameID
		}
		return s
	}
	for _, tc := range []struct {
		limit int
		want  string
	}{{0, "abcd"}, {10, "abcd"}, {2, "bd"}, {3, "bcd"}} {
		if got := ids(selectLosses(rows, "", tc.limit)); got != tc.want {
			t.Errorf("limit %d: %q, want %q (most recent kept, input order)", tc.limit, got, tc.want)
		}
	}
}

func TestDirPlayerKey(t *testing.T) {
	engine := ucitest.Engine(t, flat)
	mine := loss("g1", "white", "Normal", foolsMate, 4, 0)
	mine.PlayerKey = "me"
	theirs := loss("g2", "black", "Normal", "e4 e5", 2, 1)
	theirs.PlayerKey = "opponent"
	myWin := loss("g2", "white", "Normal", "e4 e5", 2, 1)
	myWin.PlayerKey, myWin.Score = "me", 1
	in, out := writeInput(t, []features.Row{mine, theirs, myWin}), t.TempDir()
	st, err := Dir(context.Background(), in, out, Options{EnginePath: engine, PlayerKey: "me"})
	if err != nil {
		t.Fatal(err)
	}
	if !st.PlayerOnly || st.RowsRead != 3 || st.LossesRead != 1 || st.Labelled != 1 {
		t.Errorf("stats = %+v", st)
	}
	if got := readLabels(t, out); len(got) != 1 || got[0].GameID != "g1" {
		t.Errorf("labels = %+v, want only the player's own loss", got)
	}
}

func TestDirCancelStopsEngines(t *testing.T) {
	engine := ucitest.Engine(t, flat)
	pids := t.TempDir()
	ucitest.RecordPIDs(t, pids)
	ucitest.Hang(t)
	var rows []features.Row
	for i := range 8 {
		rows = append(rows, loss(string(rune('a'+i)), "white", "Normal", foolsMate, 4, i))
	}
	in, out := writeInput(t, rows), t.TempDir()

	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() {
		_, err := Dir(ctx, in, out, Options{EnginePath: engine, Workers: 4})
		errc <- err
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		entries, _ := os.ReadDir(pids)
		if len(entries) == 4 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d of 4 engines started", len(entries))
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond) // let the workers block in "go"
	cancel()
	select {
	case err := <-errc:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Dir after cancel: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Dir did not return after cancel")
	}
	ucitest.AssertExited(t, pids)
	if parts, _ := filepath.Glob(filepath.Join(out, "*.parquet")); len(parts) != 0 {
		t.Errorf("a cancelled run left output: %v", parts)
	}
}

func TestDirEngineMissing(t *testing.T) {
	in := writeInput(t, []features.Row{loss("g1", "white", "Normal", foolsMate, 4, 0)})
	_, err := Dir(context.Background(), in, t.TempDir(), Options{EnginePath: filepath.Join(t.TempDir(), "none")})
	if err == nil {
		t.Fatal("want an error when the engine cannot start")
	}
}
