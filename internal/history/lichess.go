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
	"syscall"
	"time"

	"github.com/ryanphan07/zugzwang/internal/parse"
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

// runLichess streams the account's rated games, with clocks and openings, in
// one request to dir/raw.pgn, then parses it. Lichess's export is the same PGN
// as the monthly files, so it goes through the parser unchanged. A rerun
// refetches everything and replaces the output.
func runLichess(ctx context.Context, client Getter, opts Options, dir string) (Result, error) {
	base := opts.BaseURL
	if base == "" {
		base = LichessBaseURL
	}
	u := fmt.Sprintf("%s/api/games/user/%s?clocks=true&opening=true&rated=true", base, url.PathEscape(opts.AllowedUser))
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
	res.Stats, res.OutDir, err = toParquet(ctx, f, dir, parse.Options{Salt: opts.Salt})
	return res, err
}
