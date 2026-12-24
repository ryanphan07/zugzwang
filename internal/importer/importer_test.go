package importer_test

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ryanphan07/zugzwang/internal/importer"
	"github.com/ryanphan07/zugzwang/internal/importer/importertest"
	"github.com/ryanphan07/zugzwang/internal/sources"
	"github.com/ryanphan07/zugzwang/internal/store"
	"github.com/ryanphan07/zugzwang/internal/store/storetest"
	"github.com/ryanphan07/zugzwang/internal/testflag"
)

const me = importertest.Player

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type env struct {
	im    *importer.Importer
	store *store.Store
	db    *pgx.Conn
	sites *importertest.Sites
	dir   string
	logs  *syncBuffer
}

func setup(t *testing.T, owner string) *env {
	t.Helper()
	e := &env{sites: importertest.New(t), dir: t.TempDir(), logs: &syncBuffer{}}
	e.store, e.db = storetest.New(t)
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(e.logs, nil)))
	ctx, cancel := context.WithCancel(context.Background())
	e.im = importer.New(ctx, importer.Options{
		Store: e.store, DataDir: e.dir, Salt: testflag.Salt, Owner: owner, OwnerChessCom: me,
		Client:     sources.New("dev@zugzwang.test").WithSleep(func(context.Context, time.Duration) error { return nil }),
		LichessURL: e.sites.URL, ChessComURL: e.sites.URL,
		Now: func() time.Time { return time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC) },
	})
	done := make(chan error, 1)
	go func() { done <- e.im.Run() }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
		slog.SetDefault(old)
	})
	return e
}

func (e *env) signIn(t *testing.T, user string) {
	t.Helper()
	if _, err := e.store.SignIn(context.Background(), user, []byte("t"), []byte("s-"+user), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
}

func (e *env) run(t *testing.T, user string) importer.Status {
	t.Helper()
	if !e.im.Start(user) {
		t.Fatal("the queue is full")
	}
	return e.wait(t, user)
}

func (e *env) wait(t *testing.T, user string) importer.Status {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if s := e.im.Status(user); s.State == importer.Finished {
			return s
		}
	}
	t.Fatal("the import did not finish")
	return importer.Status{}
}

func (e *env) rows(t *testing.T) map[string]int {
	t.Helper()
	got := map[string]int{}
	rows, err := e.db.Query(context.Background(), `SELECT site, count(*) FROM games GROUP BY site`)
	if err != nil {
		t.Fatal(err)
	}
	var site string
	var n int
	if _, err := pgx.ForEachRow(rows, []any{&site, &n}, func() error { got[site] = n; return nil }); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestOwnerImportsBothSitesOnce(t *testing.T) {
	e := setup(t, "ZZFX_Me") // ZZ_LICHESS_USER is written with capitals; Lichess's id is not
	e.signIn(t, me)
	if s := e.run(t, me); len(s.Err) != 0 || s.Bytes == 0 {
		t.Fatalf("status = %+v", s)
	}
	first := e.rows(t)
	// The committed parity inputs hold the same two histories.
	if first["lichess"] != 4 || first["chesscom"] != 8 {
		t.Errorf("rows = %v, want 4 lichess and 8 chesscom", first)
	}
	for _, site := range []string{"lichess", "chesscom"} {
		cells, _, err := e.store.Profile(context.Background(), me, site)
		if err != nil || len(cells) != 16 {
			t.Errorf("%s profile has %d cells, %v; want 16", site, len(cells), err)
		}
		games := 0
		for _, c := range cells {
			games += c.Games
		}
		if games == 0 {
			t.Errorf("%s cells hold no games: the player key does not match", site)
		}
	}

	if s := e.run(t, me); len(s.Err) != 0 {
		t.Fatalf("second import: %+v", s)
	}
	if again := e.rows(t); again["lichess"] != first["lichess"] || again["chesscom"] != first["chesscom"] {
		t.Errorf("a re-import changed the rows from %v to %v", first, again)
	}
	if left, _ := filepath.Glob(filepath.Join(e.dir, "imports", "*")); len(left) != 0 {
		t.Errorf("downloads left on disk: %v", left)
	}
	if strings.Contains(strings.ToLower(e.logs.String()), "zzfx") {
		t.Errorf("the log names a player:\n%s", e.logs)
	}
}

func TestOthersNeverReachChessCom(t *testing.T) {
	e := setup(t, "someone_else")
	e.signIn(t, me)
	if s := e.run(t, me); len(s.Err) != 0 {
		t.Fatalf("status = %+v", s)
	}
	if n := e.rows(t)["chesscom"]; n != 0 {
		t.Errorf("%d chesscom rows for a non-owner", n)
	}
	for _, p := range e.sites.Paths() {
		if strings.Contains(p, "/pub/player/") {
			t.Errorf("a non-owner's import asked Chess.com for %s", p)
		}
	}
}

func TestFailureAndEmptyHistory(t *testing.T) {
	e := setup(t, "")
	e.sites.Override = func(w http.ResponseWriter, r *http.Request) bool {
		return strings.HasSuffix(r.URL.Path, "/newcomer") // 200 with no games
	}
	e.signIn(t, "newcomer")
	if s := e.run(t, "newcomer"); len(s.Err) != 0 {
		t.Errorf("a player with no games failed: %v", s.Err)
	}
	if cells, _, err := e.store.Profile(context.Background(), "newcomer", "lichess"); err != nil || len(cells) != 16 {
		t.Errorf("empty profile has %d cells, %v", len(cells), err)
	}

	e.signIn(t, "zzfx_gone") // the fake answers 404, whose error quotes the URL
	if s := e.run(t, "zzfx_gone"); s.Err["lichess"] == "" {
		t.Error("a 404 was not reported")
	}
	if logs := e.logs.String(); strings.Contains(logs, "zzfx_gone") || !strings.Contains(logs, "status 404") {
		t.Errorf("log:\n%s", logs)
	}
}

func TestOneAtATimeAndCancel(t *testing.T) {
	e := setup(t, "")
	entered, release := make(chan struct{}, 2), make(chan struct{})
	e.sites.Override = func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.Contains(r.URL.Path, "/slow") {
			return false
		}
		entered <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
		}
		return true
	}
	e.signIn(t, "slow")
	e.signIn(t, me)
	e.im.Start("slow")
	<-entered
	e.im.Start("slow") // already running: not queued again
	e.im.Start(me)
	if s := e.im.Status(me); s.State != importer.Queued {
		t.Errorf("the second player is %v while the first runs, want queued", s.State)
	}
	if err := e.store.DeleteUser(context.Background(), "slow"); err != nil {
		t.Fatal(err)
	}
	e.im.Cancel("slow")
	if s := e.im.Status("slow"); s.State != importer.None {
		t.Errorf("after Cancel the import is %v", s.State)
	}
	e.wait(t, me) // the worker moved on without release
	close(release)
	if len(entered) != 0 {
		t.Error("the running import was started twice")
	}
	if n := e.rows(t)["lichess"]; n != 4 {
		t.Errorf("%d rows, want only the second player's 4", n)
	}
}

func TestOldDownloadsAreCleared(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "imports", "job-crashed", "raw.pgn")
	if err := os.MkdirAll(filepath.Dir(old), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, []byte("names"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := importer.New(ctx, importer.Options{DataDir: dir}).Run(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("a crashed import's download is still there (%v)", err)
	}
}

func TestStartNamedSitesImportsOnlyThem(t *testing.T) {
	e := setup(t, "ZZFX_Me")
	e.signIn(t, me)
	if !e.im.Start(me, "chesscom") {
		t.Fatal("the owner could not start a Chess.com import")
	}
	if s := e.wait(t, me); len(s.Err) != 0 {
		t.Fatalf("status = %+v", s)
	}
	for _, p := range e.sites.Paths() {
		if strings.Contains(p, "/api/games/") {
			t.Errorf("a Chess.com retry called Lichess: %s", p)
		}
	}
	if got := e.rows(t); got["chesscom"] != 8 || got["lichess"] != 0 {
		t.Errorf("rows = %v, want 8 chesscom only", got)
	}

	before := len(e.sites.Paths())
	if !e.im.Start(me, "lichess") {
		t.Fatal("the lichess retry was refused")
	}
	for deadline := time.Now().Add(20 * time.Second); e.rows(t)["lichess"] == 0 && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
	}
	for _, p := range e.sites.Paths()[before:] {
		if strings.Contains(p, "/pub/player/") {
			t.Errorf("a Lichess retry called Chess.com: %s", p)
		}
	}
}

func TestNonOwnerCannotStartChessCom(t *testing.T) {
	e := setup(t, "someone_else")
	e.signIn(t, me)
	if e.im.Start(me, "chesscom") {
		t.Error("a non-owner started a Chess.com import")
	}
	if e.im.Start(me, "elsewhere") {
		t.Error("an unknown site was accepted")
	}
	if s := e.im.Status(me); s.State != importer.None || len(e.sites.Paths()) != 0 {
		t.Errorf("a refused Start left state %v and calls %v", s.State, e.sites.Paths())
	}
}

// The metrics page's numbers: who waits, who runs, how long nothing has moved
// and how many imports failed.
func TestStats(t *testing.T) {
	e := setup(t, "")
	entered, release := make(chan struct{}, 2), make(chan struct{})
	e.sites.Override = func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.Contains(r.URL.Path, "/slow") {
			return false
		}
		select {
		case entered <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusNotFound) // a 5xx would be retried after 5 s and 15 s
		return true
	}
	if s := e.im.Stats(); s != (importer.Stats{}) {
		t.Errorf("before any import: %+v", s)
	}
	e.signIn(t, "slow")
	e.signIn(t, me)
	e.im.Start("slow")
	<-entered
	e.im.Start(me)
	before := e.im.Stats()
	time.Sleep(20 * time.Millisecond)
	s := e.im.Stats()
	if s.Waiting != 1 || s.Running != 1 || s.Failed != 0 {
		t.Errorf("with one running and one behind it: %+v", s)
	}
	if s.Idle < before.Idle+20*time.Millisecond {
		t.Errorf("idle went from %s to %s while nothing moved", before.Idle, s.Idle)
	}
	close(release)
	e.wait(t, me)
	if s := e.im.Stats(); s != (importer.Stats{Failed: 1}) {
		t.Errorf("after both ended, one in an error: %+v", s)
	}
}
