package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/http/pprof"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/ryanphan07/zugzwang/internal/load"
	"github.com/ryanphan07/zugzwang/internal/stream"
)

// metricsHost is the only address metrics and profiles are served on: there is
// no flag to widen it.
const metricsHost = "127.0.0.1"

func runLoadgen(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("loadgen", flag.ContinueOnError)
	out := fs.String("out", "", "output directory for Parquet files")
	players := fs.Int("players", 1000, "synthetic players")
	games := fs.Int("games", 40000, "games in all; each is two events")
	seed := fs.Uint64("seed", 1, "the same seed and sizes give the same games")
	if err := fs.Parse(args); err != nil || *out == "" || *players < 1 || *games < 1 || fs.NArg() > 0 {
		return errUsage
	}
	start := time.Now()
	rows, err := load.Generate(ctx, load.GenOptions{Out: *out, Players: *players, Games: *games, Seed: *seed})
	if err != nil {
		return fmt.Errorf("loadgen: %w", err)
	}
	fmt.Printf("rows_written=%d\nwall_time=%s\n", rows, time.Since(start).Round(time.Millisecond))
	return nil
}

// runReplay replays loadgen's games into a tracker it starts, and prints what
// the tracker measured.
func runReplay(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("replay", flag.ContinueOnError)
	in := fs.String("in", "", "loadgen's output directory")
	out := fs.String("out", "data/load/last", "directory for report.json")
	rate := fs.Float64("rate", 1000, "events a second; 0 means as fast as possible")
	duration := fs.Duration("duration", 30*time.Second, "how long to produce; 0 means the whole dataset")
	topic := fs.String("topic", "", "an unused topic, which is kept; empty means a new one, deleted after")
	batch := fs.Int("batch", 0, "the tracker's -batch")
	port := fs.Int("metrics-port", 0, "the tracker's -metrics-port")
	warmup := fs.Duration("warmup", 0, "the tracker's -warmup; -duration includes it")
	trackerBin := fs.String("tracker-bin", "", "program started as the tracker, with the tracker's arguments; empty means this one")
	if err := fs.Parse(args); err != nil || *in == "" || *out == "" || !(*rate >= 0) || math.IsInf(*rate, 1) ||
		*duration < 0 || *batch < 0 || *warmup < 0 || !validPort(*port) || fs.NArg() > 0 {
		return errUsage
	}
	cfg, db, err := openStream(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	bin := *trackerBin
	if bin == "" {
		if bin, err = os.Executable(); err != nil {
			return err
		}
	}
	rep, err := load.Run(ctx, load.Options{
		In: *in, Out: *out, Rate: *rate, Duration: *duration, Topic: *topic,
		Brokers: strings.Split(cfg.KafkaBrokers, ","), Salt: cfg.PlayerSalt, Store: db,
		Tracker: func(ctx context.Context, topic, group, report string) *exec.Cmd {
			// It reads the same settings: this process's environment is its own.
			cmd := exec.CommandContext(ctx, bin, "tracker", "-topic", topic, "-group", group, "-report", report,
				"-batch", strconv.Itoa(*batch), "-metrics-port", strconv.Itoa(*port), "-warmup", warmup.String())
			cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr // stdout is for the table
			return cmd
		},
	})
	if err != nil {
		return fmt.Errorf("replay: %w", err)
	}
	rep.Table(os.Stdout)
	fmt.Printf("report=%s/%s\n", *out, load.ReportFile)
	return nil
}

func validPort(p int) bool { return p >= 0 && p <= 65535 }

// metricsServer serves the tracker's /metrics, and Go's /debug/pprof, on
// 127.0.0.1 until stop is called. Port 0 takes a free one.
func metricsServer(port int, m *stream.Metrics, counts func() stream.Counts) (addr net.Addr, stop func(), err error) {
	addr, stop, err = localServer(port, metricsHandler(m, counts))
	if err != nil {
		return nil, nil, fmt.Errorf("metrics: %w", err)
	}
	slog.Info("metrics on", "address", "http://"+addr.String()+"/metrics")
	return addr, stop, nil
}

// localServer serves h on 127.0.0.1 only, until stop is called. Port 0 takes a
// free one.
func localServer(port int, h http.Handler) (addr net.Addr, stop func(), err error) {
	listener, err := net.Listen("tcp", net.JoinHostPort(metricsHost, strconv.Itoa(port)))
	if err != nil {
		return nil, nil, err
	}
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := srv.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			slog.Warn("local server ended", "error", err)
		}
	}()
	return listener.Addr(), func() {
		srv.Close() // a profile in progress is cut off; nothing waits for it
		<-done
	}, nil
}

func metricsHandler(m *stream.Metrics, counts func() stream.Counts) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		if err := m.WritePrometheus(w, counts()); err != nil {
			slog.Warn("metrics not sent", "error", err)
		}
	})
	handlePprof(mux)
	return mux
}

// handlePprof adds Go's /debug/pprof to a mux that only a localServer serves.
func handlePprof(mux *http.ServeMux) {
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
}
