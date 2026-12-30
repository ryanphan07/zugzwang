// Package importer brings a signed-in player's own history into Postgres and
// computes their profile cells. One worker imports for one player at a time, and
// every request goes through internal/history and internal/sources (D2, D11).
//
// A Lichess history is read oldest first in slices, each saved before the next
// is asked for. What is stored is therefore always the whole history up to some
// moment, so a later import starts from the newest stored game, and the one
// request slot is free between slices. Lichess serves an account's owner
// faster, so the export carries the player's own token when one can be had.
//
// Imports take turns, one slice each in the order of the line, so a short
// history does not wait for the whole of a long one before it. What a started
// import needs for its next turn lives in its job, not in a goroutine.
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
	maxRunTime = 2 * time.Hour // one player's own turns, so no import goes on forever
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
	Ahead int               // Queued: the import in work and those before it in line
}

// Active reports whether the page should keep refreshing.
func (s Status) Active() bool { return s.State == Queued || s.State == Running }

// Stats is what the site's metrics page says about imports. It names no player.
type Stats struct {
	Waiting int // players whose import has not started
	// Running counts every started import, so it can be more than 1: they take
	// turns, and only one is in work at any moment.
	Running int
	Failed  int64 // imports of one site that ended in an error, since the start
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
	MaxRunTime    time.Duration // one player's own turns, without the waits between them; 0 means 2 hours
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

	// What a started import keeps between its turns. The worker's alone while
	// the job is Importer.current; guarded by Importer.mu while it is in line.
	started bool
	left    []string    // sites not begun
	site    *siteImport // the site in progress, nil between two
	spent   time.Duration
	paused  time.Time         // when the last turn ended
	errs    map[string]string // a message for each site that failed

	mu     sync.Mutex
	status Status
}

// siteImport is one site's part of a job.
type siteImport struct {
	site, account string
	opts          history.Options // Since moves on with each slice
	token         string          // "" is anonymous, also after Lichess refused it
	previous      time.Time       // the last start of the slice before
	added         int64
	slices        int
	spent, waited time.Duration // in its own turns, and between them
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

// Importer owns the line of imports. Create it with New and run its worker with
// Run.
type Importer struct {
	opts Options
	base context.Context // the server's context: an import outlives the request that started it
	wake chan struct{}   // holds one signal: something may be in line

	failed atomic.Int64

	mu      sync.Mutex
	jobs    map[string]*job // each player's latest job
	waiting []*job          // in line, the next one first; also started jobs between turns
	current *job            // the one the worker has
	stepped time.Time       // when the worker last made progress
}

// New returns an Importer whose jobs end when ctx does.
func New(ctx context.Context, opts Options) *Importer {
	if opts.SliceGames <= 0 {
		opts.SliceGames = sliceGames
	}
	if opts.MaxRunTime <= 0 {
		opts.MaxRunTime = maxRunTime
	}
	return &Importer{opts: opts, base: ctx, wake: make(chan struct{}, 1), jobs: map[string]*job{}}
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
	queued := im.enqueue(j)
	im.mu.Unlock()
	if queued {
		return true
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

// enqueue puts a new job at the back of the line and wakes the worker, or reports
// that the line is full. The caller holds im.mu.
func (im *Importer) enqueue(j *job) bool {
	if len(im.waiting) >= maxQueued {
		return false
	}
	im.waiting = append(im.waiting, j)
	select {
	case im.wake <- struct{}{}:
	default: // a signal is already there
	}
	return true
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
			if im.enqueue(j) {
				im.jobs[st.UserID] = j
				restored++
			} else {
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

// ahead counts the job in work and those in line before j. A job still being
// stored is not in line yet and is behind all of them. The caller holds im.mu.
func (im *Importer) ahead(j *job) int {
	if j == im.current {
		return 0
	}
	n := slices.Index(im.waiting, j)
	if n < 0 {
		n = len(im.waiting)
	}
	if im.current != nil {
		n++
	}
	return n
}

// Stats counts the waiting, started and failed imports.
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
		// The worker sees the end of the one it has by itself.
		if i := slices.Index(im.waiting, j); i >= 0 {
			im.waiting = slices.Delete(im.waiting, i, i+1)
			j.logCancelled()
		}
	}
}

// Run is the worker: it gives the first job in line one turn and puts it at the
// back until it is finished. It returns when the server's context ends.
func (im *Importer) Run() error {
	// Downloads hold opponents' names (D34); a crash may have left some behind.
	if err := os.RemoveAll(im.dir()); err != nil {
		return fmt.Errorf("clear old downloads: %w", err)
	}
	if im.base.Err() == nil {
		im.restore()
	}
	for im.base.Err() == nil {
		j := im.next()
		if j == nil {
			select {
			case <-im.base.Done():
			case <-im.wake:
			}
			continue
		}
		im.putBack(j, im.turn(j))
	}
	return nil
}

// next takes the first job in line, or returns nil when nothing waits.
func (im *Importer) next() *job {
	im.mu.Lock()
	defer im.mu.Unlock()
	if len(im.waiting) == 0 {
		return nil
	}
	im.current = im.waiting[0]
	im.waiting = slices.Delete(im.waiting, 0, 1)
	return im.current
}

// putBack ends a turn. An unfinished job goes to the back of the line, however
// long that is: its player was accepted before. A job that was cancelled, or
// that the server's end stopped, does not.
func (im *Importer) putBack(j *job, unfinished bool) {
	im.mu.Lock()
	defer im.mu.Unlock()
	im.current = nil
	if !unfinished {
		return
	}
	if j.ctx.Err() != nil {
		j.logCancelled()
		return
	}
	if len(im.waiting) > 0 { // alone, its next turn is now
		var site string
		if j.site != nil {
			site = j.site.site
		} else {
			site = j.left[0]
		}
		j.set(Status{State: Running, Step: "Downloading your " + siteName(site) + " games, taking turns with other players"})
	}
	j.paused = time.Now()
	im.waiting = append(im.waiting, j)
}

// logCancelled says where a started import stopped. The caller may read what
// the job keeps between turns.
func (j *job) logCancelled() {
	if s := j.site; s != nil {
		slog.Info("import cancelled", "site", s.site, "slices", s.slices, "duration", s.spent.Round(time.Millisecond), "waited", s.waited.Round(time.Millisecond))
	}
}

func (im *Importer) dir() string { return filepath.Join(im.opts.DataDir, "imports") }

func siteName(site string) string {
	if site == history.SiteChessCom {
		return "Chess.com"
	}
	return "Lichess"
}

// turn gives a job one turn: one slice of a Lichess history, or a whole
// Chess.com import. It reports whether the job is unfinished, which a cancelled
// one is too.
func (im *Importer) turn(j *job) (unfinished bool) {
	if j.ctx.Err() != nil { // cancelled or shutting down: if not started, not an attempt
		return true
	}
	if !j.started {
		j.started, j.left, j.errs = true, j.sites, map[string]string{}
		j.set(Status{State: Running, Step: "Downloading your " + siteName(j.left[0]) + " games"})
		im.jobQuery("import attempt not counted", j.user, func(ctx context.Context) error {
			return im.opts.Store.CountImportAttempt(ctx, j.user, j.sites)
		})
		im.step()
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(j.ctx, im.opts.MaxRunTime-j.spent)
	defer cancel()
	first := j.site == nil
	if first {
		j.site = &siteImport{site: j.left[0]}
		j.left = j.left[1:]
	}
	s := j.site
	if !j.paused.IsZero() {
		s.waited += start.Sub(j.paused)
	}
	var more bool
	var rows int
	var err error
	if first {
		err = im.begin(ctx, j.user, s)
	}
	if err == nil {
		more, rows, err = im.siteTurn(ctx, j, s)
	}
	spent := time.Since(start)
	s.spent += spent
	j.spent += spent
	if j.ctx.Err() != nil || (more && err == nil) {
		return true
	}

	times := []any{"duration", s.spent.Round(time.Millisecond), "waited", s.waited.Round(time.Millisecond)}
	if err != nil {
		im.failed.Add(1)
		j.errs[s.site] = message(err, siteName(s.site))
		slog.Error("import failed", append([]any{"site", s.site, "slices", s.slices, "rows_added", s.added, "error", scrub(err, j.user, s.account)}, times...)...)
	} else {
		slog.Info("import finished", append(append([]any{"site", s.site, "slices", s.slices, "rows", rows, "rows_added", s.added}, times...), "authorized", s.token != "")...)
	}
	j.site = nil
	if len(j.left) > 0 && ctx.Err() == nil {
		return true
	}
	im.finish(j)
	return false
}

// finish ends a job that ran to its end, well or badly. The rows are removed
// before the status says Finished, after which a new Start may store them again.
// A shutdown keeps them for the next process, and a cancelled job's player is
// gone, rows and all.
func (im *Importer) finish(j *job) {
	defer j.cancel()
	if j.ctx.Err() == nil {
		im.removeJobs(j.user, j.sites)
	}
	j.set(Status{State: Finished, Err: j.errs})
	im.step()
}

// begin finds out where a site's import starts and reads the player's token.
func (im *Importer) begin(ctx context.Context, user string, s *siteImport) error {
	s.account = user
	s.opts = history.Options{Site: s.site, Salt: im.opts.Salt, Now: im.opts.Now}
	if s.site == history.SiteChessCom {
		s.account = im.opts.OwnerChessCom
		s.opts.BaseURL = im.opts.ChessComURL // one run: it asks for one month at a time
	} else {
		s.opts.BaseURL, s.opts.Max = im.opts.LichessURL, im.opts.SliceGames
	}
	s.opts.User, s.opts.AllowedUser = s.account, s.account
	newest, err := im.opts.Store.LastStart(ctx, user, s.site)
	if err != nil {
		return err
	}
	if !newest.IsZero() {
		s.opts.Since = newest.Add(-overlap)
	}
	if s.site == history.SiteLichess { // never sent with a Chess.com request
		s.token = im.token(ctx, user)
	}
	return nil
}

// siteTurn brings one slice of a site's new games into the database. It reports
// whether there may be more; if not, it recomputes the site's profile cells and
// returns the rows stored. If a slice fails, the slices before it stay saved and
// the old profile stays.
func (im *Importer) siteTurn(ctx context.Context, j *job, s *siteImport) (more bool, rows int, err error) {
	if err := ctx.Err(); err != nil {
		return false, 0, err
	}
	name := siteName(s.site)
	s.slices++
	n, last, err := im.slice(ctx, j, name, s.token, s.opts)
	var status *sources.StatusError
	if s.token != "" && errors.As(err, &status) && (status.Code == http.StatusUnauthorized || status.Code == http.StatusForbidden) {
		// The follower turns following off for a refused token (D91), not us.
		slog.Warn("export refused the sign-in token, importing anonymously", "status", status.Code)
		s.token = ""
		n, last, err = im.slice(ctx, j, name, s.token, s.opts) // the same slice again
	}
	s.added += n
	if err != nil && !errors.Is(err, parse.ErrNoGames) { // no games, or no more: not a failure
		return false, 0, err
	}
	im.step()
	// Not "fewer than Max games": Lichess does not promise full slices.
	if err == nil && s.site != history.SiteChessCom && last.After(s.previous) {
		s.previous, s.opts.Since = last, last
		return true, 0, ctx.Err() // out of time: do not wait in line to say so
	}

	j.set(Status{State: Running, Step: "Computing your " + name + " profile"})
	all, err := im.opts.Store.Games(ctx, j.user, s.site)
	if err != nil {
		return false, 0, err
	}
	cells := tilt.Cells(tilt.Build(all), features.PlayerKey(im.opts.Salt, s.account))
	return false, len(all), im.opts.Store.SaveProfile(ctx, j.user, s.site, cells)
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
