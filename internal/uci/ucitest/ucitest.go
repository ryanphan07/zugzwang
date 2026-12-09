// Package ucitest is a fake UCI engine for tests, the one external boundary
// the labeler's tests mock: the test binary re-executes itself as the engine
// and replays a recorded transcript (testdata/engine/*.uci).
//
// Transcript format: "id name <name>" sets the engine name. A line starting
// with "position " opens a block for exactly that command; the lines up to
// the next block are printed on "go". "position *" is the block for any
// position not listed. Lines starting with # are comments.
package ucitest

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

const (
	envTranscript = "ZZ_FAKE_UCI_TRANSCRIPT"
	envPIDDir     = "ZZ_FAKE_UCI_PIDDIR"
	envHang       = "ZZ_FAKE_UCI_HANG"
)

// ServeIfEngine must be the first call in TestMain. When the process was
// started as a fake engine it serves stdin and exits; otherwise it returns.
func ServeIfEngine() {
	path := os.Getenv(envTranscript)
	if path == "" {
		return
	}
	if err := serve(path); err != nil {
		fmt.Fprintln(os.Stderr, "fake engine:", err)
		os.Exit(1)
	}
	os.Exit(0)
}

// Engine returns a path that starts the fake engine replaying transcript.
// The settings are environment variables, so the test cannot run in parallel.
func Engine(t testing.TB, transcript string) string {
	t.Helper()
	abs, err := filepath.Abs(transcript)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(envTranscript, abs)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return exe
}

// RecordPIDs makes every fake engine started from now on write its process ID
// to a file in dir.
func RecordPIDs(t testing.TB, dir string) { t.Setenv(envPIDDir, dir) }

// Hang makes every fake engine started from now on never answer "go".
func Hang(t testing.TB) { t.Setenv(envHang, "1") }

func serve(path string) error {
	name, blocks, err := load(path)
	if err != nil {
		return err
	}
	if dir := os.Getenv(envPIDDir); dir != "" {
		pid := strconv.Itoa(os.Getpid())
		if err := os.WriteFile(filepath.Join(dir, pid), []byte(pid), 0o644); err != nil {
			return err
		}
	}
	hang := os.Getenv(envHang) != ""
	out := bufio.NewWriter(os.Stdout)
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	position := ""
	for sc.Scan() {
		cmd := strings.TrimSpace(sc.Text())
		switch {
		case cmd == "uci":
			fmt.Fprintf(out, "id name %s\nuciok\n", name)
		case cmd == "isready":
			fmt.Fprintln(out, "readyok")
		case cmd == "quit":
			return out.Flush()
		case strings.HasPrefix(cmd, "position "):
			position = cmd
		case strings.HasPrefix(cmd, "go"):
			if hang {
				out.Flush()
				select {} // until killed
			}
			lines, ok := blocks[position]
			if !ok {
				lines, ok = blocks["position *"]
			}
			if !ok {
				lines = []string{"info string no recorded answer", "bestmove (none)"}
			}
			for _, l := range lines {
				fmt.Fprintln(out, l)
			}
		}
		if err := out.Flush(); err != nil {
			return err
		}
	}
	return sc.Err()
}

func load(path string) (string, map[string][]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", nil, err
	}
	name := "Fake 1"
	blocks := map[string][]string{}
	key := ""
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "" || strings.HasPrefix(line, "#"):
		case strings.HasPrefix(line, "id name "):
			name = strings.TrimPrefix(line, "id name ")
		case strings.HasPrefix(line, "position "):
			key = line
			blocks[key] = nil
		case key != "":
			blocks[key] = append(blocks[key], line)
		}
	}
	return name, blocks, nil
}

// AssertExited checks that every fake engine that recorded its PID in dir has
// exited and been reaped.
func AssertExited(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) == 0 {
		t.Fatalf("no engine PIDs recorded (err %v)", err)
	}
	for _, ent := range entries {
		pid, err := strconv.Atoi(ent.Name())
		if err != nil {
			t.Fatal(err)
		}
		if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
			t.Errorf("engine process %d still exists (kill 0: %v)", pid, err)
		}
	}
}
