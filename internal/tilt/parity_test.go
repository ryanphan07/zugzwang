package tilt

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parquet-go/parquet-go"

	"github.com/ryanphan07/zugzwang/internal/features"
	"github.com/ryanphan07/zugzwang/internal/history"
	"github.com/ryanphan07/zugzwang/internal/parquetout"
	"github.com/ryanphan07/zugzwang/internal/testflag"
)

const (
	parityDir  = "../../testdata/parquet/tilt"
	goldenPath = "../../testdata/golden/tilt_sessions.json"
	me         = "zzfx_me"
)

// historyFiles answers internal/history from testdata/history, with no network.
type historyFiles struct{}

func (historyFiles) Get(_ context.Context, url string) (*http.Response, error) {
	file := map[string]string{
		"/pub/player/" + me + "/games/archives": "chesscom/archives.json",
		"/pub/player/" + me + "/games/2026/10":  "chesscom/2026-10.json",
		"/pub/player/" + me + "/games/2026/11":  "chesscom/2026-11.json",
		"/api/games/user/" + me:                 "lichess/export.pgn",
	}[strings.SplitN(strings.TrimPrefix(url, "http://fixture"), "?", 2)[0]]
	f, err := os.Open(filepath.Join("../../testdata/history", file))
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.ReadCloser(f)}, nil
}

func (h historyFiles) GetAccept(ctx context.Context, url, _ string) (*http.Response, error) {
	return h.Get(ctx, url)
}

// parityInput writes one input's Parquet to a new directory and returns the bytes.
func parityInput(t *testing.T, name string) []byte {
	t.Helper()
	dir := t.TempDir()
	if name == "cases" {
		w, err := parquetout.New[features.Row](dir, 1000)
		if err != nil {
			t.Fatal(err)
		}
		if err := w.Write(caseRows()); err != nil {
			t.Fatal(err)
		}
		if err := w.Commit(); err != nil {
			t.Fatal(err)
		}
	} else {
		res, err := history.Run(context.Background(), historyFiles{}, history.Options{
			Site: name, User: me, AllowedUser: me, DataDir: dir, Salt: testflag.Salt, BaseURL: "http://fixture",
			Now: func() time.Time { return time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC) },
		})
		if err != nil {
			t.Fatal(err)
		}
		dir = res.OutDir
	}
	data, err := os.ReadFile(filepath.Join(dir, "part-00000.parquet"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// caseRows covers what the small history fixtures do not: a gap of exactly 30
// minutes and just under, overlaps, streaks across sessions and speeds, draws,
// exclusions, players who never moved and losses on time.
func caseRows() []features.Row {
	t0 := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	var rows []features.Row
	var at int // seconds after t0 at which the next game starts
	type game struct {
		id          string
		gap         int // seconds after the previous game's estimated end
		opp         string
		base, inc   int32
		score       float64 // player a's, who has white
		termination string
		unmoved     bool // black never moved
		oppRating   int32
	}
	i32 := func(v int32) *int32 { return &v }
	for _, g := range []game{
		{"c01", 0, "b", 60, 0, 0, "Normal", false, 1500},
		{"c02", 5, "b", 60, 0, 0, "Normal", false, 1612},        // fast requeue after a loss
		{"c03", 10, "c", 180, 2, 0, "Normal", false, 1388},      // exactly 10 s
		{"c04", 1799, "b", 180, 0, 0, "Normal", false, 1500},    // same session, streak 3
		{"c05", 1800, "b", 180, 0, 0, "Normal", false, 1701},    // exactly 30 minutes: new session
		{"c06", 20, "c", 15, 0, 0, "Time forfeit", false, 1500}, // ultrabullet loss on time joins the streak
		{"c07", 20, "c", 60, 1, 0.5, "Normal", false, 1433},     // a draw ends the streak
		{"c08", -61, "b", 60, 0, 0, "Normal", false, 1500},      // overlap
		{"c09", -60, "b", 60, 0, 1, "Normal", false, 1500},      // exactly -60: not an overlap
		{"c10", 30, "c", 60, 0, 0, "Rules infraction", false, 1500},
		{"c11", 30, "c", 600, 0, 0, "Unterminated", false, 1500},
		{"c12", 30, "c", 300, 3, 1, "Rules infraction", false, 1500}, // the winner's row stays
		{"c13", 30, "c", 300, 0, 1, "Time forfeit", true, 1500},      // black never moved and lost on time
		{"c14", 30, "c", 1800, 30, 1, "Abandoned", true, 1500},
	} {
		at += g.gap
		start := t0.Add(time.Duration(at) * time.Second)
		plies := int32(61)
		if g.unmoved {
			plies = 1
		}
		moves := [2]int32{(plies + 1) / 2, plies / 2}
		clock := [2]*int32{i32(g.base), i32(g.base)}
		end := [2]*int32{i32(g.base / 2), i32(g.base / 3)}
		if g.unmoved {
			clock[1], end[1] = nil, nil
		}
		for i, color := range []string{"white", "black"} {
			key, opp, score := "a", g.opp, g.score
			rating, oppRating := int32(1500), g.oppRating
			if i == 1 {
				key, opp, score = g.opp, "a", 1-g.score
				rating, oppRating = oppRating, rating
			}
			rows = append(rows, features.Row{
				GameID: g.id, Color: color, PlayerKey: key, OpponentKey: opp, UTCStart: start,
				Speed: "bullet", BaseSeconds: g.base, IncrementSeconds: g.inc, Rating: rating, OpponentRating: oppRating,
				Score: score, Termination: g.termination, Plies: plies, ClockStartS: clock[i], ClockEndS: end[i],
				LostOnTime: score == 0 && g.termination == "Time forfeit", MovesSAN: "c4 c5",
			})
			used := g.inc * moves[i]
			switch lost := score == 0 && g.termination == "Time forfeit"; {
			case clock[i] == nil && lost:
				used = g.base
			case clock[i] == nil:
				used = 0
			case lost:
				used += g.base
			default:
				used += g.base - *end[i]
			}
			at += int(used) // the next gap counts from this game's estimated end
		}
	}
	return rows
}

// The Spark golden's inputs are this repository's own output, so a change in
// internal/history or the parser shows up here first. Regenerate with
// go test ./internal/tilt -update (no Spark), then make tilt-golden.
func TestParityInputs(t *testing.T) {
	for _, name := range []string{history.SiteChessCom, history.SiteLichess, "cases"} {
		got := parityInput(t, name)
		path := filepath.Join(parityDir, name, "part-00000.parquet")
		if *testflag.Update {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, got, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%v (create it with -update)", err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s is stale; run go test ./internal/tilt -update, then make tilt-golden", path)
		}
	}
}

// goldenGame is one row of sessions.py's output, written by
// spark/tests/test_tilt_golden.py.
type goldenGame struct {
	GameID    string   `json:"game_id"`
	Color     string   `json:"color"`
	PlayerKey string   `json:"player_key"`
	Speed     string   `json:"speed_class"`
	SessionID string   `json:"session_id"`
	GameIndex int      `json:"game_index"`
	Streak    int      `json:"prior_loss_streak"`
	GapS      *float64 `json:"requeue_gap_s"`
	Expected  float64  `json:"expected_score"`
	Residual  float64  `json:"residual"`
	Overlap   bool     `json:"overlap_excluded"`
}

// TestParityWithSpark: the Go rules give every game the same session, index,
// streak, gap and residual as the research job.
func TestParityWithSpark(t *testing.T) {
	data, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("%v (create it with make tilt-golden)", err)
	}
	var golden map[string][]goldenGame
	if err := json.Unmarshal(data, &golden); err != nil {
		t.Fatal(err)
	}
	if len(golden) != 3 {
		t.Fatalf("golden has %d inputs, want 3", len(golden))
	}
	// pow may differ by one unit in the last place between Java and Go.
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-12 }
	for name, want := range golden {
		rows, err := parquet.ReadFile[features.Row](filepath.Join(parityDir, name, "part-00000.parquet"))
		if err != nil {
			t.Fatal(err)
		}
		got := Build(rows)
		if len(got) != len(want) || len(want) == 0 {
			t.Errorf("%s: %d games, Spark has %d", name, len(got), len(want))
			continue
		}
		for i, w := range want {
			g := got[i]
			same := g.GameID == w.GameID && g.Color == w.Color && g.PlayerKey == w.PlayerKey &&
				g.SpeedClass == w.Speed && g.SessionID == w.SessionID && g.GameIndex == w.GameIndex &&
				g.Streak == w.Streak && g.Overlap == w.Overlap && near(g.Expected, w.Expected) && near(g.Residual, w.Residual) &&
				(g.RequeueGapS == nil) == (w.GapS == nil) && (g.RequeueGapS == nil || *g.RequeueGapS == *w.GapS)
			if !same {
				t.Errorf("%s game %d:\n go    %+v\n spark %+v", name, i, g, w)
			}
		}
	}
}
