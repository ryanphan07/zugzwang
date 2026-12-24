// Package playcheck watches a running site and tracker while their owner plays,
// and says after each game whether it went all the way through. It only reads:
// the database, the topic and the two logs. Its lines hold counts and times,
// never a name, a game ID or an opponent.
package playcheck

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/ryanphan07/zugzwang/internal/coach"
	"github.com/ryanphan07/zugzwang/internal/history"
	"github.com/ryanphan07/zugzwang/internal/store"
	"github.com/ryanphan07/zugzwang/internal/stream"
)

// ErrFailed is Run's error after a check has failed and been described on Out.
var ErrFailed = errors.New("play-check failed")

// Options configures Run. A zero number or duration means its default.
type Options struct {
	Store     *store.Store
	Brokers   []string
	Topic     string
	PlayerKey func(userID, site string) (string, bool)
	// ServeLog and TrackerLog return all that the process has written so far.
	ServeLog, TrackerLog     func() []byte
	ServeAlive, TrackerAlive func() bool
	Out                      io.Writer
	SiteURL                  string
	Names                    []string  // masked in printed log lines, besides the signed-in player
	Since                    time.Time // games that started earlier are not this run's

	Games      int           // how many must pass; 3
	SetupLimit time.Duration // for each step before the first game
	GameLimit  time.Duration // for the next finished game to show up
	ScoreLimit time.Duration // for a sent game to be scored
	Poll       time.Duration
}

var (
	// The first form of each is the program's own log, the second slog's text handler.
	connectedLine   = regexp.MustCompile(`(INFO |msg=)"?following"? player=`)
	interruptedLine = regexp.MustCompile(`follow interrupted`)
	importLine      = regexp.MustCompile(`(?:INFO |ERROR |msg=)"?import (finished|failed)"? site=lichess .*?duration=(\S+)`)
)

type watcher struct {
	o    Options
	user string
	sent map[string]int       // user + game ID to the times the player's own row was sent
	seen map[string]time.Time // the same key to when it was first seen on the topic

	signedInNow                  bool // nobody was signed in at the first look
	imported, connected, askedTo bool
	done                         map[string]bool
	unsent                       map[string]time.Time // rows not yet found on the topic
	step                         time.Time            // the last progress; the limits count from it
}

// Run watches until Games games have passed (nil), a check fails (ErrFailed) or
// ctx ends (ctx's error).
func Run(ctx context.Context, o Options) error {
	if o.Games <= 0 {
		o.Games = 3
	}
	for d, def := range map[*time.Duration]time.Duration{
		&o.SetupLimit: 30 * time.Minute, &o.GameLimit: 25 * time.Minute,
		&o.ScoreLimit: time.Minute, &o.Poll: 2 * time.Second,
	} {
		if *d <= 0 {
			*d = def
		}
	}
	cl, err := kgo.NewClient(kgo.SeedBrokers(o.Brokers...), kgo.ConsumeTopics(o.Topic),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()))
	if err != nil {
		return fmt.Errorf("kafka client: %w", err)
	}
	defer cl.Close()
	w := &watcher{o: o, sent: map[string]int{}, seen: map[string]time.Time{}, done: map[string]bool{}, unsent: map[string]time.Time{}, step: time.Now()}
	for {
		w.read(ctx, cl)
		if ctx.Err() == nil {
			var passed bool
			passed, err = w.look(ctx)
			if passed {
				w.say("PASS: %d games went through", o.Games)
				return nil
			}
		}
		if ctx.Err() != nil {
			w.say("stopped before %d games went through (%d did)", o.Games, len(w.done))
			return ctx.Err()
		}
		if err != nil {
			return err
		}
		select {
		case <-ctx.Done():
		case <-time.After(o.Poll):
		}
	}
}

func (w *watcher) say(format string, args ...any) {
	fmt.Fprintf(w.o.Out, "%s  %s\n", time.Now().Format("15:04:05"), fmt.Sprintf(format, args...))
}

// fail describes a failed check, what to do and the end of the log that matters.
func (w *watcher) fail(check, todo, logName string, log []byte) error {
	w.say("FAIL: %s", check)
	w.say("what to do: %s", todo)
	w.say("last lines of the %s log:", logName)
	for _, line := range Tail(log, append([]string{w.user}, w.o.Names...)...) {
		fmt.Fprintln(w.o.Out, "    "+line)
	}
	return ErrFailed
}

func (w *watcher) serveFail(check, todo string) error {
	return w.fail(check, todo, "site", w.o.ServeLog())
}

func (w *watcher) trackerFail(check, todo string) error {
	return w.fail(check, todo, "tracker", w.o.TrackerLog())
}

// read takes what has arrived on the topic since the last look. A topic that
// does not exist yet or a broker that is away shows up as games not arriving.
func (w *watcher) read(ctx context.Context, cl *kgo.Client) {
	ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	cl.PollFetches(ctx).EachRecord(func(r *kgo.Record) {
		user, site, row, ok := stream.Sent(r)
		if !ok || site != history.SiteLichess || row.UTCStart.Before(w.o.Since) {
			return
		}
		if own, ok := w.o.PlayerKey(user, site); !ok || row.PlayerKey != own {
			return
		}
		k := user + "/" + row.GameID
		w.sent[k]++
		if w.sent[k] == 1 {
			w.seen[k] = time.Now()
		}
	})
}

const askAgain = "run make play-check again; if it fails the same way, keep the saved file and show it to a build session"

// look checks everything once. It reports true when enough games have passed.
func (w *watcher) look(ctx context.Context) (bool, error) {
	if !w.o.TrackerAlive() {
		return false, w.trackerFail("the tracker stopped", askAgain)
	}
	if !w.o.ServeAlive() {
		return false, w.serveFail("the site stopped", askAgain)
	}
	if w.user == "" {
		user, err := w.o.Store.LatestSignedIn(ctx)
		if err != nil {
			return false, w.serveFail("the database did not answer", "check that Docker is running, then "+askAgain)
		}
		if user == "" {
			if !w.signedInNow {
				w.signedInNow = true
				w.say("waiting for you to sign in at %s", w.o.SiteURL)
			}
			if time.Since(w.step) > w.o.SetupLimit {
				return false, w.serveFail("nobody signed in in time", "open "+w.o.SiteURL+" and sign in with Lichess")
			}
			return false, nil
		}
		w.user, w.step = user, time.Now()
		w.say("signed in")
	}
	log := w.o.ServeLog()
	if err := w.history(ctx, log); err != nil {
		return false, err
	}
	if !w.connected {
		following, err := w.o.Store.Following(ctx, w.user)
		if err != nil {
			return false, w.serveFail("the database did not answer", "check that Docker is running, then "+askAgain)
		}
		switch {
		case following && connectedLine.Match(log):
			w.connected, w.step = true, time.Now()
			w.say("connected to Lichess: play %d rated blitz games now, one after another", w.o.Games)
		case !following && !w.askedTo:
			w.askedTo = true
			w.say("press \"Follow my games\" at %s/session", w.o.SiteURL)
		}
	}
	passed, err := w.games(ctx)
	if passed || err != nil {
		return passed, err
	}
	switch {
	case w.connected && time.Since(w.step) > w.o.GameLimit:
		return false, w.serveFail(fmt.Sprintf("no new game arrived within %s", w.o.GameLimit),
			"only rated standard games against a person are followed; if you finished one, keep the saved file and show it to a build session")
	case !w.connected && time.Since(w.step) > w.o.SetupLimit:
		return false, w.serveFail("the site did not connect to Lichess in time", "press \"Follow my games\" on the session page, then "+askAgain)
	}
	return false, nil
}

// history reports the import once it has ended.
func (w *watcher) history(ctx context.Context, log []byte) error {
	if w.imported {
		return nil
	}
	pending, games, err := w.o.Store.ImportState(ctx, w.user)
	if err != nil {
		return w.serveFail("the database did not answer", "check that Docker is running, then "+askAgain)
	}
	line := importLine.FindSubmatch(log)
	switch {
	case pending:
		return nil
	case line != nil && string(line[1]) == "failed":
		w.say("history import failed (your profile page has a retry button); following games goes on")
	case line != nil:
		w.say("history import finished: %d games, %s", games, line[2])
	case w.signedInNow: // the job may not be stored yet: wait for the site's word
		return nil
	default:
		w.say("history: %d games already stored, no import this time", games)
	}
	w.imported, w.step = true, time.Now()
	return nil
}

// games checks every game of this run, the ones already reported too, so that a
// row that appears later still fails.
func (w *watcher) games(ctx context.Context) (bool, error) {
	dbFail := func() error {
		return w.trackerFail("the database did not answer", "check that Docker is running, then "+askAgain)
	}
	rows, err := w.o.Store.ScoredSince(ctx, w.user, w.o.Since)
	if err != nil {
		return false, dbFail()
	}
	count := map[string]int{}
	for _, r := range rows {
		count[r.GameID]++
	}
	for _, r := range rows {
		k := w.user + "/" + r.GameID
		if n := count[r.GameID]; n != 1 {
			return false, w.trackerFail(fmt.Sprintf("one game has %d rows in game_points, want 1", n), askAgain)
		}
		switch times := w.sent[k]; {
		case times == 0:
			if first, ok := w.unsent[k]; !ok {
				w.unsent[k] = time.Now()
			} else if time.Since(first) > w.o.ScoreLimit {
				return false, w.serveFail("a game has a row in game_points but no message on the topic", askAgain)
			}
			continue // the watcher may not have read it yet
		case times > 1 && !interruptedLine.Match(w.o.ServeLog()):
			// After a reconnect the follower sends the last game again, by design.
			return false, w.serveFail(fmt.Sprintf("one game was sent %d times though the connection never broke", times), askAgain)
		}
		if w.done[k] {
			continue
		}
		if err := w.report(ctx, r, rows); err != nil {
			return false, err
		}
		w.done[k], w.step = true, time.Now()
		if len(w.done) >= w.o.Games {
			return true, nil
		}
	}
	// Sent but never scored.
	for k, at := range w.seen {
		id, mine := strings.CutPrefix(k, w.user+"/")
		if mine && count[id] == 0 && time.Since(at) > w.o.ScoreLimit {
			return false, w.trackerFail(fmt.Sprintf("a game was sent but has no row in game_points after %s", w.o.ScoreLimit), askAgain)
		}
	}
	return false, nil
}

// report prints one game and holds the session page's sum against the table's.
func (w *watcher) report(ctx context.Context, r store.ScoredRow, rows []store.ScoredRow) error {
	// The same query and arithmetic as GET /session.
	current, err := w.o.Store.CurrentSession(ctx, w.user, history.SiteLichess)
	if err != nil {
		return w.serveFail("the session page's numbers could not be read", askAgain)
	}
	page := coach.Summarize(current.Points)
	table, err := w.o.Store.LatestSessionSum(ctx, w.user)
	if err != nil {
		return w.serveFail("the session page's numbers could not be read", askAgain)
	}

	// The estimated end is stored for the newest analyzed game only.
	seen := "seen"
	newest := ""
	for _, o := range rows {
		if o.InAnalysis {
			newest = o.GameID
		}
	}
	if r.GameID == newest && !current.End.IsZero() {
		seen = fmt.Sprintf("seen about %.0f s after it ended", time.Since(current.End).Seconds())
	}
	left := ""
	if !r.InAnalysis {
		left = " (left out of the session: not finished normally)"
	}
	w.say("game %d: %s; score %g, ratings predicted %.2f%s", len(w.done)+1, seen, r.Score, r.Expected, left)

	const near = 1e-9
	if page.Games != table.Games || math.Abs(page.Actual-table.Score) > near || math.Abs(page.Predicted-table.Expected) > near {
		return w.serveFail(fmt.Sprintf("the session page adds up to %g from %d games, the table to %g from %d",
			page.Actual, page.Games, table.Score, table.Games), askAgain)
	}
	w.say("  one row, sent to the tracker, session page agrees: %g from %d games, predicted %.2f", page.Actual, page.Games, page.Predicted)
	return nil
}
