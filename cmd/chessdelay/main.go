// Command chessdelay runs D11's delay test on the owner's Chess.com account:
// how long do finished games take to appear in the public API?
//
// Not used: the delay test was dropped on 2026-12-24 (docs/plan.md).
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ryanphan07/zugzwang/internal/config"
	"github.com/ryanphan07/zugzwang/internal/history"
	"github.com/ryanphan07/zugzwang/internal/sources"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:])
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("chessdelay", flag.ContinueOnError)
	games := fs.Int("games", 0, fmt.Sprintf("how many games you will play (required, at least %d)", history.MinDelayGames))
	interval := fs.Duration("interval", 20*time.Second, "time between polls (at least 10s)")
	wait := fs.Duration("wait", 90*time.Minute, "longest the run lasts")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *games < history.MinDelayGames || *interval < history.MinDelayInterval || *wait <= 0 || fs.NArg() > 0 {
		return fmt.Errorf("usage: chessdelay -games n (at least %d) [-interval d (at least %s)] [-wait d (above 0)]",
			history.MinDelayGames, history.MinDelayInterval)
	}
	cfg, err := config.Load(".env")
	if err != nil {
		return err
	}
	if err := cfg.RequireContactEmail(); err != nil {
		return err
	}
	if cfg.ChessComUser == "" {
		return errors.New("ZZ_CHESSCOM_USER is unset; set it in .env")
	}

	res, runErr := history.Delay(ctx, sources.New(cfg.ContactEmail), history.DelayOptions{
		User: cfg.ChessComUser, AllowedUser: cfg.ChessComUser,
		Games: *games, Interval: *interval, Wait: *wait, Out: os.Stdout,
	})
	if res.Start.IsZero() { // refused before the first request
		return runErr
	}
	history.WriteDelaySummary(os.Stdout, res)
	path, saveErr := history.SaveDelay(cfg.DataDir, res)
	if saveErr == nil {
		fmt.Printf("saved=%s\n", path)
	}
	return errors.Join(runErr, saveErr)
}
