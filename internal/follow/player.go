package follow

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"time"

	"github.com/ryanphan07/zugzwang/internal/features"
	"github.com/ryanphan07/zugzwang/internal/history"
	"github.com/ryanphan07/zugzwang/internal/parse"
	"github.com/ryanphan07/zugzwang/internal/store"
)

const (
	eventBuffer = 64      // finished games waiting while missed ones are exported
	maxGameSize = 1 << 20 // one exported game
	remembered  = 256     // games sent, so an event for one is not fetched again
	accept      = "application/x-chess-pgn"
)

// errStop means there is nothing left to follow: the flag is off, the user is
// gone or Lichess refuses the token.
var errStop = errors.New("stop following")

// player is one followed player. Its goroutine is its only user, so games go to
// the topic one at a time and in the order the tracker needs.
type player struct {
	f    *Follower
	user string // the Lichess ID, which is the account's name: never logged
	key  string // the salted key on this player's own rows
	log  *slog.Logger

	sent  map[string]bool
	order []string // sent, oldest first
}

// run keeps one event stream open until ctx ends or there is nothing to follow.
// Any failure, a game that could not be fetched or sent included, ends the
// connection: the next one exports everything since the mark, which did not move.
func (p *player) run(ctx context.Context) {
	delay := p.f.opts.MinBackoff
	for ctx.Err() == nil {
		start := time.Now()
		err := p.connect(ctx)
		if errors.Is(err, errStop) || ctx.Err() != nil {
			return
		}
		if time.Since(start) >= stableAfter {
			delay = p.f.opts.MinBackoff
		}
		wait := jitter(delay)
		p.f.opts.Metrics.interrupted()
		p.log.Warn("follow interrupted", "error", p.scrub(err), "retry_in", wait.Round(time.Millisecond))
		if p.f.opts.Sleep(ctx, wait) != nil {
			return
		}
		delay = min(2*delay, p.f.opts.MaxBackoff)
	}
}

// connect opens the stream, sends what was missed, then each game as it ends.
// The stream is opened first, so a game that ends during the export is not lost
// between the two. It returns when the connection is over, always with an error.
func (p *player) connect(ctx context.Context) error {
	db := p.f.opts.Store
	if err := p.stillFollowing(ctx); err != nil {
		return err
	}
	sealed, err := db.Token(ctx, p.user)
	if errors.Is(err, store.ErrNotFound) {
		return errStop
	}
	if err != nil {
		return err
	}
	token, err := p.f.opts.Sealer.Open(sealed, p.user)
	if err != nil { // another ZZ_TOKEN_KEY, or changed data: retrying cannot help
		if err := p.refuse(ctx, sealed); err != nil {
			return err
		}
		p.log.Warn("stored token cannot be opened, following turned off")
		return errStop
	}
	since, err := db.FollowMark(ctx, p.user, history.SiteLichess, p.f.opts.Now())
	if err != nil {
		return err
	}

	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(streamCtx, http.MethodGet, p.f.opts.BaseURL+"/api/stream/event", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+string(token))
	resp, err := p.f.opts.Client.Stream(req)
	if err != nil {
		return fmt.Errorf("open event stream: %w", err)
	}
	defer resp.Body.Close() // after the reader has ended, below
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden: // revoked, or without the scope: retrying cannot help
		if err := p.refuse(ctx, sealed); err != nil {
			return fmt.Errorf("open event stream: %w", err)
		}
		p.log.Warn("token refused, following turned off", "status", resp.StatusCode)
		return errStop
	default:
		return fmt.Errorf("open event stream: status %d", resp.StatusCode)
	}
	p.log.Info("following")
	p.f.setState(p.user, Connected)
	defer p.f.setState(p.user, Connecting)

	events := make(chan finished, eventBuffer)
	var readErr error // written before events is closed, read after
	go func() {
		defer close(events)
		readErr = readEvents(streamCtx, cancel, resp.Body, p.f.opts.IdleTimeout, events)
	}()
	defer func() {
		cancel()
		for range events { // the reader has ended once this is closed
		}
	}()

	if err := p.closeGap(ctx, since); err != nil {
		return err
	}
	for g := range events {
		if err := p.game(ctx, g); err != nil {
			return err
		}
	}
	return fmt.Errorf("event stream ended: %w", readErr)
}

func (p *player) stillFollowing(ctx context.Context) error {
	ok, err := p.f.opts.Store.Following(ctx, p.user)
	if err == nil && !ok {
		return errStop
	}
	return err
}

// refuse turns following off because the stored token is of no use, and records
// it so the page can ask for a new sign-in. An error means try again: the
// database failed, or the player has signed in again meanwhile.
func (p *player) refuse(ctx context.Context, sealed []byte) error {
	// Recorded first: a page that sees following off must also see the reason.
	p.f.setRefused(p.user, sealed)
	stopped, err := p.f.opts.Store.StopFollowing(ctx, p.user, sealed)
	if err != nil {
		return err
	}
	if !stopped {
		return errors.New("the token was replaced")
	}
	return nil
}

// closeGap sends the finished games since the mark. The last one sent comes back
// too; the tracker ignores a game it has. An export that runs out of time still
// sends the games that arrived whole, which are the oldest ones, and returns the
// error, so the next connection goes on from there.
func (p *player) closeGap(ctx context.Context, since time.Time) error {
	rows, _, err := p.fetch(ctx, history.LichessSinceURL(p.f.opts.BaseURL, p.user, since), 0)
	if err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("export missed games: %w", err)
	}
	// Counted before send, which remembers the games.
	fresh := p.fresh(rows, since)
	if serr := p.send(ctx, rows, func(int) { p.f.opts.Metrics.caughtUp(fresh) }); serr != nil {
		return serr
	}
	if err != nil {
		return fmt.Errorf("export missed games: %w", err)
	}
	return nil
}

// fresh counts the player's games that started after since and have not been
// sent. The game at the mark is not one: after a restart sent is empty, and it
// was counted before. Another game from the mark's second is missed, so the count
// stays a lower bound.
func (p *player) fresh(rows []features.Row, since time.Time) (games int) {
	for _, r := range rows {
		if r.PlayerKey == p.key && r.UTCStart.After(since) && !p.sent[r.GameID] {
			games++
		}
	}
	return games
}

// game fetches one finished game and sends it. A variant, a game against a bot
// or one without clocks gives no rows (features.Rows) and nothing is sent.
func (p *player) game(ctx context.Context, g finished) error {
	id := g.id
	if p.sent[id] {
		return nil
	}
	if err := p.stillFollowing(ctx); err != nil {
		return err
	}
	rows, st, err := p.fetch(ctx, history.LichessGameURL(p.f.opts.BaseURL, id), maxGameSize)
	if err != nil {
		return fmt.Errorf("export game %s: %w", id, err)
	}
	// The export can run behind the event. The next connection's export gets it.
	if st.Dropped[features.DropNoResult] > 0 {
		return fmt.Errorf("export game %s: not over yet", id)
	}
	return p.send(ctx, rows, func(int) { p.f.opts.Metrics.sentAfterEvent(time.Since(g.arrived)) })
}

// fetch reads an export into rows and closes it, which frees the request slot
// before anything is sent. A limit of 0 means none.
func (p *player) fetch(ctx context.Context, url string, limit int64) ([]features.Row, parse.Stats, error) {
	ctx, cancel := context.WithTimeout(ctx, p.f.opts.FetchTimeout)
	defer cancel()
	resp, err := p.f.opts.Client.GetAccept(ctx, url, accept)
	if err != nil {
		return nil, parse.Stats{}, err
	}
	defer resp.Body.Close()
	var body io.Reader = resp.Body
	if limit > 0 {
		body = io.LimitReader(body, limit)
	}
	return history.LichessRows(ctx, body, p.f.opts.Salt)
}

// send writes both rows of the player's games to the topic in time order and
// then moves the mark. A crash between the two sends them again, which is harmless.
// Once Kafka has them, inKafka is called with the number of games this goroutine
// had not sent before; it is not called when there are no rows.
func (p *player) send(ctx context.Context, rows []features.Row, inKafka func(games int)) error {
	rows = slices.DeleteFunc(rows, func(r features.Row) bool { return r.PlayerKey != p.key && r.OpponentKey != p.key })
	if len(rows) == 0 {
		return nil
	}
	slices.SortStableFunc(rows, func(a, b features.Row) int {
		return cmp.Or(a.UTCStart.Compare(b.UTCStart), cmp.Compare(a.GameID, b.GameID))
	})
	if err := p.f.opts.Producer.Send(ctx, p.user, history.SiteLichess, rows); err != nil {
		return err
	}
	games, unsent := 0, 0
	for _, r := range rows {
		if r.PlayerKey == p.key {
			games++
			if !p.sent[r.GameID] {
				unsent++
				p.remember(r.GameID)
			}
		}
	}
	if unsent > 0 {
		p.f.playedNow(p.user)
	}
	inKafka(unsent)
	if err := p.f.opts.Store.AdvanceFollowMark(ctx, p.user, history.SiteLichess, rows[len(rows)-1].UTCStart); err != nil {
		return err
	}
	p.log.Info("games sent", "games", games)
	return nil
}

// remember takes a game that is not in sent yet.
func (p *player) remember(id string) {
	p.sent[id] = true
	p.order = append(p.order, id)
	if len(p.order) > remembered {
		delete(p.sent, p.order[0])
		p.order = p.order[1:]
	}
}

// scrub removes the account's name from an error: request errors quote the URL,
// and no log names a player (D10).
func (p *player) scrub(err error) string {
	return regexp.MustCompile(`(?i)`+regexp.QuoteMeta(p.user)).ReplaceAllString(err.Error(), "<player>")
}
