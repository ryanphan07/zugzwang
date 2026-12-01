// Command zugzwang is the project's CLI. Subcommands arrive with the sessions that build them.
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
	"github.com/ryanphan07/zugzwang/internal/features"
	"github.com/ryanphan07/zugzwang/internal/parse"
	"github.com/ryanphan07/zugzwang/internal/sample"
	"github.com/ryanphan07/zugzwang/internal/sources"
	"github.com/ryanphan07/zugzwang/internal/version"
)

const usage = `usage:
  zugzwang version
  zugzwang sample -month YYYY-MM [-days n] [-allow-holdout]
  zugzwang parse -in FILE.pgn[.zst] -out DIR [-workers n] [-max-error-share f]`

var errUsage = errors.New(usage)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:])
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		if errors.Is(err, errUsage) {
			os.Exit(2)
		}
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errUsage
	}
	switch args[0] {
	case "version":
		fmt.Println(version.String())
		return nil
	case "sample":
		return runSample(ctx, args[1:])
	case "parse":
		return runParse(ctx, args[1:])
	}
	return errUsage
}

func runSample(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("sample", flag.ContinueOnError)
	month := fs.String("month", "", "month of the database file, YYYY-MM")
	days := fs.Int("days", 3, "number of days to keep from the start of the month")
	allowHoldout := fs.Bool("allow-holdout", false, "allow the holdout month "+sample.HoldoutMonth+" (the Z2 holdout run only, D23)")
	if err := fs.Parse(args); err != nil || *month == "" || fs.NArg() > 0 {
		return errUsage
	}
	cfg, err := config.Load(".env")
	if err != nil {
		return err
	}
	if err := cfg.RequireContactEmail(); err != nil {
		return err
	}

	start := time.Now()
	res, err := sample.Run(ctx, sources.New(cfg.ContactEmail), sample.Options{Month: *month, Days: *days, DataDir: cfg.DataDir, AllowHoldout: *allowHoldout})
	if err != nil {
		return fmt.Errorf("sample: %w (bytes_streamed=%d games=%d)", err, res.BytesStreamed, res.Games)
	}
	fmt.Printf("path=%s\nbytes_streamed=%d\nfile_bytes=%d\ngames=%d\nwall_time=%s\n",
		res.Path, res.BytesStreamed, res.FileBytes, res.Games, time.Since(start).Round(time.Millisecond))
	return nil
}

func runParse(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("parse", flag.ContinueOnError)
	in := fs.String("in", "", "input .pgn or .pgn.zst file")
	out := fs.String("out", "", "output directory for Parquet files")
	workers := fs.Int("workers", 0, "parser goroutines; 0 means GOMAXPROCS")
	maxShare := fs.Float64("max-error-share", parse.DefaultMaxErrorShare, "fail, leaving -out unchanged, if more than this share of games fail to parse (D27)")
	if err := fs.Parse(args); err != nil || *in == "" || *out == "" || fs.NArg() > 0 {
		return errUsage
	}
	cfg, err := config.Load(".env")
	if err != nil {
		return err
	}
	if err := cfg.RequirePlayerSalt(); err != nil {
		return err
	}

	start := time.Now()
	st, err := parse.File(ctx, *in, *out, parse.Options{Salt: cfg.PlayerSalt, Workers: *workers, MaxErrorShare: *maxShare})
	if err != nil {
		return fmt.Errorf("parse: %w (games_read=%d parse_errors=%d)", err, st.GamesRead, st.ParseErrors)
	}
	fmt.Printf("games_read=%d\nrows_written=%d\n", st.GamesRead, st.RowsWritten)
	for _, r := range []features.DropReason{features.DropVariant, features.DropBot, features.DropNoResult, features.DropNoClock} {
		fmt.Printf("dropped_%s=%d\n", r, st.Dropped[r])
	}
	fmt.Printf("parse_errors=%d\nwall_time=%s\n", st.ParseErrors, time.Since(start).Round(time.Millisecond))
	return nil
}
