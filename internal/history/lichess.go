package history

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	"github.com/ryanphan07/zugzwang/internal/parse"
)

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
	res := Result{Requests: 1}
	resp, err := client.GetAccept(ctx, u, "application/x-chess-pgn")
	if err != nil {
		return res, fmt.Errorf("lichess export: %w", err)
	}
	raw := filepath.Join(dir, "raw.pgn")
	err = writeFile(raw, resp.Body)
	resp.Body.Close()
	if err != nil {
		return res, fmt.Errorf("save lichess export: %w", err)
	}

	f, err := os.Open(raw)
	if err != nil {
		return res, err
	}
	defer f.Close()
	res.Stats, res.OutDir, err = toParquet(ctx, f, dir, parse.Options{Salt: opts.Salt})
	return res, err
}
