// Package history reads a signed-in player's own games from Chess.com and
// Lichess into the parser's Parquet schema (D33, D34). Only the configured
// username of each site is ever requested; raw files stay under
// DATA_DIR/personal and are never read back except to parse them.
package history

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/ryanphan07/zugzwang/internal/features"
	"github.com/ryanphan07/zugzwang/internal/parse"
)

// The two sites.
const (
	SiteChessCom = "chesscom"
	SiteLichess  = "lichess"
)

// Default API roots; tests point them at an httptest server.
const (
	ChessComBaseURL = "https://api.chess.com"
	LichessBaseURL  = "https://lichess.org"
)

// DropUnrated counts Chess.com unrated games, skipped before parsing so both
// sites hold rated games only (Lichess is asked for rated=true).
const DropUnrated features.DropReason = "unrated"

// Getter is the part of sources.Client this package needs.
type Getter interface {
	Get(ctx context.Context, url string) (*http.Response, error)
	GetAccept(ctx context.Context, url, accept string) (*http.Response, error)
}

// Options selects a site and where its files go.
type Options struct {
	Site string
	// User is the account to read. It must equal AllowedUser, the site's
	// configured account (ZZ_CHESSCOM_USER or ZZ_LICHESS_USER); anything else is refused.
	User        string
	AllowedUser string
	DataDir     string
	Salt        string
	BaseURL     string           // empty means the site's default
	Now         func() time.Time // empty means time.Now; decides Chess.com's current month
	// Sleep waits between Lichess export attempts; empty means a real, ctx-aware sleep.
	Sleep func(context.Context, time.Duration) error
	// Max, if positive, reads one slice of a Lichess history: at most Max
	// finished games, oldest first, from Since on. Zero reads everything.
	Max int
	// Since is where a slice starts (Lichess, with Max) or the first UTC month
	// read (Chess.com). Zero means the beginning.
	Since time.Time
}

// Result counts what a run did. It holds no names.
type Result struct {
	Requests        int // HTTP requests made
	Archives        int // Chess.com: monthly archives listed
	ArchivesFetched int // Chess.com: archives downloaded this run (the rest were on disk)
	Stats           parse.Stats
	FirstDate       string // earliest UTCDate of the games read, YYYY.MM.DD
	LastDate        string
	// LastStart is the latest UTCDate and UTCTime of the Lichess games parsed,
	// dropped ones included: where the next slice starts. Zero if none parsed.
	LastStart time.Time
	OutDir    string
}

// ErrRefusedUser means a request named an account other than the configured one.
var ErrRefusedUser = errors.New("refused: only the configured account of each site may be read (D10)")

var validUser = regexp.MustCompile(`^[A-Za-z0-9_-]{2,30}$`)

// checkUser allows only the configured account. The error never echoes a name.
func checkUser(user, allowed string) error {
	if !validUser.MatchString(allowed) {
		return errors.New("the site's account variable is unset or not a username")
	}
	if !strings.EqualFold(user, allowed) {
		return ErrRefusedUser
	}
	return nil
}

// Run reads one site's history and writes DATA_DIR/personal/<site>/parquet.
func Run(ctx context.Context, client Getter, opts Options) (Result, error) {
	if err := checkUser(opts.User, opts.AllowedUser); err != nil {
		return Result{}, err
	}
	if opts.Sleep == nil {
		opts.Sleep = sleepCtx
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	dir := filepath.Join(opts.DataDir, "personal", opts.Site)
	var res Result
	var err error
	switch opts.Site {
	case SiteChessCom:
		res, err = runChessCom(ctx, client, opts, dir)
	case SiteLichess:
		res, err = runLichess(ctx, client, opts, dir)
	default:
		return Result{}, fmt.Errorf("unknown site; use %s or %s", SiteChessCom, SiteLichess)
	}
	res.FirstDate, res.LastDate = dateRange(res.Stats.GamesByDate)
	return res, err
}

// toParquet parses a PGN stream into dir/parquet, replacing its part files (D20).
func toParquet(ctx context.Context, r io.Reader, dir string, opts parse.Options) (parse.Stats, string, error) {
	out := filepath.Join(dir, "parquet")
	opts.MaxErrorShare = parse.DefaultMaxErrorShare
	st, err := parse.ToDir(ctx, r, out, opts)
	return st, out, err
}

// writeFile replaces path through a temporary file, so a failed download never
// leaves a half-written file behind.
func writeFile(path string, r io.Reader) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".download-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name()) // fails harmlessly after the rename
	if _, err := io.Copy(temp, r); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}

func dateRange(byDate map[string]int) (first, last string) {
	var dates []string
	for d := range byDate {
		if d != "" {
			dates = append(dates, d)
		}
	}
	if len(dates) == 0 {
		return "", ""
	}
	sort.Strings(dates)
	return dates[0], dates[len(dates)-1]
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
