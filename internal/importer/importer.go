// Package importer brings a signed-in player's own history into Postgres and
// computes their profile cells. One worker imports one player at a time, and
// every request goes through internal/history and internal/sources (D2, D11).
package importer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/parquet-go/parquet-go"

	"github.com/ryanphan07/zugzwang/internal/features"
	"github.com/ryanphan07/zugzwang/internal/history"
	"github.com/ryanphan07/zugzwang/internal/parse"
	"github.com/ryanphan07/zugzwang/internal/sources"
	"github.com/ryanphan07/zugzwang/internal/store"
	"github.com/ryanphan07/zugzwang/internal/tilt"
)

const (
	maxQueued  = 100           // players waiting; more are turned away
	maxRunTime = 2 * time.Hour // one player's import, so one huge history cannot hold the worker forever
	batchRows  = 5000
)

// State is where an import stands.
type State int

// The states, in order.
const (
	None State = iota // no import since the server started
	Queued
	Running
	Finished
)

// Status is what the profile page shows about an import. It names no player.
type Status struct {
	State State
	Step  string            // Running: what is happening now
	Bytes int64             // Running: downloaded so far
	Err   map[string]string // Finished: a message for each site that failed
}

// Active reports whether the page should keep refreshing.
func (s Status) Active() bool { return s.State == Queued || s.State == Running }

// Options configures an Importer.
type Options struct {
	Store   *store.Store
	Client  history.Getter // a sources.Client
	DataDir string         // downloads live under DataDir/imports while an import runs
	Salt    string
	// Owner is ZZ_LICHESS_USER. Only an import for this account also reads
	// OwnerChessCom, ZZ_CHESSCOM_USER (D78).
	Owner         string
	OwnerChessCom string
	LichessURL    string // empty means the real sites; tests point them at httptest
	ChessComURL   string
	Now           func() time.Time
}

// IsOwner reports whether a Lichess ID is the configured owner's, the only
// profile with a Chess.com section (D78).
func (o Options) IsOwner(userID string) bool {
	return o.Owner != "" && o.OwnerChessCom != "" && strings.EqualFold(userID, o.Owner)
}

type job struct {
	user   string
	sites  []string // the sites to import, already checked against the owner rule
	ctx    context.Context
	cancel context.CancelFunc
	bytes  atomic.Int64

	mu     sync.Mutex
	status Status
}

func (j *job) set(s Status) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.status = s
}

func (j *job) get() Status {
	j.mu.Lock()
	defer j.mu.Unlock()
	s := j.status
	s.Bytes = j.bytes.Load()
	return s
}

// Importer owns the queue. Create it with New and run its worker with Run.
type Importer struct {
	opts  Options
	base  context.Context // the server's context: an import outlives the request that started it
	queue chan *job

	mu   sync.Mutex
	jobs map[string]*job // each player's latest job
}

// New returns an Importer whose jobs end when ctx does.
func New(ctx context.Context, opts Options) *Importer {
	return &Importer{opts: opts, base: ctx, queue: make(chan *job, maxQueued), jobs: map[string]*job{}}
}

// Start queues an import unless the player already has one waiting or running.
// With no sites it imports every site that applies to the player (the sign-in
// callback); named sites import only those. It reports false when the queue is
// full, a site is unknown, or Chess.com is named for anyone but the owner (D78).
func (im *Importer) Start(user string, sites ...string) bool {
	if len(sites) == 0 {
		sites = []string{history.SiteLichess}
		if im.opts.IsOwner(user) {
			sites = append(sites, history.SiteChessCom)
		}
	}
	for _, s := range sites {
		if s != history.SiteLichess && (s != history.SiteChessCom || !im.opts.IsOwner(user)) {
			return false
		}
	}
	im.mu.Lock()
	defer im.mu.Unlock()
	if j := im.jobs[user]; j != nil && j.get().Active() {
		return true
	}
	j := &job{user: user, sites: sites, status: Status{State: Queued}}
	j.ctx, j.cancel = context.WithCancel(im.base)
	select {
	case im.queue <- j:
		im.jobs[user] = j
		return true
	default:
		j.cancel()
		return false
	}
}

// Status returns the player's latest import.
func (im *Importer) Status(user string) Status {
	im.mu.Lock()
	defer im.mu.Unlock()
	if j := im.jobs[user]; j != nil {
		return j.get()
	}
	return Status{}
}

// Cancel stops and forgets the player's import. It does not wait: the import
// cannot write after the player's user row is gone (foreign keys, D79).
func (im *Importer) Cancel(user string) {
	im.mu.Lock()
	defer im.mu.Unlock()
	if j := im.jobs[user]; j != nil {
		j.cancel()
		delete(im.jobs, user)
	}
}

// Run is the worker. It returns when the server's context ends.
func (im *Importer) Run() error {
	// Downloads hold opponents' names (D34); a crash may have left some behind.
	if err := os.RemoveAll(im.dir()); err != nil {
		return fmt.Errorf("clear old downloads: %w", err)
	}
	for {
		select {
		case <-im.base.Done():
			return nil
		case j := <-im.queue:
			im.run(j)
		}
	}
}

func (im *Importer) dir() string { return filepath.Join(im.opts.DataDir, "imports") }

func (im *Importer) run(j *job) {
	defer j.cancel()
	ctx, cancel := context.WithTimeout(j.ctx, maxRunTime)
	defer cancel()
	done := Status{State: Finished, Err: map[string]string{}}
	type target struct{ site, name, account string }
	var targets []target
	for _, s := range j.sites {
		if s == history.SiteChessCom {
			targets = append(targets, target{s, "Chess.com", im.opts.OwnerChessCom})
		} else {
			targets = append(targets, target{s, "Lichess", j.user})
		}
	}
	for _, s := range targets {
		if ctx.Err() != nil {
			break
		}
		start := time.Now()
		added, rows, err := im.site(ctx, j, s.site, s.name, s.account)
		if j.ctx.Err() != nil {
			slog.Info("import cancelled", "site", s.site, "duration", time.Since(start).Round(time.Millisecond))
			break
		}
		if err != nil {
			done.Err[s.site] = message(err, s.name)
			slog.Error("import failed", "site", s.site, "error", scrub(err, j.user, s.account), "duration", time.Since(start).Round(time.Millisecond))
			continue
		}
		slog.Info("import finished", "site", s.site, "rows", rows, "rows_added", added, "duration", time.Since(start).Round(time.Millisecond))
	}
	j.set(done)
}

// site imports one site's history and recomputes its profile cells.
func (im *Importer) site(ctx context.Context, j *job, site, name, account string) (added int64, rows int, err error) {
	j.set(Status{State: Running, Step: "Downloading your " + name + " games"})
	if err := os.MkdirAll(im.dir(), 0o700); err != nil {
		return 0, 0, err
	}
	dir, err := os.MkdirTemp(im.dir(), "job-")
	if err != nil {
		return 0, 0, err
	}
	defer os.RemoveAll(dir)

	base := im.opts.LichessURL
	if site == history.SiteChessCom {
		base = im.opts.ChessComURL
	}
	res, err := history.Run(ctx, counting{im.opts.Client, &j.bytes}, history.Options{
		Site: site, User: account, AllowedUser: account, DataDir: dir, Salt: im.opts.Salt, BaseURL: base, Now: im.opts.Now,
	})
	if err != nil && !errors.Is(err, parse.ErrNoGames) { // no games yet is an empty profile, not a failure
		return 0, 0, err
	}

	j.set(Status{State: Running, Step: "Saving your " + name + " games"})
	if err == nil {
		if added, err = im.save(ctx, j.user, site, res.OutDir); err != nil {
			return 0, 0, err
		}
	}
	j.set(Status{State: Running, Step: "Computing your " + name + " profile"})
	all, err := im.opts.Store.Games(ctx, j.user, site)
	if err != nil {
		return 0, 0, err
	}
	cells := tilt.Cells(tilt.Build(all), features.PlayerKey(im.opts.Salt, account))
	return added, len(all), im.opts.Store.SaveProfile(ctx, j.user, site, cells)
}

// save streams the Parquet rows history wrote into the games table.
func (im *Importer) save(ctx context.Context, user, site, dir string) (int64, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "part-*.parquet")) // sorted
	if err != nil {
		return 0, err
	}
	var file *os.File
	var reader *parquet.GenericReader[features.Row]
	closeFile := func() {
		if file != nil {
			reader.Close()
			file.Close()
			file = nil
		}
	}
	defer closeFile()
	return im.opts.Store.AddGames(ctx, user, site, func() ([]features.Row, error) {
		for {
			if file == nil {
				if len(paths) == 0 {
					return nil, nil
				}
				f, err := os.Open(paths[0])
				if err != nil {
					return nil, err
				}
				paths = paths[1:]
				file, reader = f, parquet.NewGenericReader[features.Row](f)
			}
			rows := make([]features.Row, batchRows)
			n, err := reader.Read(rows)
			if err != nil && !errors.Is(err, io.EOF) {
				return nil, err
			}
			if err != nil || n == 0 {
				closeFile()
			}
			if n > 0 {
				return rows[:n], nil
			}
		}
	})
}

// message is what the player reads. The log has the error itself.
func message(err error, site string) string {
	switch {
	case errors.Is(err, sources.ErrRateLimited):
		return site + " is limiting requests right now. Retry the import in a few minutes."
	case errors.Is(err, context.DeadlineExceeded):
		return "The " + site + " import took too long and was stopped."
	default:
		return "The " + site + " import did not finish. You can retry it."
	}
}

// scrub removes account names from an error: request errors quote the URL, and
// no log names a player (D10).
func scrub(err error, names ...string) string {
	s := err.Error()
	for _, n := range names {
		s = regexp.MustCompile(`(?i)`+regexp.QuoteMeta(n)).ReplaceAllString(s, "<player>")
	}
	return s
}

// counting adds up downloaded bytes for the progress line.
type counting struct {
	history.Getter
	n *atomic.Int64
}

func (c counting) Get(ctx context.Context, url string) (*http.Response, error) {
	return c.wrap(c.Getter.Get(ctx, url))
}

func (c counting) GetAccept(ctx context.Context, url, accept string) (*http.Response, error) {
	return c.wrap(c.Getter.GetAccept(ctx, url, accept))
}

func (c counting) wrap(resp *http.Response, err error) (*http.Response, error) {
	if err == nil {
		resp.Body = &countingBody{resp.Body, c.n}
	}
	return resp, err
}

type countingBody struct {
	io.ReadCloser
	n *atomic.Int64
}

func (b *countingBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.n.Add(int64(n))
	return n, err
}
