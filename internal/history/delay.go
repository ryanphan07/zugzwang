package history

// The Chess.com delay test of D11: how long a finished game takes to appear in
// the public API, measured on the configured account only (D78).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ryanphan07/zugzwang/internal/sources"
)

// Fixed before the first run. "Most games within 2 minutes" (D11) is more than
// half of the games declared beforehand, and at least MinDelayGames are needed.
const (
	MinDelayGames    = 5
	MinDelayInterval = 10 * time.Second
	liveLimit        = 2 * time.Minute
)

const (
	VerdictLive  = "live"
	VerdictAfter = "after the session"
)

const (
	maxPollFailures = 5
	maxArchiveBytes = 64 << 20
	// pollTimeout stops a stalled response. It leaves room for the client's 429 waits.
	pollTimeout = 5 * time.Minute
)

// ConditionalGetter is the part of sources.Client the delay test needs.
type ConditionalGetter interface {
	GetIfChanged(ctx context.Context, url, etag string) (*http.Response, error)
}

// DelayOptions are one run's settings.
type DelayOptions struct {
	User        string
	AllowedUser string // ZZ_CHESSCOM_USER; any other User is refused
	BaseURL     string // empty means Chess.com
	Games       int    // how many games the owner says they will play
	Interval    time.Duration
	Wait        time.Duration    // the longest the run lasts
	Now         func() time.Time // empty means time.Now
	Sleep       func(context.Context, time.Duration) error
	Out         io.Writer    // progress lines; empty discards them
	Log         *slog.Logger // failed polls; empty means slog.Default
}

// GameDelay is one finished game. It holds no URL, ID, name or result.
type GameDelay struct {
	EndTime int64 `json:"end_time"`
	// Upper is when the first poll that showed the game was answered, minus
	// EndTime. Lower is when the poll before it was sent, minus EndTime, never
	// below 0. The true delay lies between them.
	Upper float64 `json:"upper_seconds"`
	Lower float64 `json:"lower_seconds"`
}

// DelayRun is what a run saw, and what is saved to disk.
type DelayRun struct {
	Start    time.Time   `json:"start"`
	Declared int         `json:"declared_games"`
	Interval float64     `json:"interval_seconds"`
	Wait     float64     `json:"wait_seconds"`
	Complete bool        `json:"complete"`      // false: stopped early, so there is no verdict
	Earlier  int         `json:"earlier_games"` // appeared during the run but ended before it
	Games    []GameDelay `json:"games"`
}

// delayGame is all that is decoded from the archive, so opponents' names are
// never read into the program's values. URL only tells games apart, in memory.
type delayGame struct {
	URL       string `json:"url"`
	TimeClass string `json:"time_class"`
	EndTime   int64  `json:"end_time"`
}

// Delay polls the current month's archive until every declared game has appeared
// or opts.Wait has passed. The first answered poll is the baseline. On an error
// the returned run holds what was seen until then.
func Delay(ctx context.Context, client ConditionalGetter, opts DelayOptions) (DelayRun, error) {
	if err := checkUser(opts.User, opts.AllowedUser); err != nil {
		return DelayRun{}, err
	}
	if opts.Games < MinDelayGames {
		return DelayRun{}, fmt.Errorf("the delay test needs at least %d games", MinDelayGames)
	}
	if opts.Interval < MinDelayInterval || opts.Wait <= 0 {
		return DelayRun{}, fmt.Errorf("the interval must be at least %s and the wait above 0", MinDelayInterval)
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Sleep == nil {
		opts.Sleep = sleepCtx
	}
	if opts.Out == nil {
		opts.Out = io.Discard
	}
	if opts.Log == nil {
		opts.Log = slog.Default()
	}
	if opts.BaseURL == "" {
		opts.BaseURL = ChessComBaseURL
	}
	start := opts.Now().UTC()
	deadline := start.Add(opts.Wait)
	if deadline.Month() != start.Month() || deadline.Year() != start.Year() {
		return DelayRun{}, errors.New("this run could cross the end of the UTC month; shorten -wait or start in the new month")
	}
	archive := fmt.Sprintf("%s/pub/player/%s/games/%s", opts.BaseURL, strings.ToLower(opts.AllowedUser), start.Format("2006/01"))

	run := DelayRun{Start: start, Declared: opts.Games, Interval: opts.Interval.Seconds(), Wait: opts.Wait.Seconds(), Games: []GameDelay{}}
	known := map[string]bool{}
	var etag string
	var previous time.Time // when the last answered poll was sent; zero before the baseline
	failures := 0
	for {
		sent := opts.Now()
		games, next, err := pollArchive(ctx, client, archive, etag)
		answered := opts.Now()
		switch {
		case ctx.Err() != nil:
			return run, ctx.Err()
		case err != nil:
			var status *sources.StatusError
			if errors.Is(err, sources.ErrRateLimited) || (errors.As(err, &status) && status.Code < 500) {
				return run, fmt.Errorf("poll: %s", describe(err))
			}
			failures++
			opts.Log.Warn("poll failed", "reason", describe(err), "in_a_row", failures)
			if failures == maxPollFailures {
				return run, fmt.Errorf("%d polls in a row failed, the last with: %s", failures, describe(err))
			}
		default:
			failures = 0
			etag = next
			slices.SortStableFunc(games, func(a, b delayGame) int { return int(a.EndTime - b.EndTime) })
			for _, g := range games {
				if g.TimeClass == "daily" || known[g.URL] {
					continue
				}
				known[g.URL] = true
				switch {
				case previous.IsZero(): // the baseline is never counted
				case g.EndTime < start.Unix():
					run.Earlier++
				case len(run.Games) < run.Declared:
					end := time.Unix(g.EndTime, 0)
					d := GameDelay{EndTime: g.EndTime, Upper: answered.Sub(end).Seconds(), Lower: max(0, previous.Sub(end).Seconds())}
					run.Games = append(run.Games, d)
					fmt.Fprintf(opts.Out, "game %d of %d seen: delay between %.1f s and %.1f s\n", len(run.Games), run.Declared, d.Lower, d.Upper)
				}
			}
			if previous.IsZero() {
				fmt.Fprintln(opts.Out, "ready, start playing")
			}
			previous = sent
		}
		left := deadline.Sub(opts.Now())
		if len(run.Games) == run.Declared || left <= 0 {
			break
		}
		if err := opts.Sleep(ctx, min(opts.Interval, left)); err != nil {
			return run, err
		}
	}
	if previous.IsZero() {
		return run, errors.New("no poll was answered, so nothing was measured")
	}
	run.Complete = true
	return run, nil
}

// pollArchive makes one request. A 304 and a 404 (no games this month yet) are
// answers with no games, not errors.
func pollArchive(ctx context.Context, client ConditionalGetter, u, etag string) ([]delayGame, string, error) {
	ctx, cancel := context.WithTimeout(ctx, pollTimeout)
	defer cancel()
	resp, err := client.GetIfChanged(ctx, u, etag)
	var status *sources.StatusError
	switch {
	case errors.Is(err, sources.ErrNotModified):
		return nil, etag, nil
	case errors.As(err, &status) && status.Code == http.StatusNotFound:
		return nil, "", nil
	case err != nil:
		return nil, etag, err
	}
	defer resp.Body.Close()
	var body struct {
		Games []delayGame `json:"games"`
	}
	// The old ETag is kept on a bad body, so the next poll downloads it again.
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxArchiveBytes)).Decode(&body); err != nil {
		return nil, etag, errBadBody
	}
	return body.Games, resp.Header.Get("ETag"), nil
}

var errBadBody = errors.New("unreadable or oversized response")

// describe words an error without its URL, which holds the account name. It
// builds the text itself and never passes a transport error's text through.
func describe(err error) string {
	var status *sources.StatusError
	var transport *url.Error
	switch {
	case errors.As(err, &status):
		return fmt.Sprintf("status %d", status.Code)
	case errors.Is(err, sources.ErrRateLimited):
		return sources.ErrRateLimited.Error()
	case errors.Is(err, errBadBody):
		return errBadBody.Error()
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &transport) && transport.Timeout():
		return "timed out"
	}
	return "network error"
}

// DelaySummary applies D11's rule to a run. Median and Largest are upper bounds
// of the games seen, and 0 when none were.
type DelaySummary struct {
	Declared, Seen, Within, NotSeen int
	Median, Largest                 float64 // seconds
	Verdict                         string
}

// SummarizeDelay counts a declared game that was never seen as slower than 2 minutes.
func SummarizeDelay(declared int, games []GameDelay) DelaySummary {
	s := DelaySummary{Declared: declared, Seen: len(games), NotSeen: max(0, declared-len(games)), Verdict: VerdictAfter}
	upper := make([]float64, len(games))
	for i, g := range games {
		upper[i] = g.Upper
		if g.Upper <= liveLimit.Seconds() {
			s.Within++
		}
	}
	if n := len(upper); n > 0 {
		slices.Sort(upper)
		s.Median = (upper[(n-1)/2] + upper[n/2]) / 2
		s.Largest = upper[n-1]
	}
	if 2*s.Within > declared {
		s.Verdict = VerdictLive
	}
	return s
}

// WriteDelaySummary prints the result. A run that stopped early gets no verdict.
func WriteDelaySummary(w io.Writer, run DelayRun) {
	s := SummarizeDelay(run.Declared, run.Games)
	fmt.Fprintf(w, "declared=%d\nseen=%d\nwithin_2_minutes=%d\nnot_seen=%d\nearlier_games_not_judged=%d\n",
		s.Declared, s.Seen, s.Within, s.NotSeen, run.Earlier)
	if s.Seen > 0 {
		fmt.Fprintf(w, "median_delay_s=%.1f\nlargest_delay_s=%.1f\n", s.Median, s.Largest)
	}
	if !run.Complete {
		fmt.Fprintln(w, "no verdict: the run stopped early")
		return
	}
	fmt.Fprintf(w, "verdict=%s\n", s.Verdict)
}

// SaveDelay writes the run to DATA_DIR/personal/chesscom/delay-<UTC start>.json.
func SaveDelay(dataDir string, run DelayRun) (string, error) {
	data, err := json.MarshalIndent(run, "", "  ")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dataDir, "personal", SiteChessCom, "delay-"+run.Start.Format("20060102T150405Z")+".json")
	return path, writeFile(path, bytes.NewReader(append(data, '\n')))
}
