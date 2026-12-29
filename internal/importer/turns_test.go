package importer_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ryanphan07/zugzwang/internal/importer"
)

const (
	long  = "zzfx_long"
	short = "zzfx_short"
	third = "zzfx_third"
)

// turnsLichess serves several players' exports, at most page games each time,
// and records whose request came when.
type turnsLichess struct {
	page  int
	games map[string][]fakeGame // in start order
	// before runs ahead of the answer to a player's nth request, counting from
	// 1. It returns true if it has answered.
	before func(user string, nth int, w http.ResponseWriter, r *http.Request) bool

	mu    sync.Mutex
	order []string
}

func (f *turnsLichess) serve(w http.ResponseWriter, r *http.Request) bool {
	user, ok := strings.CutPrefix(r.URL.Path, "/api/games/user/")
	if !ok {
		return false
	}
	f.mu.Lock()
	f.order = append(f.order, user)
	nth := count(f.order, user)
	f.mu.Unlock()
	if f.before != nil && f.before(user, nth, w, r) {
		return true
	}
	since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	sent := 0
	for i, g := range f.games[user] {
		if g.start.UnixMilli() >= since && sent < f.page {
			io.WriteString(w, strings.ReplaceAll(g.pgn(i), me, user))
			sent++
		}
	}
	return true
}

func (f *turnsLichess) asked() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.order)
}

func count(order []string, user string) (n int) {
	for _, u := range order {
		if u == user {
			n++
		}
	}
	return n
}

// gate holds one request until it is opened or its caller goes away.
type gate struct{ entered, open chan struct{} }

func newGate() gate { return gate{make(chan struct{}), make(chan struct{})} }

func (g gate) hold(r *http.Request) {
	close(g.entered)
	select {
	case <-g.open:
	case <-r.Context().Done():
	}
}

func (g gate) wait(t *testing.T) {
	t.Helper()
	select {
	case <-g.entered:
	case <-time.After(20 * time.Second):
		t.Fatal("the held request never came")
	}
}

// turnsEnv is a restartable env whose Lichess is a turnsLichess.
func turnsEnv(t *testing.T, games map[string][]fakeGame) (*env, *turnsLichess) {
	t.Helper()
	e := restartable(t)
	f := &turnsLichess{page: 10, games: games}
	e.sites.Override = f.serve
	return e, f
}

func (e *env) startAll(t *testing.T, users ...string) {
	t.Helper()
	for _, u := range users {
		e.signIn(t, u)
		if !e.im.Start(u) {
			t.Fatalf("%s was refused", u)
		}
	}
}

// userRows is everything stored about one player's games and profile, without
// the time the profile was computed.
func (e *env) userRows(t *testing.T, user string) (games, cells []string) {
	t.Helper()
	return e.strings(t, `SELECT row_to_json(g)::text FROM games g WHERE user_id = '`+user+`' ORDER BY site, game_id, color`),
		e.strings(t, `SELECT concat_ws('|', site, speed_class, dimension, band, games, mean, variance) FROM profiles WHERE user_id = '`+user+`' ORDER BY 1`)
}

func TestShortImportDoesNotWaitForALongOne(t *testing.T) {
	histories := map[string][]fakeGame{long: games(0, 200), short: games(0, 15)}
	e, f := turnsEnv(t, histories)
	first := newGate()
	var mu sync.Mutex
	early := 0 // the long import's requests while the short profile is not ready
	f.before = func(user string, nth int, _ http.ResponseWriter, r *http.Request) bool {
		if user == long && nth == 1 {
			first.hold(r) // until the short import is in line
		}
		if user == long && e.im.Status(short).State != importer.Finished {
			mu.Lock()
			early++
			mu.Unlock()
		}
		return false
	}
	e.boot(t, "")
	e.startAll(t, long)
	first.wait(t)
	e.startAll(t, short)
	close(first.open)
	for _, u := range []string{short, long} {
		if s := e.wait(t, u); len(s.Err) != 0 {
			t.Fatalf("%s: %+v\n%s", u, s, e.logs)
		}
	}

	order := f.asked()
	shorts, longs := count(order, short), count(order, long)
	t.Logf("%d of the long import's %d requests were served before the short profile was ready; the short one made %d", early, longs, shorts)
	if early > shorts+1 {
		t.Errorf("%d of the long import's requests came before the short profile, want at most %d", early, shorts+1)
	}
	if order[len(order)-1] != long || longs < 3*shorts {
		t.Errorf("order = %v, want a much longer import that ends last", order)
	}

	for u, gs := range histories {
		alone, _ := turnsEnv(t, map[string][]fakeGame{u: gs})
		alone.boot(t, "")
		alone.signIn(t, u)
		alone.run(t, u)
		wantGames, wantCells := alone.userRows(t, u)
		gotGames, gotCells := e.userRows(t, u)
		if len(wantGames) != 2*len(gs) || !reflect.DeepEqual(gotGames, wantGames) {
			t.Errorf("%s: %d rows with turns, %d alone, or they differ", u, len(gotGames), len(wantGames))
		}
		if len(wantCells) != 16 || !reflect.DeepEqual(gotCells, wantCells) {
			t.Errorf("%s: profile cells differ:\n%q\n%q", u, gotCells, wantCells)
		}
	}
}

// betweenTurns boots an importer and returns when the long import has had its
// first turn and is back in line, while the short one's first request is held.
func betweenTurns(t *testing.T) (e *env, f *turnsLichess, stop func(), held gate) {
	t.Helper()
	e, f = turnsEnv(t, map[string][]fakeGame{long: games(0, 60), short: games(0, 15)})
	first := newGate()
	held = newGate()
	f.before = func(user string, nth int, _ http.ResponseWriter, r *http.Request) bool {
		if user == long && nth == 1 {
			first.hold(r)
		}
		if user == short && nth == 1 {
			held.hold(r)
		}
		return false
	}
	stop = e.boot(t, "")
	e.startAll(t, long)
	first.wait(t)
	e.startAll(t, short)
	close(first.open)
	held.wait(t)
	return e, f, stop, held
}

func TestStatusBetweenTurns(t *testing.T) {
	e, _, _, held := betweenTurns(t)
	if s := e.im.Status(long); s.State != importer.Running || !strings.HasSuffix(s.Step, "taking turns with other players") || s.Bytes == 0 {
		t.Errorf("between turns the import is %+v", s)
	}
	if s := e.im.Stats(); s.Running != 2 || s.Waiting != 0 {
		t.Errorf("stats = %+v, want 2 started imports", s)
	}
	e.startAll(t, third)
	if n := e.im.Status(third).Ahead; n != 2 { // the one in work and the one between turns
		t.Errorf("%d ahead, want 2", n)
	}
	close(held.open)
	for _, u := range []string{long, short, third} {
		e.wait(t, u)
	}
	if logs := e.logs.String(); strings.Count(logs, " waited=") != 3 || strings.Contains(logs, "zzfx") {
		t.Errorf("log:\n%s", logs)
	}
}

func TestCancelBetweenTurns(t *testing.T) {
	e, f, _, held := betweenTurns(t)
	if err := e.store.DeleteUser(context.Background(), long); err != nil {
		t.Fatal(err)
	}
	e.im.Cancel(long)
	if s := e.im.Status(long); s.State != importer.None {
		t.Errorf("after Cancel the import is %v", s.State)
	}
	close(held.open)
	if s := e.wait(t, short); len(s.Err) != 0 {
		t.Fatalf("status = %+v\n%s", s, e.logs)
	}
	// An import started after both ended shows that the worker is past the other.
	e.signIn(t, third)
	e.run(t, third)
	if n := count(f.asked(), long); n != 1 {
		t.Errorf("the cancelled import made %d requests, want only its first", n)
	}
	if games, _ := e.userRows(t, long); len(games) != 0 {
		t.Errorf("the deleted player has %d rows", len(games))
	}
	if !strings.Contains(e.logs.String(), "import cancelled") {
		t.Errorf("no cancelled import in the log:\n%s", e.logs)
	}
}

func TestStopBetweenTurnsResumes(t *testing.T) {
	e, f, stop, _ := betweenTurns(t)
	stop()
	if got, want := e.jobs(t), []string{long + " lichess 1", short + " lichess 1"}; !slices.Equal(got, want) {
		t.Fatalf("stored after the stop = %v, want %v", got, want)
	}
	f.before = nil
	e.boot(t, "")
	for u, games := range f.games {
		if s := e.wait(t, u); len(s.Err) != 0 {
			t.Errorf("%s: %+v", u, s)
		}
		if rows, cells := e.userRows(t, u); len(rows) != 2*len(games) || len(cells) != 16 {
			t.Errorf("%s has %d rows and %d cells, want %d and 16", u, len(rows), len(cells), 2*len(games))
		}
	}
	if got := e.jobs(t); len(got) != 0 {
		t.Errorf("finished imports left %v", got)
	}
}

func TestOnlyOwnTurnsCountTowardsTheLimit(t *testing.T) {
	const limit = 4 * time.Second // the long import's own turns take well under a quarter of it
	e, f := turnsEnv(t, map[string][]fakeGame{long: games(0, 15), short: games(0, 60), third: games(0, 60)})
	var began time.Time
	f.before = func(user string, nth int, _ http.ResponseWriter, r *http.Request) bool {
		if user == long {
			if nth == 1 {
				began = time.Now()
			}
			return false
		}
		select { // each turn is within the limit, two are not
		case <-time.After(limit * 6 / 10):
		case <-r.Context().Done():
		}
		return false
	}
	ctx, cancel := context.WithCancel(context.Background())
	e.im = e.newImporter(ctx, "", limit)
	for _, u := range []string{long, short, third} { // before the worker, so they are in line together
		e.startAll(t, u)
	}
	e.work(t, cancel)
	if s := e.wait(t, long); len(s.Err) != 0 {
		t.Errorf("an import that only waited failed: %+v\n%s", s, e.logs)
	}
	if took := time.Since(began); took <= limit {
		t.Errorf("the import took %s, within the limit of %s, so this test proves nothing", took, limit)
	}
	for _, u := range []string{short, third} {
		if s := e.wait(t, u); !strings.Contains(s.Err["lichess"], "took too long") {
			t.Errorf("%s: %+v, want the time limit's message", u, s)
		}
		if n := count(f.asked(), u); n != 2 {
			t.Errorf("%s made %d requests, want to be stopped in its second turn", u, n)
		}
	}
}

func TestFailedSliceDoesNotStopTheOther(t *testing.T) {
	e, f := turnsEnv(t, map[string][]fakeGame{long: games(0, 60), short: games(0, 60)})
	f.before = func(user string, nth int, w http.ResponseWriter, r *http.Request) bool {
		if user != short || nth != 2 {
			return false
		}
		http.NotFound(w, r)
		return true
	}
	ctx, cancel := context.WithCancel(context.Background())
	e.im = e.newImporter(ctx, "", 0)
	e.startAll(t, long, short)
	e.work(t, cancel)
	if s := e.wait(t, short); s.Err["lichess"] == "" {
		t.Error("the failed slice was not reported")
	}
	if s := e.wait(t, long); len(s.Err) != 0 {
		t.Errorf("the other import: %+v", s)
	}
	if rows, _ := e.userRows(t, long); len(rows) != 120 {
		t.Errorf("the other import stored %d rows, want 120", len(rows))
	}
	if rows, cells := e.userRows(t, short); len(rows) != 20 || len(cells) != 0 {
		t.Errorf("the failed import has %d rows and %d cells, want its first slice's 20 and none", len(rows), len(cells))
	}
	if n := e.im.Stats().Failed; n != 1 {
		t.Errorf("%d failed imports, want 1", n)
	}
}

func TestFullLineTakesBackAStartedImport(t *testing.T) {
	e, f := turnsEnv(t, map[string][]fakeGame{long: games(0, 30)})
	first, second := newGate(), newGate()
	f.before = func(user string, nth int, _ http.ResponseWriter, r *http.Request) bool {
		if user == long && nth == 1 {
			first.hold(r)
		}
		if user == "zzfx_000" && nth == 1 {
			second.hold(r)
		}
		return false
	}
	e.boot(t, "")
	e.startAll(t, long)
	first.wait(t)
	var users []string
	for i := range 100 {
		users = append(users, fmt.Sprintf("zzfx_%03d", i))
	}
	e.startAll(t, users...)
	e.signIn(t, me)
	if e.im.Start(me) {
		t.Error("the 101st waiting player was queued")
	}
	close(first.open)
	second.wait(t) // the long import is back in line behind the other 99
	if n := e.im.Status("zzfx_099").Ahead; n != 99 {
		t.Errorf("the last player has %d ahead, want 99", n)
	}
	if e.im.Start(me) {
		t.Error("a player was queued behind 100 others, one of them started")
	}
	close(second.open)
	for _, u := range append(users, long) {
		if s := e.wait(t, u); len(s.Err) != 0 {
			t.Errorf("%s: %+v", u, s)
		}
	}
	if rows, _ := e.userRows(t, long); len(rows) != 60 {
		t.Errorf("the started import stored %d rows, want 60", len(rows))
	}
}

func TestOwnersSitesTakeSeparateTurns(t *testing.T) {
	e := restartable(t)
	f := &turnsLichess{page: 10}
	var mu sync.Mutex
	var order []string
	e.sites.Override = func(w http.ResponseWriter, r *http.Request) bool {
		who := "other"
		if strings.Contains(r.URL.Path, "/pub/") {
			who = "chesscom"
		} else if r.URL.Path == exportPath {
			who = "lichess"
		}
		mu.Lock()
		if len(order) == 0 || order[len(order)-1] != who {
			order = append(order, who)
		}
		mu.Unlock()
		return who == "other" && f.serve(w, r)
	}
	ctx, cancel := context.WithCancel(context.Background())
	e.im = e.newImporter(ctx, me, 0)
	f.games = map[string][]fakeGame{short: games(0, 60)}
	e.startAll(t, me, short)
	e.work(t, cancel)
	for _, u := range []string{me, short} {
		if s := e.wait(t, u); len(s.Err) != 0 {
			t.Fatalf("%s: %+v\n%s", u, s, e.logs)
		}
	}
	// The committed export ends after its second slice.
	if want := []string{"lichess", "other", "lichess", "other", "chesscom", "other"}; !slices.Equal(order, want) {
		t.Errorf("order = %v, want %v", order, want)
	}
	if _, cells := e.userRows(t, me); len(cells) != 32 {
		t.Errorf("the owner has %d cells, want both sites' 32", len(cells))
	}
}

func TestTokenAcrossTurns(t *testing.T) {
	for _, tc := range []struct {
		name      string
		refusedAt int // the player's request that is answered with 401
		sent      int // of the player's requests, those with the token
	}{
		{"accepted", 0, 100},
		{"refused in the second turn", 2, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &turnsLichess{page: 10, games: map[string][]fakeGame{me: games(0, 50), short: games(0, 50)}}
			first := newGate()
			var mu sync.Mutex
			var tokens []bool
			f.before = func(user string, nth int, w http.ResponseWriter, r *http.Request) bool {
				authorized := r.Header.Get("Authorization") != ""
				if user == short {
					if authorized {
						t.Error("the other player's request carried a token")
					}
					return false
				}
				if nth == 1 {
					first.hold(r)
				}
				mu.Lock()
				tokens = append(tokens, authorized)
				mu.Unlock()
				if nth == tc.refusedAt {
					w.WriteHeader(http.StatusUnauthorized)
					return true
				}
				return false
			}
			e, _ := tokenSetup(t, "", func(_ int, w http.ResponseWriter, r *http.Request) bool { return f.serve(w, r) }, sealedFor(me))
			if !e.im.Start(me) { // signed in by tokenSetup, with the token
				t.Fatal("refused")
			}
			first.wait(t)
			e.startAll(t, short)
			close(first.open)
			for _, u := range []string{me, short} {
				if s := e.wait(t, u); len(s.Err) != 0 {
					t.Fatalf("status = %+v\n%s", s, e.logs)
				}
			}
			want := make([]bool, len(tokens))
			for i := range min(tc.sent, len(want)) {
				want[i] = true
			}
			if len(tokens) < 6 || !slices.Equal(tokens, want) {
				t.Errorf("token sent = %v, want only with the first %d", tokens, tc.sent)
			}
			if order := f.asked(); slices.Index(order, short) > len(order)/2 {
				t.Errorf("order = %v, want the two in turns", order)
			}
			if rows, _ := e.userRows(t, me); len(rows) != 100 {
				t.Errorf("%d rows, want 100", len(rows))
			}
		})
	}
}
