package history

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/ryanphan07/zugzwang/internal/features"
	"github.com/ryanphan07/zugzwang/internal/parse"
	"github.com/ryanphan07/zugzwang/internal/pgn"
)

var isoDate = regexp.MustCompile(`^\d{4}\.\d{2}\.\d{2}$`)

// archiveURL is the form of each entry in Chess.com's archive list.
var archiveURL = regexp.MustCompile(`^https://api\.chess\.com/pub/player/([^/]+)/games/(\d{4})/(\d{2})$`)

// gameURL is the "url" of a live game in the archive: the numeric ID ends it.
var gameURL = regexp.MustCompile(`^https://www\.chess\.com/game/live/\d{1,20}$`)

// chessComGame holds the archive fields this reader uses (Chess.com's published-data API).
type chessComGame struct {
	URL       string `json:"url"` // the game's numeric ID source: the PGN's Link header is now a UUID
	PGN       string `json:"pgn"`
	TimeClass string `json:"time_class"`
	Rules     string `json:"rules"`
	Rated     bool   `json:"rated"`
	EndTime   int64  `json:"end_time"`
}

// runChessCom lists the account's monthly archives, downloads the current month
// and any month not yet on disk to dir/raw/YYYY-MM.json, and parses every
// listed month in order. With opts.Since, months before its UTC month are left
// out of both.
func runChessCom(ctx context.Context, client Getter, opts Options, dir string) (Result, error) {
	base := opts.BaseURL
	if base == "" {
		base = ChessComBaseURL
	}
	user := strings.ToLower(opts.AllowedUser) // Chess.com's URLs use the lowercase name
	var res Result

	months, err := listArchives(ctx, client, fmt.Sprintf("%s/pub/player/%s/games/archives", base, user), opts.AllowedUser)
	res.Requests++
	if err != nil {
		return res, err
	}
	res.Archives = len(months)
	if !opts.Since.IsZero() {
		first, _ := slices.BinarySearch(months, opts.Since.UTC().Format("2006-01")) // months are sorted
		months = months[first:]
	}
	current := opts.Now().UTC().Format("2006-01")
	rawDir := filepath.Join(dir, "raw")
	for _, m := range months {
		path := filepath.Join(rawDir, m+".json")
		if _, err := os.Stat(path); err == nil && m < current {
			continue // a finished month does not change
		}
		u := fmt.Sprintf("%s/pub/player/%s/games/%s/%s", base, user, m[:4], m[5:])
		res.Requests++
		resp, err := client.Get(ctx, u)
		if err != nil {
			return res, fmt.Errorf("chess.com archive %s: %w", m, err)
		}
		err = writeFile(path, resp.Body)
		resp.Body.Close()
		if err != nil {
			return res, fmt.Errorf("save chess.com archive %s: %w", m, err)
		}
		res.ArchivesFetched++
	}

	stream, pre, err := chessComStream(rawDir, months)
	if err != nil {
		return res, err
	}
	res.Stats, res.OutDir, err = toParquet(ctx, stream, dir, parse.Options{Salt: opts.Salt, Normalize: NormalizeChessCom})
	merge(&res.Stats, pre)
	return res, err
}

// listArchives returns the archive months as YYYY-MM, sorted. Every entry must
// name the configured account, so a changed response cannot make the reader
// fetch another player's games.
func listArchives(ctx context.Context, client Getter, u, allowed string) ([]string, error) {
	resp, err := client.Get(ctx, u)
	if err != nil {
		return nil, fmt.Errorf("chess.com archive list: %w", err)
	}
	defer resp.Body.Close()
	var body struct {
		Archives []string `json:"archives"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return nil, fmt.Errorf("chess.com archive list: %w", err)
	}
	months := make([]string, 0, len(body.Archives))
	for _, a := range body.Archives {
		m := archiveURL.FindStringSubmatch(a)
		if m == nil {
			return nil, errors.New("chess.com archive list: an entry is not a monthly archive URL")
		}
		if err := checkUser(m[1], allowed); err != nil {
			return nil, fmt.Errorf("chess.com archive list: %w", err)
		}
		months = append(months, m[2]+"-"+m[3])
	}
	sort.Strings(months)
	return months, nil
}

// prefilter counts games skipped before parsing, which the parser never sees.
type prefilter struct {
	read    int
	errors  int // archive entries with no PGN
	dropped map[features.DropReason]int
	byDate  map[string]int
}

// chessComStream concatenates the kept games' PGN in month and archive order,
// so the same archives always give the same stream. Variants, daily games
// (Chess.com's daily clock is days per move, not a game clock: D21's no_clock)
// and unrated games are skipped and counted.
func chessComStream(rawDir string, months []string) (io.Reader, prefilter, error) {
	pre := prefilter{dropped: map[features.DropReason]int{}, byDate: map[string]int{}}
	var buf bytes.Buffer
	for _, m := range months {
		data, err := os.ReadFile(filepath.Join(rawDir, m+".json"))
		if err != nil {
			return nil, pre, err
		}
		var archive struct {
			Games []chessComGame `json:"games"`
		}
		if err := json.Unmarshal(data, &archive); err != nil {
			return nil, pre, fmt.Errorf("chess.com archive %s: %w", m, err)
		}
		for _, g := range archive.Games {
			var reason features.DropReason
			switch {
			case g.Rules != "chess":
				reason = features.DropVariant
			case g.TimeClass == "daily":
				reason = features.DropNoClock
			case !g.Rated:
				reason = DropUnrated
			}
			if reason == "" && strings.TrimSpace(g.PGN) != "" {
				buf.WriteString(withLink(strings.TrimSpace(g.PGN), g.URL))
				buf.WriteString("\n\n")
				continue
			}
			pre.read++
			pre.byDate[gameDate(g.PGN)]++
			if reason == "" {
				pre.errors++
			} else {
				pre.dropped[reason]++
			}
		}
	}
	return &buf, pre, nil
}

func gameDate(pgnText string) string {
	d := pgn.Header([]byte(pgnText), "UTCDate")
	if !isoDate.MatchString(d) {
		return ""
	}
	return d
}

func merge(st *parse.Stats, pre prefilter) {
	if st.Dropped == nil {
		st.Dropped = map[features.DropReason]int{}
	}
	if st.GamesByDate == nil {
		st.GamesByDate = map[string]int{}
	}
	st.GamesRead += pre.read
	st.ParseErrors += pre.errors
	for r, n := range pre.dropped {
		st.Dropped[r] += n
	}
	for d, n := range pre.byDate {
		st.GamesByDate[d] += n
	}
}

// withLink sets the PGN's Link header to the archive entry's url. Chess.com's
// PGN Link was once the same URL, ending in the numeric game ID (the ID in D20
// and D34), but is now a UUID, while the JSON "url" still ends in the number.
// Any other url leaves the PGN as it is.
func withLink(pgnText, url string) string {
	if !gameURL.MatchString(url) {
		return pgnText
	}
	var b strings.Builder
	b.WriteString(`[Link "` + url + "\"]\n")
	for _, line := range strings.Split(pgnText, "\n") {
		if !strings.HasPrefix(line, `[Link "`) {
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
	return strings.TrimRight(b.String(), "\n")
}
