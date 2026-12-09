package uci

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "github.com/ryanphan07/zugzwang/internal/testflag"
	"github.com/ryanphan07/zugzwang/internal/uci/ucitest"
)

func TestMain(m *testing.M) {
	ucitest.ServeIfEngine()
	os.Exit(m.Run())
}

const transcript = "../../testdata/engine/stockfish19_sample.uci"

var opts = Options{Threads: 1, Hash: 16}

func TestParseInfo(t *testing.T) {
	tests := []struct {
		line  string
		depth int
		score Score
		ok    bool
	}{
		{"info depth 18 seldepth 24 multipv 1 score cp -32 nodes 282506 pv e7e5 g1f3", 18, Score{CP: -32}, true},
		{"info depth 18 seldepth 2 multipv 1 score mate 1 nodes 541 pv d8h4", 18, Score{IsMate: true, Mate: 1}, true},
		{"info depth 18 seldepth 9 score mate -3 nodes 10 pv a2a3", 18, Score{IsMate: true, Mate: -3}, true},
		{"info depth 18 seldepth 30 score cp 15 lowerbound nodes 5", 18, Score{CP: 15}, true},
		{"info depth 17 seldepth 18 score cp 4 nodes 5", 17, Score{CP: 4}, true}, // seldepth is not depth
		{"info depth 18 currmove e2e4 currmovenumber 1", 0, Score{}, false},
		{"info string NNUE evaluation using nn-x.nnue", 0, Score{}, false},
		{"info depth 18 score wdl 1 2 3", 0, Score{}, false},
		{"bestmove e2e4", 0, Score{}, false},
		{"", 0, Score{}, false},
	}
	for _, tc := range tests {
		d, s, ok := ParseInfo(tc.line)
		if ok != tc.ok || (ok && (d != tc.depth || s != tc.score)) {
			t.Errorf("ParseInfo(%q) = %d, %+v, %v; want %d, %+v, %v", tc.line, d, s, ok, tc.depth, tc.score, tc.ok)
		}
	}
}

func TestEvalReplaysTranscript(t *testing.T) {
	path := ucitest.Engine(t, transcript)
	ctx := context.Background()
	e, err := Start(ctx, path, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if e.Name() != "Stockfish 19" {
		t.Errorf("Name = %q", e.Name())
	}
	if err := e.NewGame(ctx); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		moves []string
		want  Score
	}{
		{[]string{"e2e4"}, Score{CP: -32}}, // depth 18, not the later-printed depth 17 line
		{[]string{"f2f3", "e7e5", "g2g4"}, Score{IsMate: true, Mate: 1}},
	}
	for _, tc := range tests {
		got, err := e.Eval(ctx, tc.moves, 18)
		if err != nil || got != tc.want {
			t.Errorf("Eval(%v) = %+v, %v; want %+v", tc.moves, got, err, tc.want)
		}
	}
	if _, err := e.Eval(ctx, []string{"d2d4"}, 18); err == nil {
		t.Error("Eval with no depth-18 line: want an error")
	}
	// The engine stays usable after an answer without a score.
	if got, err := e.Eval(ctx, []string{"e2e4"}, 18); err != nil || got.CP != -32 {
		t.Errorf("Eval after error = %+v, %v", got, err)
	}
}

func TestStartFailsWithoutEngine(t *testing.T) {
	if _, err := Start(context.Background(), filepath.Join(t.TempDir(), "missing"), opts); err == nil {
		t.Fatal("want an error for a missing binary")
	}
}

func TestCancelKillsEngine(t *testing.T) {
	path := ucitest.Engine(t, transcript)
	pids := t.TempDir()
	ucitest.RecordPIDs(t, pids)
	ucitest.Hang(t)
	ctx, cancel := context.WithCancel(context.Background())
	e, err := Start(ctx, path, opts)
	if err != nil {
		t.Fatal(err)
	}
	errc := make(chan error, 1)
	go func() {
		_, err := e.Eval(ctx, []string{"e2e4"}, 18)
		errc <- err
	}()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case err := <-errc:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Eval after cancel: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Eval did not return after cancel")
	}
	e.Close() // idempotent; waits for the process
	ucitest.AssertExited(t, pids)
}
