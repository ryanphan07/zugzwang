package history

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/ryanphan07/zugzwang/internal/features"
	"github.com/ryanphan07/zugzwang/internal/parse"
	"github.com/ryanphan07/zugzwang/internal/pgn"
	"github.com/ryanphan07/zugzwang/internal/sources"
)

// exportBackoff is the wait before each retry of the export: 3 attempts in all.
var exportBackoff = []time.Duration{5 * time.Second, 15 * time.Second}

// transient reports a failure worth another attempt: a 5xx, a reset or closed
// connection or HTTP/2 stream, or a body cut short. A 4xx, a 429 (the client
// has already waited 60 s and given up, D2) and a cancelled context are not.
func transient(err error) bool {
	var se *sources.StatusError
	switch {
	case errors.Is(err, sources.ErrRateLimited), errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return false
	case errors.As(err, &se):
		return se.Code >= 500
	case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF), errors.Is(err, syscall.ECONNRESET), errors.Is(err, syscall.EPIPE):
		return true
	}
	m := err.Error() // net/http's bundled HTTP/2 errors are not exported types
	return strings.Contains(m, "stream error") || strings.Contains(m, "connection reset") ||
		strings.Contains(m, "GOAWAY") || strings.Contains(m, "server closed idle connection")
}

// lichessQuery asks for what the parser needs from either export.
const lichessQuery = "clocks=true&opening=true"

// LichessGameURL exports one game.
func LichessGameURL(base, id string) string {
	return fmt.Sprintf("%s/game/export/%s?%s", base, url.PathEscape(id), lichessQuery)
}

// LichessSinceURL exports a user's finished rated games created at or after
// since, oldest first, never one still in progress (D10). Oldest first, so that a
// part of the export can be kept and the rest asked for from where it ends.
func LichessSinceURL(base, user string, since time.Time) string {
	return fmt.Sprintf("%s&ongoing=false&sort=dateAsc&since=%d", lichessUserURL(base, user), since.UnixMilli())
}

func lichessUserURL(base, user string) string {
	return fmt.Sprintf("%s/api/games/user/%s?%s&rated=true", base, url.PathEscape(user), lichessQuery)
}

// LichessRows parses Lichess PGN into both players' rows of each game, by the
// rules of a history import, but in memory: the opponent's name reaches no file.
func LichessRows(ctx context.Context, r io.Reader, salt string) ([]features.Row, parse.Stats, error) {
	var rows rowList
	st, err := parse.Run(ctx, r, &rows, parse.Options{Salt: salt, Workers: 1})
	return rows, st, err
}

type rowList []features.Row

func (l *rowList) Write(rows []features.Row) error {
	*l = append(*l, rows...)
	return nil
}

// sliceAllowErrors is D27's 1% of the importer's 300-game slice. The share alone
// would let one unreadable game fail a small slice, and with it every later
// import.
const sliceAllowErrors = 3

// lichessSliceURL exports at most max finished rated games, oldest first, from
// since on.
func lichessSliceURL(base, user string, since time.Time, max int) string {
	u := fmt.Sprintf("%s&ongoing=false&sort=dateAsc&max=%d", lichessUserURL(base, user), max)
	if !since.IsZero() {
		u += fmt.Sprintf("&since=%d", since.UnixMilli())
	}
	return u
}

// lastStart is a parse.Options.Normalize hook that changes nothing and keeps the
// latest start of the games that parse. A game whose headers cannot be read does
// not count: a next slice starting at it could hold nothing but it, and fail.
// The parser's workers call the hook at once.
type lastStart struct {
	salt string
	mu   sync.Mutex
	at   time.Time
}

func (l *lastStart) see(g *pgn.Game) error {
	if _, _, err := features.Rows(g, l.salt); err != nil {
		return nil // the parser counts it
	}
	at, err := time.Parse("2006.01.02 15:04:05", g.Headers["UTCDate"]+" "+g.Headers["UTCTime"])
	if err != nil {
		return nil // only a dropped game gets here without a readable start
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if at.After(l.at) {
		l.at = at
	}
	return nil
}

// runLichess streams the account's rated games, with clocks and openings, in
// one request to dir/raw.pgn, then parses it: all of them, or one slice when
// opts.Max is set. Lichess's export is the same PGN as the monthly files, so it
// goes through the parser unchanged. A rerun refetches and replaces the output.
func runLichess(ctx context.Context, client Getter, opts Options, dir string) (Result, error) {
	base := opts.BaseURL
	if base == "" {
		base = LichessBaseURL
	}
	u := lichessUserURL(base, opts.AllowedUser)
	last := &lastStart{salt: opts.Salt}
	parsing := parse.Options{Salt: opts.Salt, Normalize: last.see}
	if opts.Max > 0 {
		u = lichessSliceURL(base, opts.AllowedUser, opts.Since, opts.Max)
		parsing.AllowErrors = sliceAllowErrors
	}
	res := Result{}
	raw := filepath.Join(dir, "raw.pgn")
	for attempt := 0; ; attempt++ {
		res.Requests++
		resp, err := client.GetAccept(ctx, u, "application/x-chess-pgn")
		if err == nil {
			err = writeFile(raw, resp.Body) // a failed attempt leaves no partial file (writeFile renames only on success)
			resp.Body.Close()
			if err == nil {
				break
			}
			err = fmt.Errorf("save lichess export: %w", err)
		} else {
			err = fmt.Errorf("lichess export: %w", err)
		}
		if attempt >= len(exportBackoff) || !transient(err) || ctx.Err() != nil {
			return res, err
		}
		if serr := opts.Sleep(ctx, exportBackoff[attempt]); serr != nil {
			return res, serr
		}
	}

	f, err := os.Open(raw)
	if err != nil {
		return res, err
	}
	defer f.Close()
	res.Stats, res.OutDir, err = toParquet(ctx, f, dir, parsing)
	res.LastStart = last.at // every worker has exited
	return res, err
}
