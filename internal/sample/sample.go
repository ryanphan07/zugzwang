// Package sample downloads the first days of a Lichess monthly database file,
// stopping the transfer as soon as a game falls past them.
package sample

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/ryanphan07/zugzwang/internal/pgn"
)

// BaseURL is where Lichess publishes the standard rated monthly files.
const BaseURL = "https://database.lichess.org/standard"

// HoldoutMonth is the pre-registered holdout month (D23). Nothing samples it
// before the Z2 holdout run, so no one sees its games before the plan is tested.
const HoldoutMonth = "2026-11"

// maxUndated stops a run that cannot find dates, which would otherwise
// download the whole month.
const maxUndated = 1000

// Getter is the part of sources.Client this package needs.
type Getter interface {
	Get(ctx context.Context, url string) (*http.Response, error)
}

// Options selects the slice to download.
type Options struct {
	Month   string // YYYY-MM
	Days    int    // keep games with a UTCDate in the first Days days
	DataDir string
	BaseURL string // empty means BaseURL
	// AllowHoldout permits HoldoutMonth; only the Z2 holdout run sets it.
	AllowHoldout bool
}

// Result describes a finished download.
type Result struct {
	Path          string
	BytesStreamed int64 // compressed bytes read from the response
	FileBytes     int64 // Content-Length of the monthly file; -1 if not sent
	Games         int
}

// Run writes DataDir/raw/<month>-d<days>.pgn.zst. The file appears only if the
// stream reached the first game past the cutoff.
func Run(ctx context.Context, client Getter, opts Options) (Result, error) {
	first, err := time.Parse("2006-01", opts.Month)
	if err != nil {
		return Result{}, errors.New("month must be YYYY-MM")
	}
	if opts.Month == HoldoutMonth && !opts.AllowHoldout {
		return Result{}, fmt.Errorf("%s is the holdout month (D23); only the Z2 holdout run may sample it, with -allow-holdout", HoldoutMonth)
	}
	// The last day is excluded so that a run can never fetch a whole month.
	limit := first.AddDate(0, 1, -1).Day() - 1
	if opts.Days < 1 || opts.Days > limit {
		return Result{}, fmt.Errorf("days must be between 1 and %d for %s", limit, opts.Month)
	}
	cutoff := first.AddDate(0, 0, opts.Days)
	base := opts.BaseURL
	if base == "" {
		base = BaseURL
	}

	dir := filepath.Join(opts.DataDir, "raw")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Result{}, fmt.Errorf("create data directory: %w", err)
	}

	resp, err := client.Get(ctx, fmt.Sprintf("%s/lichess_db_standard_rated_%s.pgn.zst", base, opts.Month))
	if err != nil {
		return Result{}, err
	}
	// Closing an unfinished body drops the connection, which ends the download.
	defer resp.Body.Close()

	body := &countingReader{r: resp.Body}
	// Concurrency 1 decodes on demand, with no read-ahead goroutines.
	dec, err := zstd.NewReader(body, zstd.WithDecoderConcurrency(1))
	if err != nil {
		return Result{}, fmt.Errorf("open zstd stream: %w", err)
	}
	defer dec.Close()

	temp, err := os.CreateTemp(dir, ".sample-*.tmp")
	if err != nil {
		return Result{}, fmt.Errorf("create sample file: %w", err)
	}
	defer os.Remove(temp.Name()) // fails harmlessly after the rename
	defer temp.Close()
	enc, err := zstd.NewWriter(temp)
	if err != nil {
		return Result{}, fmt.Errorf("compress sample: %w", err)
	}
	defer enc.Close()

	games, err := copyUntil(ctx, enc, pgn.NewSplitter(dec), cutoff)
	res := Result{BytesStreamed: body.n, FileBytes: resp.ContentLength, Games: games}
	if err != nil {
		return res, err
	}
	if err := errors.Join(enc.Close(), temp.Close()); err != nil {
		return res, fmt.Errorf("finish sample file: %w", err)
	}
	res.Path = filepath.Join(dir, fmt.Sprintf("%s-d%d.pgn.zst", opts.Month, opts.Days))
	if err := os.Rename(temp.Name(), res.Path); err != nil {
		return res, fmt.Errorf("publish sample file: %w", err)
	}
	return res, nil
}

// copyUntil writes games to w until one is dated on or after cutoff.
func copyUntil(ctx context.Context, w io.Writer, split *pgn.Splitter, cutoff time.Time) (int, error) {
	c := cutter{split: split, cutoff: cutoff}
	for {
		if err := ctx.Err(); err != nil {
			return c.games, err
		}
		raw, err := c.next()
		if errors.Is(err, io.EOF) {
			return c.games, nil
		}
		if err != nil {
			return c.games, err
		}
		if _, err := w.Write(raw); err != nil {
			return c.games, fmt.Errorf("write sample: %w", err)
		}
	}
}

// cutter yields games until the first one dated on or after cutoff, then io.EOF.
// A stream that ends before the cutoff is an error: the file was cut short.
type cutter struct {
	split   *pgn.Splitter
	cutoff  time.Time
	games   int
	undated int
}

func (c *cutter) next() ([]byte, error) {
	raw, err := c.split.Next()
	if errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("stream ended after %d games, before the day cutoff", c.games)
	}
	if err != nil {
		return nil, fmt.Errorf("read monthly file: %w", err)
	}
	date, err := time.Parse("2006.01.02", pgn.Header(raw, "UTCDate"))
	switch {
	case err != nil:
		// Kept, so the parser counts it.
		if c.undated++; c.undated > maxUndated {
			return nil, fmt.Errorf("more than %d games without a readable UTCDate", maxUndated)
		}
	case !date.Before(c.cutoff):
		if c.games == 0 {
			return nil, errors.New("the first game is already past the day cutoff")
		}
		return nil, io.EOF
	}
	c.games++
	return raw, nil
}

// monthFile matches the name of a Lichess standard rated monthly file.
var monthFile = regexp.MustCompile(`^lichess_db_standard_rated_(\d{4}-\d{2})\.pgn\.zst$`)

// MonthFromURL returns the YYYY-MM of a monthly file URL. Any other URL is
// refused, because the holdout guard needs to know the month.
func MonthFromURL(rawURL string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.RawQuery != "" {
		return "", errors.New("input URL must be a Lichess monthly file, .../lichess_db_standard_rated_YYYY-MM.pgn.zst")
	}
	m := monthFile.FindStringSubmatch(filepath.Base(u.Path))
	if m == nil {
		return "", errors.New("input URL must be a Lichess monthly file, .../lichess_db_standard_rated_YYYY-MM.pgn.zst")
	}
	if _, err := time.Parse("2006-01", m[1]); err != nil {
		return "", errors.New("input URL names an invalid month")
	}
	return m[1], nil
}

// Stream is a monthly file's decompressed PGN read straight from the
// response, never written to disk (D45). Close it to end the transfer.
type Stream struct {
	Month string
	body  io.ReadCloser
	count *countingReader
	dec   *zstd.Decoder
	cut   *cutter // nil reads the whole month
	buf   []byte
	err   error
}

// OpenURL starts streaming a monthly file. days 0 means the whole month;
// otherwise games stop at the first one past the first days days, with the
// same limits as Run. The holdout month is refused unless holdout is true,
// which only the run-holdout workflow's parse asks for (D23, D76).
func OpenURL(ctx context.Context, client Getter, rawURL string, days int, holdout bool) (*Stream, error) {
	month, err := MonthFromURL(rawURL)
	if err != nil {
		return nil, err
	}
	if month == HoldoutMonth && !holdout {
		return nil, fmt.Errorf("%s is the holdout month (D23); streaming it is refused", HoldoutMonth)
	}
	first, _ := time.Parse("2006-01", month)
	limit := first.AddDate(0, 1, -1).Day() - 1
	if days < 0 || days > limit {
		return nil, fmt.Errorf("days must be 0 (whole month) or between 1 and %d for %s", limit, month)
	}

	resp, err := client.Get(ctx, rawURL)
	if err != nil {
		return nil, err
	}
	count := &countingReader{r: resp.Body}
	// Concurrency 1 decodes on demand, with no read-ahead goroutines.
	dec, err := zstd.NewReader(count, zstd.WithDecoderConcurrency(1))
	if err != nil {
		resp.Body.Close()
		return nil, fmt.Errorf("open zstd stream: %w", err)
	}
	s := &Stream{Month: month, body: resp.Body, count: count, dec: dec}
	if days > 0 {
		s.cut = &cutter{split: pgn.NewSplitter(dec), cutoff: first.AddDate(0, 0, days)}
	}
	return s, nil
}

// Read returns decompressed PGN.
func (s *Stream) Read(p []byte) (int, error) {
	if s.cut == nil {
		return s.dec.Read(p)
	}
	for len(s.buf) == 0 {
		if s.err != nil {
			return 0, s.err
		}
		s.buf, s.err = s.cut.next()
	}
	n := copy(p, s.buf)
	s.buf = s.buf[n:]
	return n, nil
}

// BytesStreamed is the compressed bytes read from the response so far.
func (s *Stream) BytesStreamed() int64 { return s.count.n }

// Close stops the decoder and drops the connection if the body is unfinished.
func (s *Stream) Close() error {
	s.dec.Close()
	return s.body.Close()
}

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}
