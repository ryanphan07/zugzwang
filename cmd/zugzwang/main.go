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
	"github.com/ryanphan07/zugzwang/internal/history"
	"github.com/ryanphan07/zugzwang/internal/parse"
	"github.com/ryanphan07/zugzwang/internal/reconcile"
	"github.com/ryanphan07/zugzwang/internal/sample"
	"github.com/ryanphan07/zugzwang/internal/sources"
	"github.com/ryanphan07/zugzwang/internal/version"
)

const usage = `usage:
  zugzwang version
  zugzwang sample -month YYYY-MM [-days n] [-allow-holdout]
  zugzwang parse -in FILE.pgn[.zst] -out DIR [-workers n] [-max-error-share f]
  zugzwang history [-site chesscom|lichess]
  zugzwang reconcile -in DIR -month YYYY-MM`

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
	case "history":
		return runHistory(ctx, args[1:])
	case "reconcile":
		return runReconcile(ctx, args[1:])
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
	printStats("", st)
	fmt.Printf("wall_time=%s\n", time.Since(start).Round(time.Millisecond))
	return nil
}

// printStats prints counts only, each line prefixed (for example "lichess_").
func printStats(prefix string, st parse.Stats) {
	fmt.Printf("%sgames_read=%d\n%srows_written=%d\n", prefix, st.GamesRead, prefix, st.RowsWritten)
	for _, r := range []features.DropReason{features.DropVariant, features.DropBot, features.DropNoResult, features.DropNoClock, history.DropUnrated} {
		if n, ok := st.Dropped[r]; ok || r != history.DropUnrated {
			fmt.Printf("%sdropped_%s=%d\n", prefix, r, n)
		}
	}
	fmt.Printf("%sparse_errors=%d\n", prefix, st.ParseErrors)
}

// runHistory reads the configured accounts' own games (D33, D34). It prints
// counts, dates and durations; never a username or a token.
func runHistory(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("history", flag.ContinueOnError)
	site := fs.String("site", "", "chesscom or lichess; empty reads both")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		return errUsage
	}
	sites := []string{history.SiteChessCom, history.SiteLichess}
	switch *site {
	case "":
	case history.SiteChessCom, history.SiteLichess:
		sites = []string{*site}
	default:
		return errUsage
	}
	cfg, err := config.Load(".env")
	if err != nil {
		return err
	}
	if err := errors.Join(cfg.RequireContactEmail(), cfg.RequirePlayerSalt()); err != nil {
		return err
	}
	users := map[string]string{history.SiteChessCom: cfg.ChessComUser, history.SiteLichess: cfg.LichessUser}

	client := sources.New(cfg.ContactEmail) // one client: one request at a time across both sites
	for _, s := range sites {
		start := time.Now()
		res, err := history.Run(ctx, client, history.Options{
			Site: s, User: users[s], AllowedUser: users[s], DataDir: cfg.DataDir, Salt: cfg.PlayerSalt,
		})
		if err != nil {
			return fmt.Errorf("history %s: %w (requests=%d)", s, err, res.Requests)
		}
		p := s + "_"
		fmt.Printf("%sout=%s\n%srequests=%d\n", p, res.OutDir, p, res.Requests)
		if s == history.SiteChessCom {
			fmt.Printf("%sarchives=%d\n%sarchives_fetched=%d\n", p, res.Archives, p, res.ArchivesFetched)
		}
		printStats(p, res.Stats)
		fmt.Printf("%sfirst_date=%s\n%slast_date=%s\n%swall_time=%s\n", p, res.FirstDate, p, res.LastDate, p, time.Since(start).Round(time.Millisecond))
	}
	return nil
}

// runReconcile compares parse counts per day with Hugging Face (D35) and exits
// non-zero on any difference.
func runReconcile(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("reconcile", flag.ContinueOnError)
	in := fs.String("in", "", "a parse output directory")
	month := fs.String("month", "", "month of the parsed sample, YYYY-MM")
	if err := fs.Parse(args); err != nil || *in == "" || *month == "" || fs.NArg() > 0 {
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
	rep, err := reconcile.Run(ctx, sources.New(cfg.ContactEmail), reconcile.Options{Month: *month, InDir: *in})
	if len(rep.Days) > 0 {
		fmt.Println("utc_date    parser      hf          diff        result")
		for _, d := range rep.Days {
			result := "pass"
			if !d.Match() {
				result = "FAIL"
			}
			if errors.Is(err, reconcile.ErrCap) || (err != nil && !errors.Is(err, reconcile.ErrMismatch)) {
				result = "not compared"
			}
			fmt.Printf("%-11s %-11d %-11d %-11d %s\n", d.Date, d.Parser, d.HF, d.Parser-d.HF, result)
		}
	}
	fmt.Printf("parser_undated=%d\nparser_other_dates=%v\nhf_files_listed=%d\nhf_files_read=%v\nhf_row_groups_scanned=%d\nhf_out_of_order_row_groups=%d\nhf_null_dates=%d\nhf_stopped_after_last_day=%t\nhf_bytes=%d\nhf_requests=%d\nwall_time=%s\n",
		rep.ParserUndated, rep.ParserOther, rep.FilesListed, rep.FilesRead, rep.RowGroupsRead, rep.OutOfOrder, rep.HFNullDates,
		rep.StoppedEarly, rep.BytesRead, rep.Requests, time.Since(start).Round(time.Millisecond))
	if err != nil {
		return fmt.Errorf("reconcile: %w", err)
	}
	return nil
}
