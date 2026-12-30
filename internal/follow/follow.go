// Package follow sends a signed-in player's Lichess games to Kafka as they end.
// A followed player with a place has one event stream open; a finished game is
// fetched by ID, turned into rows by internal/history and produced for the
// tracker. Every request goes through internal/sources, and no game is fetched
// before it is over (D2, D10).
package follow

import (
	"bytes"
	"context"
	"log/slog"
	"maps"
	"math/rand/v2"
	"slices"
	"sync"
	"time"

	"github.com/ryanphan07/zugzwang/internal/auth"
	"github.com/ryanphan07/zugzwang/internal/features"
	"github.com/ryanphan07/zugzwang/internal/history"
	"github.com/ryanphan07/zugzwang/internal/sources"
	"github.com/ryanphan07/zugzwang/internal/store"
	"github.com/ryanphan07/zugzwang/internal/stream"
)

// MaxPlayers is the most that can be followed at once: each holds a connection
// to Lichess open.
const MaxPlayers = 20

const (
	defaultPoll = 30 * time.Second // how soon a changed flag is noticed
	// Lichess documents an empty line every 7 seconds.
	defaultIdle       = 30 * time.Second
	defaultMinBackoff = time.Second
	defaultMaxBackoff = time.Minute
	defaultFetch      = 10 * time.Minute
	stableAfter       = time.Minute // a connection this long starts the backoff over
)

// Options configures a Follower. Store, Client, Producer, Sealer and Salt are
// required; a zero value of anything else means its default.
type Options struct {
	Store    *store.Store
	Client   *sources.Client
	Producer *stream.Producer
	Sealer   *auth.Sealer // opens the stored tokens
	Salt     string
	Max      int    // most players followed at once; 0 means MaxPlayers
	BaseURL  string // empty means Lichess; tests point it at httptest

	Poll         time.Duration // how often the followed players are read again
	IdleTimeout  time.Duration // silence after which a stream is dead
	FetchTimeout time.Duration // one export, the wait for the slot included
	MinBackoff   time.Duration
	MaxBackoff   time.Duration
	IdleAfter    time.Duration                              // idle this long, a place goes to one waiting; 0 means an hour
	Sleep        func(context.Context, time.Duration) error // the wait before a reconnect
	Now          func() time.Time
	Logger       *slog.Logger
	Metrics      *Metrics // nil counts nothing
}

// State is how a player who wants following stands right now.
type State int

const (
	Connecting State = iota // no open stream yet, or between two
	Connected               // the event stream is open
	Full                    // the limit is reached; waiting for a place
)

// Follower owns the streams. Create it with New and start it with Run.
type Follower struct {
	opts Options

	mu     sync.Mutex
	states map[string]State // Connected and Full only, so users who left take no room
	// refused holds the sealed token that following was last turned off for. It is
	// lost on a restart; turning following on again then finds it out again.
	refused map[string][]byte
	// When each player last looked at their page and last finished a new game.
	// Only those who want following are kept.
	looked, played map[string]time.Time
}

// Refused reports whether following was turned off because this sealed token is
// of no use. A new sign-in stores another one.
func (f *Follower) Refused(user string, sealed []byte) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return bytes.Equal(f.refused[user], sealed) && len(sealed) > 0
}

func (f *Follower) setRefused(user string, sealed []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refused[user] = sealed
}

// State reports a user's state; one the Follower does not know is Connecting.
// Asking counts as looking: the session page asks each time it loads, so the
// user keeps their place, or gets the next one, while the page is open. Call it
// only for the user whose page it is.
func (f *Follower) State(user string) State {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.looked[user] = f.opts.Now()
	return f.states[user]
}

// Open is the number of event streams open right now.
func (f *Follower) Open() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, st := range f.states {
		if st == Connected {
			n++
		}
	}
	return n
}

func (f *Follower) setState(user string, st State) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if st == Connecting {
		delete(f.states, user)
		return
	}
	f.states[user] = st
}

// setWaiting makes exactly these users Full. Everyone else who was Full has a
// place now or no longer wants one.
func (f *Follower) setWaiting(users []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	maps.DeleteFunc(f.states, func(_ string, st State) bool { return st == Full })
	for _, user := range users {
		f.states[user] = Full
	}
}

// New returns a Follower.
func New(opts Options) *Follower {
	if opts.Max <= 0 || opts.Max > MaxPlayers {
		opts.Max = MaxPlayers
	}
	if opts.BaseURL == "" {
		opts.BaseURL = history.LichessBaseURL
	}
	if opts.Poll == 0 {
		opts.Poll = defaultPoll
	}
	if opts.IdleTimeout == 0 {
		opts.IdleTimeout = defaultIdle
	}
	if opts.FetchTimeout == 0 {
		opts.FetchTimeout = defaultFetch
	}
	if opts.MinBackoff == 0 {
		opts.MinBackoff = defaultMinBackoff
	}
	if opts.MaxBackoff == 0 {
		opts.MaxBackoff = defaultMaxBackoff
	}
	if opts.IdleAfter == 0 {
		opts.IdleAfter = defaultIdleAfter
	}
	if opts.Sleep == nil {
		opts.Sleep = sleep
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	return &Follower{opts: opts, states: map[string]State{}, refused: map[string][]byte{},
		looked: map[string]time.Time{}, played: map[string]time.Time{}}
}

type running struct {
	cancel context.CancelFunc
	done   chan struct{} // closed when the player's goroutine has ended
	placed time.Time     // when the player got the place
}

// Run follows the players who have following on, at most Max at once, until ctx
// ends; then it closes the streams, waits for every goroutine and returns nil.
// The others wait in a line, and get the place of a holder who is idle. The only
// error is that the followed players cannot be read at the start.
func (f *Follower) Run(ctx context.Context) error {
	users, err := f.opts.Store.Followed(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	players := map[string]running{}
	var wg sync.WaitGroup
	defer wg.Wait()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel() // runs first: ends every player, then Wait

	poll := time.NewTicker(f.opts.Poll)
	defer poll.Stop()
	var line []string // those waiting for a place, the longest first
	// A player never has two streams: stop waits for the goroutine to end.
	stop := func(user string) {
		r := players[user]
		r.cancel()
		<-r.done
		delete(players, user)
	}
	// place gives the next in line a place.
	place := func(now time.Time) {
		i := f.next(line, now)
		user := line[i]
		line = slices.Delete(line, i, i+1)
		playerCtx, end := context.WithCancel(ctx)
		r := running{end, make(chan struct{}), now}
		players[user] = r
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer close(r.done)
			defer end()
			f.player(user).run(playerCtx)
		}()
	}
	over := 0
	for {
		// Forget the ones that ended by themselves, and stop the ones switched off.
		for user, r := range players {
			select {
			case <-r.done:
				delete(players, user)
				continue
			default:
			}
			if !slices.Contains(users, user) {
				stop(user)
			}
		}
		f.forget(users)
		line = slices.DeleteFunc(line, func(user string) bool { return !slices.Contains(users, user) })
		for _, user := range users {
			if _, ok := players[user]; !ok && !slices.Contains(line, user) {
				line = append(line, user)
			}
		}

		now := f.opts.Now()
		for len(line) > 0 && len(players) < f.opts.Max {
			place(now)
		}
		// Those who give up a place join the line after the loop, so nobody gets
		// one back in the round that took it.
		var gaveUp []string
		for len(line) > 0 {
			user, ok := f.idlest(users, players, now)
			if !ok {
				break
			}
			stop(user)
			gaveUp = append(gaveUp, user)
			place(now)
		}
		line = append(line, gaveUp...)
		f.setWaiting(line)
		if len(gaveUp) > 0 {
			f.opts.Logger.Info("follow places moved", "count", len(gaveUp))
		}
		if left := len(line); left != over {
			over = left
			f.opts.Logger.Warn("more players want following than the limit", "limit", f.opts.Max, "not_followed", left)
		}

		select {
		case <-ctx.Done():
			return nil
		case <-poll.C:
		}
		next, err := f.opts.Store.Followed(ctx)
		if err != nil {
			if ctx.Err() == nil {
				f.opts.Logger.Error("cannot read the followed players", "error", err)
			}
			continue // keep the streams that are open
		}
		users = next
	}
}

func (f *Follower) player(user string) *player {
	key := features.PlayerKey(f.opts.Salt, user)
	// The log names a player by the start of their salted key, never the account.
	return &player{f: f, user: user, key: key, log: f.opts.Logger.With("player", key[:12]), sent: map[string]bool{}}
}

// jitter is between half of d and d, so players whose streams broke together do
// not all come back together.
func jitter(d time.Duration) time.Duration { return d/2 + rand.N(d/2+1) }

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
