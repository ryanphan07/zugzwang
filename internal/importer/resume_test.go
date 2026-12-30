package importer_test

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ryanphan07/zugzwang/internal/importer"
	"github.com/ryanphan07/zugzwang/internal/importer/importertest"
	"github.com/ryanphan07/zugzwang/internal/sources"
	"github.com/ryanphan07/zugzwang/internal/store/storetest"
	"github.com/ryanphan07/zugzwang/internal/testflag"
)

// restartable is an env with no importer yet: each boot is one process.
func restartable(t *testing.T) *env {
	t.Helper()
	e := &env{sites: importertest.New(t), dir: t.TempDir(), logs: &syncBuffer{}}
	e.store, e.db = storetest.New(t)
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(e.logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return e
}

func (e *env) newImporter(ctx context.Context, owner string, maxRun time.Duration) *importer.Importer {
	return importer.New(ctx, importer.Options{
		Store: e.store, DataDir: e.dir, Salt: testflag.Salt, Owner: owner, OwnerChessCom: me, MaxRunTime: maxRun,
		Client:     sources.New("dev@zugzwang.test").WithSleep(func(context.Context, time.Duration) error { return nil }),
		LichessURL: e.sites.URL, ChessComURL: e.sites.URL,
		Now: func() time.Time { return time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC) },
	})
}

// boot sets e.im to a running importer and returns what shuts it down.
func (e *env) boot(t *testing.T, owner string) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	e.im = e.newImporter(ctx, owner, 0)
	return e.work(t, cancel)
}

func (e *env) work(t *testing.T, cancel context.CancelFunc) (stop func()) {
	t.Helper()
	im, done := e.im, make(chan error, 1)
	go func() { done <- im.Run() }()
	stop = sync.OnceFunc(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	t.Cleanup(stop)
	return stop
}

// jobs is the stored imports as "user site attempts".
func (e *env) jobs(t *testing.T) []string {
	t.Helper()
	return e.strings(t, `SELECT user_id || ' ' || site || ' ' || attempts FROM import_jobs ORDER BY queued_at, user_id, site`)
}

func (e *env) strings(t *testing.T, query string) []string {
	t.Helper()
	rows, err := e.db.Query(context.Background(), query)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func (e *env) storeJob(t *testing.T, user, site string, attempts int) {
	t.Helper()
	if _, err := e.db.Exec(context.Background(), `INSERT INTO import_jobs (user_id, site, attempts) VALUES ($1, $2, $3)`, user, site, attempts); err != nil {
		t.Fatal(err)
	}
}

// block makes the sites hold the request that stop picks until its caller goes
// away, and says on the channel that it has arrived.
func (e *env) block(stop func(path string) bool) <-chan struct{} {
	entered := make(chan struct{}, 10)
	e.sites.Override = func(w http.ResponseWriter, r *http.Request) bool {
		if !stop(r.URL.Path) {
			return false
		}
		entered <- struct{}{}
		<-r.Context().Done()
		return true
	}
	return entered
}

func TestImportsResumeAfterARestart(t *testing.T) {
	export, err := os.ReadFile("../../testdata/history/lichess/export.pgn")
	if err != nil {
		t.Fatal(err)
	}
	users := []string{"zzfx_c", "zzfx_a", "zzfx_b"} // not in name order
	var mu sync.Mutex
	var hold bool
	var asked []string
	run := func(interrupt bool) (games []string, order []string) {
		e := restartable(t)
		entered, held := make(chan struct{}), false
		asked, hold = nil, interrupt
		e.sites.Override = func(w http.ResponseWriter, r *http.Request) bool {
			user, ok := strings.CutPrefix(r.URL.Path, "/api/games/user/")
			if !ok {
				return false
			}
			mu.Lock()
			asked = append(asked, user)
			// The first player's second turn: every player has saved one slice.
			wait := hold && !held && user == users[0] && len(asked) == len(users)+1
			held = held || wait
			mu.Unlock()
			if wait {
				close(entered)
				<-r.Context().Done()
				return true
			}
			w.Write(bytes.ReplaceAll(export, []byte(me), []byte(user)))
			return true
		}
		ctx, cancel := context.WithCancel(context.Background())
		e.im = e.newImporter(ctx, "", 0)
		for _, u := range users { // before the worker, so that the turns are known
			e.signIn(t, u)
			if !e.im.Start(u) {
				t.Fatal("refused")
			}
		}
		stop := e.work(t, cancel)
		if interrupt {
			<-entered
			stop()
			want := []string{"zzfx_c lichess 1", "zzfx_a lichess 1", "zzfx_b lichess 1"}
			if got := e.jobs(t); !slices.Equal(got, want) {
				t.Errorf("stored after shutdown = %v, want %v", got, want)
			}
			mu.Lock()
			asked, hold = nil, false
			mu.Unlock()
			e.boot(t, "")
		}
		for _, u := range users {
			e.wait(t, u)
		}
		if got := e.jobs(t); len(got) != 0 {
			t.Errorf("finished imports left %v", got)
		}
		if strings.Contains(e.logs.String(), "zzfx") {
			t.Errorf("the log names a player:\n%s", e.logs)
		}
		games = e.strings(t, `SELECT (to_jsonb(g))::text FROM games g ORDER BY user_id, site, game_id, color`)
		mu.Lock()
		defer mu.Unlock()
		return games, slices.Clone(asked)
	}
	want, _ := run(false)
	got, order := run(true)
	if len(want) == 0 || !reflect.DeepEqual(got, want) {
		t.Errorf("after a restart %d games are stored, uninterrupted %d, or they differ", len(got), len(want))
	}
	if want := slices.Concat(users, users); !slices.Equal(order, want) { // two turns each
		t.Errorf("restored order = %v, want %v", order, want)
	}
}

func TestFailedImportsLeaveNoJob(t *testing.T) {
	e := restartable(t)
	e.block(func(path string) bool { return strings.HasSuffix(path, "/slow") })
	ctx, cancel := context.WithCancel(context.Background())
	e.im = e.newImporter(ctx, "", time.Second)
	e.work(t, cancel)
	for _, u := range []string{"zzfx_gone", "slow"} { // a 404, and past its time limit
		e.signIn(t, u)
		if s := e.run(t, u); s.Err["lichess"] == "" {
			t.Errorf("%s did not fail", u)
		}
	}
	if got := e.jobs(t); len(got) != 0 {
		t.Errorf("failed imports left %v", got)
	}
}

func TestInterruptedImportIsGivenUp(t *testing.T) {
	e := restartable(t)
	entered := e.block(func(path string) bool { return path == exportPath })
	e.signIn(t, me)
	for attempt := 1; attempt <= 3; attempt++ {
		stop := e.boot(t, "")
		if attempt == 1 {
			e.im.Start(me)
		}
		<-entered
		stop()
	}
	if got, want := e.jobs(t), []string{me + " lichess 3"}; !slices.Equal(got, want) {
		t.Fatalf("stored = %v, want %v", got, want)
	}

	e.sites.Override = nil
	before := len(e.sites.Paths())
	e.signIn(t, "zzfx_gone")
	e.storeJob(t, "zzfx_gone", "lichess", 0) // runs after anything restored before it
	stop := e.boot(t, "")
	e.wait(t, "zzfx_gone")
	if s := e.im.Status(me); s.State != importer.None {
		t.Errorf("the given-up import is %v", s.State)
	}
	if got := e.sites.Paths()[before:]; slices.Contains(got, "GET "+exportPath) {
		t.Errorf("a fourth attempt ran: %v", got)
	}
	if got := e.jobs(t); len(got) != 0 {
		t.Errorf("stored = %v, want none", got)
	}
	if s := e.run(t, me); len(s.Err) != 0 || e.rows(t)["lichess"] != 4 {
		t.Errorf("a new sign-in after giving up: %+v, rows %v", s, e.rows(t))
	}
	stop()
}

func TestRestoreChecksTheOwnerAndJoinsANewStart(t *testing.T) {
	for _, tc := range []struct {
		name, owner        string
		start              bool // a Start before Run has restored
		lichess, chesscom  int
		lichessExportCalls int
	}{
		{"not the owner: Chess.com is dropped", "someone_else", false, 4, 0, 2},
		{"the owner: both sites", me, false, 4, 8, 2},
		{"a Start first: each site once", me, true, 4, 8, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := restartable(t)
			e.signIn(t, me)
			e.storeJob(t, me, "lichess", 2)
			e.storeJob(t, me, "chesscom", 0)
			ctx, cancel := context.WithCancel(context.Background())
			e.im = e.newImporter(ctx, tc.owner, 0)
			if tc.start && !e.im.Start(me, "lichess") {
				t.Fatal("refused")
			}
			e.work(t, cancel)
			if s := e.wait(t, me); len(s.Err) != 0 {
				t.Fatalf("status = %+v", s)
			}
			if got := e.rows(t); got["lichess"] != tc.lichess || got["chesscom"] != tc.chesscom {
				t.Errorf("rows = %v", got)
			}
			lichess := 0
			for _, p := range e.sites.Paths() {
				if p == "GET "+exportPath {
					lichess++
				}
				if tc.chesscom == 0 && strings.Contains(p, "/pub/player/") {
					t.Errorf("a non-owner's stored job reached Chess.com: %s", p)
				}
			}
			if lichess != tc.lichessExportCalls { // one import: a slice, then one that does not advance
				t.Errorf("%d export requests, want %d", lichess, tc.lichessExportCalls)
			}
			if got := e.jobs(t); len(got) != 0 {
				t.Errorf("stored = %v, want none", got)
			}
		})
	}
}

func TestDeletedUserIsNotRestored(t *testing.T) {
	e := restartable(t)
	entered := e.block(func(path string) bool { return strings.HasSuffix(path, "/slow") })
	stop := e.boot(t, "")
	e.signIn(t, "slow")
	e.signIn(t, me)
	e.im.Start("slow")
	<-entered
	e.im.Start(me) // waiting
	for _, u := range []string{me, "slow"} {
		if err := e.store.DeleteUser(context.Background(), u); err != nil {
			t.Fatal(err)
		}
		e.im.Cancel(u)
	}
	stop()
	if got := e.jobs(t); len(got) != 0 {
		t.Fatalf("stored = %v after deleting both users", got)
	}
	before := len(e.sites.Paths())
	e.boot(t, "")
	e.signIn(t, "zzfx_gone")
	e.run(t, "zzfx_gone")
	if got := e.sites.Paths()[before:]; len(got) != 1 {
		t.Errorf("requests after the restart = %v, want only the new player's", got)
	}
}

func TestFullQueueStoresNothingExtra(t *testing.T) {
	e := restartable(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.im = e.newImporter(ctx, "", 0) // no worker, so the queue only fills
	for i := range 100 {
		u := fmt.Sprintf("zzfx_%03d", i)
		e.signIn(t, u)
		if !e.im.Start(u) {
			t.Fatalf("refused at %d", i)
		}
	}
	e.signIn(t, me)
	if e.im.Start(me) {
		t.Fatal("the 101st player was queued")
	}
	if s := e.im.Status(me); s.State != importer.None {
		t.Errorf("the turned-away player is %v", s.State)
	}
	if got := e.strings(t, `SELECT user_id FROM import_jobs`); len(got) != 100 || slices.Contains(got, me) {
		t.Errorf("%d jobs stored, turned-away player among them: %v", len(got), slices.Contains(got, me))
	}

	// A restart with more stored than the queue holds keeps the rest.
	e.storeJob(t, me, "lichess", 0)
	entered := e.block(func(string) bool { return true })
	stop := e.boot(t, "")
	<-entered
	stop()
	if !strings.Contains(e.logs.String(), "restored=100 sites_given_up=0 left_stored=1") {
		t.Errorf("log:\n%s", e.logs)
	}
	if got := e.jobs(t); len(got) != 101 {
		t.Errorf("%d jobs stored, want 101", len(got))
	}
}

func TestImportsRunWithoutTheJobTable(t *testing.T) {
	e := restartable(t)
	if _, err := e.db.Exec(context.Background(), `DROP TABLE import_jobs`); err != nil {
		t.Fatal(err)
	}
	e.boot(t, "")
	e.signIn(t, me)
	if s := e.run(t, me); len(s.Err) != 0 || e.rows(t)["lichess"] != 4 {
		t.Errorf("status = %+v, rows = %v", s, e.rows(t))
	}
	for _, line := range []string{"stored imports not read", "import job not stored"} {
		if !strings.Contains(e.logs.String(), line) {
			t.Errorf("no %q in the log:\n%s", line, e.logs)
		}
	}
}
