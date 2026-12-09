// Command zugzwang is the project's CLI. Subcommands arrive with the sessions that build them.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/ryanphan07/zugzwang/internal/config"
	"github.com/ryanphan07/zugzwang/internal/features"
	"github.com/ryanphan07/zugzwang/internal/history"
	"github.com/ryanphan07/zugzwang/internal/labels"
	"github.com/ryanphan07/zugzwang/internal/parse"
	"github.com/ryanphan07/zugzwang/internal/reconcile"
	"github.com/ryanphan07/zugzwang/internal/s3sink"
	"github.com/ryanphan07/zugzwang/internal/sample"
	"github.com/ryanphan07/zugzwang/internal/sources"
	"github.com/ryanphan07/zugzwang/internal/version"
)

const usage = `usage:
  zugzwang version
  zugzwang sample -month YYYY-MM [-days n] [-allow-holdout]
  zugzwang parse -in FILE.pgn[.zst]|URL -out DIR|s3://bucket/prefix [-days n] [-workers n] [-max-error-share f]
  zugzwang history [-site chesscom|lichess]
  zugzwang reconcile -in DIR -month YYYY-MM
  zugzwang label -in DIR -out DIR [-workers n] [-limit n] [-site chesscom|lichess]`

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
	case "label":
		return runLabel(ctx, args[1:])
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

// maxStreamTime caps a parse that streams a monthly file (D49): the ECS task
// stops itself rather than run, and bill, without end.
const maxStreamTime = 20 * time.Hour

func runParse(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("parse", flag.ContinueOnError)
	in := fs.String("in", "", "input .pgn or .pgn.zst file, or a Lichess monthly file URL")
	out := fs.String("out", "", "output directory for Parquet files, or s3://bucket/prefix")
	days := fs.Int("days", 0, "URL input only: keep the first n days; 0 means the whole month")
	workers := fs.Int("workers", 0, "parser goroutines; 0 means GOMAXPROCS")
	maxShare := fs.Float64("max-error-share", parse.DefaultMaxErrorShare, "fail, leaving -out unchanged, if more than this share of games fail to parse (D27)")
	if err := fs.Parse(args); err != nil || *in == "" || *out == "" || fs.NArg() > 0 {
		return errUsage
	}
	fromURL := strings.HasPrefix(*in, "https://") || strings.HasPrefix(*in, "http://")
	if *days != 0 && !fromURL {
		return errors.New("-days applies only to a URL input")
	}
	cfg, err := config.Load(".env")
	if err != nil {
		return err
	}
	if err := cfg.RequirePlayerSalt(); err != nil {
		return err
	}
	opts := parse.Options{Salt: cfg.PlayerSalt, Workers: *workers, MaxErrorShare: *maxShare}

	start := time.Now()
	var st parse.Stats
	switch {
	case !fromURL && !strings.HasPrefix(*out, "s3://"):
		st, err = parse.File(ctx, *in, *out, opts)
	default:
		st, err = parseStream(ctx, cfg, *in, *out, *days, fromURL, opts)
	}
	if err != nil {
		return fmt.Errorf("parse: %w (games_read=%d parse_errors=%d)", err, st.GamesRead, st.ParseErrors)
	}
	printStats("", st)
	fmt.Printf("wall_time=%s\n", time.Since(start).Round(time.Millisecond))
	return nil
}

// parseStream covers a URL input, an S3 output, or both (D45).
func parseStream(ctx context.Context, cfg config.Config, in, out string, days int, fromURL bool, opts parse.Options) (parse.Stats, error) {
	var r io.Reader
	if fromURL {
		if err := cfg.RequireContactEmail(); err != nil {
			return parse.Stats{}, err
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, maxStreamTime)
		defer cancel()
		s, err := sample.OpenURL(ctx, sources.New(cfg.ContactEmail), in, days)
		if err != nil {
			return parse.Stats{}, err
		}
		defer s.Close()
		slog.Info("streaming monthly file", "month", s.Month, "days", days)
		r = s
	} else {
		f, err := os.Open(in)
		if err != nil {
			return parse.Stats{}, err
		}
		defer f.Close()
		r = f
		if strings.HasSuffix(in, ".zst") {
			dec, err := zstd.NewReader(f)
			if err != nil {
				return parse.Stats{}, fmt.Errorf("open zstd stream: %w", err)
			}
			defer dec.Close()
			r = dec
		}
	}
	if !strings.HasPrefix(out, "s3://") {
		return parse.ReaderToDir(ctx, r, out, opts)
	}
	store, err := s3sink.New(ctx, out, s3sink.Options{})
	if err != nil {
		return parse.Stats{}, err
	}
	return parse.ToStore(ctx, r, store, opts)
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

// runLabel labels the losses in a parser output directory with Stockfish
// (D59, D60). It prints counts and durations only, never game IDs.
func runLabel(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("label", flag.ContinueOnError)
	in := fs.String("in", "", "the parser's Parquet output directory")
	out := fs.String("out", "", "output directory for label Parquet files")
	workers := fs.Int("workers", 0, "engine processes; 0 means GOMAXPROCS")
	limit := fs.Int("limit", 0, "label only the n most recent losses by utc_start; 0 means all")
	site := fs.String("site", "", "personal input: label only the configured account's own losses (chesscom or lichess)")
	if err := fs.Parse(args); err != nil || *in == "" || *out == "" || *workers < 0 || *limit < 0 || fs.NArg() > 0 {
		return errUsage
	}
	cfg, err := config.Load(".env")
	if err != nil {
		return err
	}
	if err := cfg.RequireStockfishPath(); err != nil {
		return err
	}
	opts := labels.Options{EnginePath: cfg.StockfishPath, Workers: *workers, Limit: *limit}
	if *site != "" {
		users := map[string]string{history.SiteChessCom: cfg.ChessComUser, history.SiteLichess: cfg.LichessUser}
		user, ok := users[*site]
		if !ok {
			return errUsage
		}
		if user == "" {
			return fmt.Errorf("the account for -site %s is unset; set ZZ_CHESSCOM_USER or ZZ_LICHESS_USER in .env", *site)
		}
		if err := cfg.RequirePlayerSalt(); err != nil {
			return err
		}
		opts.PlayerKey = features.PlayerKey(cfg.PlayerSalt, user) // D17: the name never leaves this process
	}
	st, err := labels.Dir(ctx, *in, *out, opts)
	if err != nil {
		return fmt.Errorf("label: %w (labelled=%d)", err, st.Labelled)
	}
	fmt.Printf("rows_read=%d\nplayer_only=%v\nlosses_read=%d\nlosses_selected=%d\nlabelled=%d\n", st.RowsRead, st.PlayerOnly, st.LossesRead, st.LossesSelected, st.Labelled)
	for _, r := range []labels.SkipReason{labels.SkipRulesInfraction, labels.SkipUnterminated, labels.SkipNoMoves, labels.SkipIllegalMoves} {
		fmt.Printf("skipped_%s=%d\n", r, st.Skipped[r])
	}
	fmt.Printf("blunders=%d\nhumiliations=%d\npositions_evaluated=%d\nworkers=%d\nengine=%s\ndepth=%d\n",
		st.Blunders, st.Humiliations, st.Positions, st.Workers, st.Engine, st.Depth)
	fmt.Printf("mean_s_per_labelled_loss=%.3f\np95_s_per_labelled_loss=%.3f\nwall_time=%s\n",
		st.MeanSeconds, st.P95Seconds, (time.Duration(st.WallSeconds * float64(time.Second))).Round(time.Millisecond))
	return nil
}
