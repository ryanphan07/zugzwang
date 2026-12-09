// Package uci runs a UCI chess engine (Stockfish) as a child process and asks
// it for the score of a position at a fixed depth (D59). One Engine is one
// process and is used by one goroutine at a time.
package uci

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Score is the engine's score for the side to move.
type Score struct {
	IsMate bool
	CP     int // centipawns, when !IsMate
	Mate   int // when IsMate: > 0 the side to move mates in Mate moves, < 0 it is mated
}

// Options are the UCI options set once after the handshake.
type Options struct {
	Threads int
	Hash    int // MB
}

// Engine is a running engine process. Close it when done; cancelling the
// context given to Start also kills the process.
type Engine struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	lines chan string   // stdout lines; closed when the reader exits
	stop  chan struct{} // closed by Close, releases a reader blocked on send
	name  string
	once  sync.Once
}

// Start launches the engine at path, completes the UCI handshake, sets opts
// and waits until the engine is ready.
func Start(ctx context.Context, path string, opts Options) (*Engine, error) {
	cmd := exec.CommandContext(ctx, path)
	cmd.WaitDelay = time.Second
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start engine: %w", err)
	}
	e := &Engine{cmd: cmd, stdin: stdin, lines: make(chan string, 64), stop: make(chan struct{})}
	go e.read(stdout)

	err = e.handshake(ctx, opts)
	if err != nil {
		e.Close()
		return nil, err
	}
	return e, nil
}

// Name is the engine's "id name", for example "Stockfish 19".
func (e *Engine) Name() string { return e.name }

// NewGame clears the engine's hash and history before a new game (D59).
func (e *Engine) NewGame(ctx context.Context) error {
	if err := e.send("ucinewgame"); err != nil {
		return err
	}
	return e.ready(ctx)
}

// Eval scores the position after moves (UCI notation, from the start
// position) at depth. The score is the last info line at exactly that depth
// before bestmove.
func (e *Engine) Eval(ctx context.Context, moves []string, depth int) (Score, error) {
	pos := "position startpos"
	if len(moves) > 0 {
		pos += " moves " + strings.Join(moves, " ")
	}
	if err := e.send(pos, "go depth "+strconv.Itoa(depth)); err != nil {
		return Score{}, err
	}
	var last *Score
	for {
		line, err := e.next(ctx)
		if err != nil {
			return Score{}, err
		}
		if strings.HasPrefix(line, "bestmove") {
			if last == nil {
				return Score{}, fmt.Errorf("engine gave no score at depth %d", depth)
			}
			return *last, nil
		}
		if d, s, ok := ParseInfo(line); ok && d == depth {
			last = &s
		}
	}
}

// Close kills the process and waits for it and its reader to exit. Engine
// state is per process, so nothing is lost by not sending quit.
func (e *Engine) Close() {
	e.once.Do(func() {
		close(e.stop)
		e.stdin.Close()
		_ = e.cmd.Process.Kill()
		for range e.lines { // drain until the reader sees EOF
		}
		_ = e.cmd.Wait() // "signal: killed" is expected
	})
}

// ParseInfo reads the depth and score of an "info" line. ok is false for any
// other line, or an info line without both.
func ParseInfo(line string) (depth int, s Score, ok bool) {
	f := strings.Fields(line)
	if len(f) == 0 || f[0] != "info" {
		return 0, Score{}, false
	}
	haveDepth, haveScore := false, false
	for i := 1; i+1 < len(f); i++ {
		switch f[i] {
		case "depth":
			n, err := strconv.Atoi(f[i+1])
			if err != nil {
				return 0, Score{}, false
			}
			depth, haveDepth = n, true
		case "score":
			if i+2 >= len(f) {
				return 0, Score{}, false
			}
			n, err := strconv.Atoi(f[i+2])
			if err != nil {
				return 0, Score{}, false
			}
			switch f[i+1] {
			case "cp":
				s = Score{CP: n}
			case "mate":
				s = Score{IsMate: true, Mate: n}
			default:
				return 0, Score{}, false
			}
			haveScore = true
		case "pv", "string":
			i = len(f) // moves or free text follow; nothing more to read
		}
	}
	return depth, s, haveDepth && haveScore
}

func (e *Engine) handshake(ctx context.Context, opts Options) error {
	if err := e.send("uci"); err != nil {
		return err
	}
	for {
		line, err := e.next(ctx)
		if err != nil {
			return fmt.Errorf("uci handshake: %w", err)
		}
		if name, ok := strings.CutPrefix(line, "id name "); ok {
			e.name = strings.TrimSpace(name)
		}
		if line == "uciok" {
			break
		}
	}
	if e.name == "" {
		return errors.New("uci handshake: engine sent no id name")
	}
	if err := e.send(
		"setoption name Threads value "+strconv.Itoa(opts.Threads),
		"setoption name Hash value "+strconv.Itoa(opts.Hash),
	); err != nil {
		return err
	}
	return e.ready(ctx)
}

func (e *Engine) ready(ctx context.Context) error {
	if err := e.send("isready"); err != nil {
		return err
	}
	for {
		line, err := e.next(ctx)
		if err != nil {
			return err
		}
		if line == "readyok" {
			return nil
		}
	}
}

func (e *Engine) send(cmds ...string) error {
	if _, err := io.WriteString(e.stdin, strings.Join(cmds, "\n")+"\n"); err != nil {
		return fmt.Errorf("write to engine: %w", err)
	}
	return nil
}

// next returns the next stdout line. On cancellation it kills the engine, so a
// half-answered command never leaves stale output for the next caller.
func (e *Engine) next(ctx context.Context) (string, error) {
	select {
	case line, ok := <-e.lines:
		if !ok {
			return "", errors.New("engine exited")
		}
		return line, nil
	case <-ctx.Done():
		e.Close()
		return "", ctx.Err()
	}
}

func (e *Engine) read(stdout io.Reader) {
	defer close(e.lines)
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		select {
		case e.lines <- strings.TrimRight(sc.Text(), "\r"):
		case <-e.stop:
			for sc.Scan() { // keep reading so the process never blocks on a full pipe
			}
			return
		}
	}
}
