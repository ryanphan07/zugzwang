package importer_test

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ryanphan07/zugzwang/internal/auth"
	"github.com/ryanphan07/zugzwang/internal/importer"
	"github.com/ryanphan07/zugzwang/internal/importer/importertest"
	"github.com/ryanphan07/zugzwang/internal/sources"
	"github.com/ryanphan07/zugzwang/internal/store/storetest"
	"github.com/ryanphan07/zugzwang/internal/testflag"
)

const secret = "lio_synthetic-token"

type request struct{ path, authorization string }

type requestLog struct {
	mu   sync.Mutex
	seen []request
}

// add records a request and returns how many came before it.
func (l *requestLog) add(r *http.Request) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.seen = append(l.seen, request{r.URL.Path + "?" + r.URL.RawQuery, r.Header.Get("Authorization")})
	return len(l.seen) - 1
}

func (l *requestLog) all() []request {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]request(nil), l.seen...)
}

// tokenSetup is an importer that can open tokens, with me signed in and sealed
// stored as the token. answer may answer the n-th request itself.
func tokenSetup(t *testing.T, owner string, answer func(n int, w http.ResponseWriter, r *http.Request) bool, sealed func(*auth.Sealer) []byte) (*env, *requestLog) {
	t.Helper()
	sealer, err := auth.NewSealer(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	e := &env{sites: importertest.New(t), dir: t.TempDir(), logs: &syncBuffer{}}
	log := &requestLog{}
	e.sites.Override = func(w http.ResponseWriter, r *http.Request) bool {
		n := log.add(r)
		return answer != nil && answer(n, w, r)
	}
	e.store, e.db = storetest.New(t)
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(e.logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if _, err := e.store.SignIn(context.Background(), me, sealed(sealer), []byte("s"), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	e.im = importer.New(ctx, importer.Options{
		Store: e.store, DataDir: e.dir, Salt: testflag.Salt, Owner: owner, OwnerChessCom: me, Sealer: sealer,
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
		if logs := e.logs.String(); strings.Contains(logs, secret) || strings.Contains(strings.ToLower(logs), "zzfx") {
			t.Errorf("the log holds a token or a name:\n%s", logs)
		}
	})
	return e, log
}

func sealedFor(user string) func(*auth.Sealer) []byte {
	return func(s *auth.Sealer) []byte { return s.Seal([]byte(secret), user) }
}

func isExport(path string) bool { return strings.HasPrefix(path, "/api/games/user/") }

func TestImportUsesThePlayersToken(t *testing.T) {
	e, log := tokenSetup(t, me, nil, sealedFor(me))
	if s := e.run(t, me); len(s.Err) != 0 {
		t.Fatalf("status = %+v\n%s", s, e.logs)
	}
	exports, chesscom := 0, 0
	for _, r := range log.all() {
		want := ""
		if isExport(r.path) {
			want = "Bearer " + secret
			exports++
		} else {
			chesscom++
		}
		if r.authorization != want {
			t.Errorf("%s had Authorization %q, want %q", r.path, r.authorization, want)
		}
	}
	if exports == 0 || chesscom == 0 {
		t.Errorf("%d export and %d Chess.com requests, want some of both", exports, chesscom)
	}
	logs := e.logs.String()
	for _, want := range []string{"authorized=true", "authorized=false"} { // Lichess, Chess.com
		if !strings.Contains(logs, want) {
			t.Errorf("no %s in the log:\n%s", want, logs)
		}
	}
}

func TestUnopenableTokenImportsAnonymously(t *testing.T) {
	e, log := tokenSetup(t, "", nil, sealedFor("someone_else")) // sealed for another row
	if s := e.run(t, me); len(s.Err) != 0 {
		t.Fatalf("status = %+v\n%s", s, e.logs)
	}
	for _, r := range log.all() {
		if r.authorization != "" {
			t.Errorf("%s had Authorization", r.path)
		}
	}
	if e.rows(t)["lichess"] != 4 || !strings.Contains(e.logs.String(), "not usable") || !strings.Contains(e.logs.String(), "authorized=false") {
		t.Errorf("rows = %v, log:\n%s", e.rows(t), e.logs)
	}
}

func TestRefusedTokenRetriesTheSliceAnonymously(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			e, log := tokenSetup(t, "", func(_ int, w http.ResponseWriter, r *http.Request) bool {
				if r.Header.Get("Authorization") == "" {
					return false
				}
				w.WriteHeader(status)
				return true
			}, sealedFor(me))
			if err := e.store.SetFollowing(context.Background(), me, true); err != nil {
				t.Fatal(err)
			}
			if s := e.run(t, me); len(s.Err) != 0 {
				t.Fatalf("status = %+v\n%s", s, e.logs)
			}
			seen := log.all()
			if len(seen) < 2 || seen[0].path != seen[1].path || seen[0].authorization == "" {
				t.Fatalf("requests = %+v, want the first slice again", seen)
			}
			for _, r := range seen[1:] { // dropped for the rest of the import
				if r.authorization != "" {
					t.Errorf("%s still had Authorization", r.path)
				}
			}
			if cells, _, err := e.store.Profile(context.Background(), me, "lichess"); err != nil || len(cells) != 16 {
				t.Errorf("profile has %d cells, %v", len(cells), err)
			}
			if on, err := e.store.Following(context.Background(), me); err != nil || !on {
				t.Errorf("following = %v, %v; want unchanged", on, err)
			}
			if n := strings.Count(e.logs.String(), "level=WARN"); n != 1 {
				t.Errorf("%d warnings, want 1:\n%s", n, e.logs)
			}
		})
	}
}

func TestRetryAfter429KeepsTheToken(t *testing.T) {
	e, log := tokenSetup(t, "", func(n int, w http.ResponseWriter, _ *http.Request) bool {
		if n != 0 {
			return false
		}
		w.WriteHeader(http.StatusTooManyRequests)
		return true
	}, sealedFor(me))
	if s := e.run(t, me); len(s.Err) != 0 {
		t.Fatalf("status = %+v\n%s", s, e.logs)
	}
	seen := log.all()
	if len(seen) < 2 || seen[0] != seen[1] || seen[1].authorization != "Bearer "+secret {
		t.Errorf("requests = %+v, want the same one twice with the token", seen)
	}
}

func TestWaitingImportsSayHowManyAreAhead(t *testing.T) {
	e := setup(t, "")
	release := map[string]chan struct{}{"first": make(chan struct{}), "second": make(chan struct{})}
	entered := make(chan string, 10)
	e.sites.Override = func(w http.ResponseWriter, r *http.Request) bool {
		user := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		if gate := release[user]; gate != nil {
			entered <- user
			select {
			case <-gate:
			case <-r.Context().Done():
			}
		}
		return true // no games
	}
	for _, u := range []string{"first", "second", "third"} {
		e.signIn(t, u)
		if !e.im.Start(u) {
			t.Fatal("the queue is full")
		}
	}
	check := func(want map[string]int) {
		t.Helper()
		for u, n := range want {
			if got := e.im.Status(u).Ahead; got != n {
				t.Errorf("%s has %d ahead, want %d", u, got, n)
			}
		}
	}
	<-entered
	check(map[string]int{"first": 0, "second": 1, "third": 2})
	close(release["first"])
	<-entered // the second is running
	check(map[string]int{"first": 0, "second": 0, "third": 1})
	close(release["second"])
	e.wait(t, "third")
}
