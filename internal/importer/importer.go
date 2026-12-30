// Package importer brings a signed-in player's own history into Postgres and
// computes their profile cells. One worker imports one player at a time, and
// every request goes through internal/history and internal/sources (D2, D11).
//
// A Lichess history is read oldest first in slices, each saved before the next
// is asked for. What is stored is therefore always the whole history up to some
// moment, so a later import starts from the newest stored game, and the one
// request slot is free between slices. Lichess serves an account's owner
// faster, so the export carries the player's own token when one can be had.
//
// Each waiting or running import also has a row in import_jobs, which outlives
// the process: Run puts those rows back in the queue after a restart.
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
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/parquet-go/parquet-go"

	"github.com/ryanphan07/zugzwang/internal/auth"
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
	// sliceGames takes about 12 s at Lichess's 25 games a second for anonymous
	// exports, the slowest rate and the fallback, so sign-in's two calls fit its
	// 45 s even if each waits for one.
	sliceGames = 300
	// overlap is how far before the newest stored game an import starts: a game
	// can start earlier and finish later. The games key drops the repeats.
	overlap = 24 * time.Hour
	// maxAttempts is how often a stored import may start without ending, so one
	// that takes the process down does not do so at every start.
	maxAttempts = 3
	// jobTimeout bounds each query about stored imports: a sign-in waits for one.
	jobTimeout = 2 * time.Second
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
	Ahead int               // Queued: the running import and those queued earlier
}

// Active reports whether the page should keep refreshing.
func (s Status) Active() bool { return s.State == Queued || s.State == Running }

// Stats is what the site's metrics page says about imports. It names no player.
type Stats struct {
	Waiting, Running int   // players
	Failed           int64 // imports of one site that ended in an error, since the start
	// Idle is the time since the worker last made progress while an import
	// waits or runs, and 0 with none.
	Idle time.Duration
}

// Client makes the importer's requests; a sources.Client.
type Client interface {
	history.Getter
	GetAuthorized(ctx context.Context, url, accept, token string) (*http.Response, error)
}

// Options configures an Importer.
type Options struct {
	Store   *store.Store
	Client  Client
	Sealer  *auth.Sealer // opens players' tokens; nil means every export is anonymous
	DataDir string       // downloads live under DataDir/imports while an import runs
	Salt    string
	// Owner is ZZ_LICHESS_USER. Only an import for this account also reads
	// OwnerChessCom, ZZ_CHESSCOM_USER (D78).
	Owner         string
	OwnerChessCom string
	LichessURL    string // empty means the real sites; tests point them at httptest
	ChessComURL   string
	Now           func() time.Time
	SliceGames    int           // most games one Lichess request asks for; 0 means 300
	MaxRunTime    time.Duration // one player's import; 0 means 2 hours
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
	queued time.Time
	seq    int // place in the queue, 0 until it is in; guarded by Importer.mu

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

	failed atomic.Int64

	mu      sync.Mutex
	jobs    map[string]*job // each player's latest job
	stepped time.Time       // when the worker last made progress
	lastSeq int             // the latest job.seq given out
}

// New returns an Importer whose jobs end when ctx does.
func New(ctx context.Context, opts Options) *Importer {
	if opts.SliceGames <= 0 {
		opts.SliceGames = sliceGames
	}
	if opts.MaxRunTime <= 0 {
		opts.MaxRunTime = maxRunTime
	}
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
	previous := im.jobs[user]
	if previous != nil && previous.get().Active() {
		im.mu.Unlock()
		return true
	}
	j := im.newJob(user, sites)
	im.jobs[user] = j // holds the player's place while the job is stored
	im.mu.Unlock()

	// Stored before it is queued, so the worker cannot end it first. A failure
	// only loses the resume after a restart, which must not refuse a sign-in.
	im.jobQuery("import job not stored", user, func(ctx context.Context) error {
		return im.opts.Store.AddImportJobs(ctx, user, sites)
	})

	im.mu.Lock()
	if im.jobs[user] != j { // Cancel took it: the player's rows go with the user
		im.mu.Unlock()
		return true
	}
	select {
	case im.queue <- j:
		im.placed(j)
		im.mu.Unlock()
		return true
	default:
		im.mu.Unlock()
	}
	// The job still holds the player's place, so no newer row is removed here.
	im.removeJobs(user, sites)
	j.cancel()
	im.mu.Lock()
	defer im.mu.Unlock()
	if im.jobs[user] == j {
		if previous != nil {
			im.jobs[user] = previous
		} else {
			delete(im.jobs, user)
		}
	}
	return false
}

// placed records a job's place in the queue. The caller holds im.mu across the
// send and this, so the places are in the queue's order.
func (im *Importer) placed(j *job) {
	im.lastSeq++
	j.seq = im.lastSeq
}

func (im *Importer) newJob(user string, sites []string) *job {
	j := &job{user: user, sites: sites, queued: time.Now(), status: Status{State: Queued}}
	j.ctx, j.cancel = context.WithCancel(im.base)
	return j
}

// jobQuery runs one query about stored imports and logs its failure. It does not
// end with the server or with an import's time limit: a finished import's row
// must still be removed, and a sign-in during shutdown still stored.
func (im *Importer) jobQuery(failure, user string, query func(context.Context) error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(im.base), jobTimeout)
	defer cancel()
	if err := query(ctx); err != nil {
		slog.Error(failure, "error", scrub(err, user))
	}
}

func (im *Importer) removeJobs(user string, sites []string) {
	im.jobQuery("import job not removed", user, func(ctx context.Context) error {
		return im.opts.Store.RemoveImportJobs(ctx, user, sites)
	})
}

// restore puts the imports stored by an earlier process back in the queue, in
// their old order. It runs on the worker's goroutine before the first job, so no
// job is running and it may still add sites to one that Start has just made.
func (im *Importer) restore() {
	ctx, cancel := context.WithTimeout(im.base, jobTimeout)
	defer cancel()
	stored, err := im.opts.Store.ImportJobs(ctx)
	if err != nil {
		slog.Error("stored imports not read", "error", err)
		return
	}
	restored, dropped, left := 0, 0, 0
	for _, st := range stored {
		var sites, drop []string
		for i, s := range st.Sites {
			if st.Attempts[i] >= maxAttempts || (s == history.SiteChessCom && !im.opts.IsOwner(st.UserID)) {
				drop = append(drop, s)
			} else {
				sites = append(sites, s)
			}
		}
		if len(drop) > 0 {
			im.removeJobs(st.UserID, drop)
			dropped += len(drop)
		}
		if len(sites) == 0 {
			continue
		}
		im.mu.Lock()
		if j := im.jobs[st.UserID]; j != nil { // a Start got there first: one job, every site
			for _, s := range sites {
				if !slices.Contains(j.sites, s) {
					j.sites = slices.Concat(j.sites, []string{s})
				}
			}
		} else {
			j := im.newJob(st.UserID, sites)
			select {
			case im.queue <- j:
				im.placed(j)
				im.jobs[st.UserID] = j
				restored++
			default:
				j.cancel()
				left++
			}
		}
		im.mu.Unlock()
	}
	if restored+dropped+left > 0 {
		slog.Info("stored imports", "restored", restored, "sites_given_up", dropped, "left_stored", left)
	}
}

// Status returns the player's latest import.
func (im *Importer) Status(user string) Status {
	im.mu.Lock()
	defer im.mu.Unlock()
	j := im.jobs[user]
	if j == nil {
		return Status{}
	}
	s := j.get()
	if s.State == Queued {
		s.Ahead = im.ahead(j)
	}
	return s
}

// ahead counts the running import and those queued before j. A job still being
// stored has no place yet and is behind all of them. The caller holds im.mu.
func (im *Importer) ahead(j *job) (n int) {
	for _, o := range im.jobs {
		if o == j {
			continue
		}
		switch o.get().State {
		case Running:
			n++
		case Queued:
			if o.seq > 0 && (j.seq == 0 || o.seq < j.seq) {
				n++
			}
		}
	}
	return n
}

// Stats counts the waiting, running and failed imports.
func (im *Importer) Stats() Stats {
	im.mu.Lock()
	defer im.mu.Unlock()
	s := Stats{Failed: im.failed.Load()}
	var oldest time.Time
	for _, j := range im.jobs {
		switch j.get().State {
		case Queued:
			s.Waiting++
		case Running:
			s.Running++
		default:
			continue
		}
		if oldest.IsZero() || j.queued.Before(oldest) {
			oldest = j.queued
		}
	}
	if !oldest.IsZero() {
		// The later of the two: a job queued into an empty importer is not
		// late by however long nothing was asked of it.
		since := im.stepped
		if oldest.After(since) {
			since = oldest
		}
		s.Idle = time.Since(since)
	}
	return s
}

// step records that the worker has made progress.
func (im *Importer) step() {
	im.mu.Lock()
	defer im.mu.Unlock()
	im.stepped = time.Now()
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
	if im.base.Err() == nil {
		im.restore()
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
	if j.ctx.Err() != nil { // cancelled or shutting down before it started: not an attempt
		return
	}
	im.jobQuery("import attempt not counted", j.user, func(ctx context.Context) error {
		return im.opts.Store.CountImportAttempt(ctx, j.user, j.sites)
	})
	im.step()
	defer im.step()
	ctx, cancel := context.WithTimeout(j.ctx, im.opts.MaxRunTime)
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
		added, rows, slices, authorized, err := im.site(ctx, j, s.site, s.name, s.account)
		if j.ctx.Err() != nil {
			slog.Info("import cancelled", "site", s.site, "slices", slices, "duration", time.Since(start).Round(time.Millisecond))
			break
		}
		if err != nil {
			im.failed.Add(1)
			done.Err[s.site] = message(err, s.name)
			slog.Error("import failed", "site", s.site, "slices", slices, "rows_added", added, "error", scrub(err, j.user, s.account), "duration", time.Since(start).Round(time.Millisecond))
			continue
		}
		slog.Info("import finished", "site", s.site, "slices", slices, "rows", rows, "rows_added", added, "duration", time.Since(start).Round(time.Millisecond), "authorized", authorized)
	}
	// A shutdown keeps the rows for the next process, and a cancelled job's
	// player is gone, rows and all. They are removed before the status says
	// Finished, after which a new Start may store them again.
	if j.ctx.Err() == nil {
		im.removeJobs(j.user, j.sites)
	}
	j.set(done)
}

// site brings one site's new games into the database and then recomputes its
// profile cells. It returns the rows added, the rows stored and the number of
// slices asked for, and whether the player's token was still in use at the end.
// If a slice fails, the slices before it stay saved and the old profile stays.
func (im *Importer) site(ctx context.Context, j *job, site, name, account string) (added int64, rows, slices int, authorized bool, err error) {
	newest, err := im.opts.Store.LastStart(ctx, j.user, site)
	if err != nil {
		return 0, 0, 0, false, err
	}
	var token string // never sent with a Chess.com request
	if site == history.SiteLichess {
		token = im.token(ctx, j.user)
	}
	opts := history.Options{Site: site, User: account, AllowedUser: account, Salt: im.opts.Salt, BaseURL: im.opts.LichessURL, Now: im.opts.Now}
	if !newest.IsZero() {
		opts.Since = newest.Add(-overlap)
	}
	if site == history.SiteChessCom {
		opts.BaseURL = im.opts.ChessComURL // one run: it asks for one month at a time
	} else {
		opts.Max = im.opts.SliceGames
	}
	var previous time.Time // the last start of the slice before
	for {
		if err := ctx.Err(); err != nil {
			return added, 0, slices, token != "", err
		}
		slices++
		n, last, err := im.slice(ctx, j, name, token, opts)
		var status *sources.StatusError
		if token != "" && errors.As(err, &status) && (status.Code == http.StatusUnauthorized || status.Code == http.StatusForbidden) {
			// The follower turns following off for a refused token (D91), not us.
			slog.Warn("export refused the sign-in token, importing anonymously", "status", status.Code)
			token = ""
			n, last, err = im.slice(ctx, j, name, token, opts) // the same slice again
		}
		added += n
		if err == nil {
			im.step()
		}
		if errors.Is(err, parse.ErrNoGames) { // no games, or no more: not a failure
			break
		}
		if err != nil {
			return added, 0, slices, token != "", err
		}
		// Not "fewer than Max games": Lichess does not promise full slices.
		if site == history.SiteChessCom || !last.After(previous) {
			break
		}
		previous, opts.Since = last, last
	}

	j.set(Status{State: Running, Step: "Computing your " + name + " profile"})
	all, err := im.opts.Store.Games(ctx, j.user, site)
	if err != nil {
		return added, 0, slices, token != "", err
	}
	cells := tilt.Cells(tilt.Build(all), features.PlayerKey(im.opts.Salt, account))
	return added, len(all), slices, token != "", im.opts.Store.SaveProfile(ctx, j.user, site, cells)
}

// token is the player's own Lichess token, or "" to import anonymously: one that
// is missing or cannot be read or opened never fails an import.
func (im *Importer) token(ctx context.Context, user string) string {
	if im.opts.Sealer == nil {
		return ""
	}
	sealed, err := im.opts.Store.Token(ctx, user)
	var plain []byte
	if err == nil {
		plain, err = im.opts.Sealer.Open(sealed, user)
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) && ctx.Err() == nil {
		slog.Warn("sign-in token not usable, importing anonymously", "error", scrub(err, user))
	}
	return string(plain)
}

// slice downloads and saves one run of history.Run, in a directory of its own
// that is gone when it returns. It returns the rows added and the start of the
// last game read.
func (im *Importer) slice(ctx context.Context, j *job, name, token string, opts history.Options) (int64, time.Time, error) {
	j.set(Status{State: Running, Step: "Downloading your " + name + " games"})
	if err := os.MkdirAll(im.dir(), 0o700); err != nil {
		return 0, time.Time{}, err
	}
	dir, err := os.MkdirTemp(im.dir(), "job-")
	if err != nil {
		return 0, time.Time{}, err
	}
	defer os.RemoveAll(dir)

	opts.DataDir = dir
	res, err := history.Run(ctx, counting{im.opts.Client, token, &j.bytes}, opts)
	if err != nil {
		return 0, time.Time{}, err
	}
	j.set(Status{State: Running, Step: "Saving your " + name + " games"})
	added, err := im.save(ctx, j.user, opts.Site, res.OutDir)
	return added, res.LastStart, err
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

// counting adds up downloaded bytes for the progress line. With a token, it
// sends it with the export requests, which are the ones that use GetAccept;
// Chess.com's use Get.
type counting struct {
	Client
	token string
	n     *atomic.Int64
}

func (c counting) Get(ctx context.Context, url string) (*http.Response, error) {
	return c.wrap(c.Client.Get(ctx, url))
}

func (c counting) GetAccept(ctx context.Context, url, accept string) (*http.Response, error) {
	if c.token != "" {
		return c.wrap(c.Client.GetAuthorized(ctx, url, accept, c.token))
	}
	return c.wrap(c.Client.GetAccept(ctx, url, accept))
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
