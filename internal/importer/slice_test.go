package importer_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ryanphan07/zugzwang/internal/history"
	"github.com/ryanphan07/zugzwang/internal/importer"
	"github.com/ryanphan07/zugzwang/internal/importer/importertest"
	"github.com/ryanphan07/zugzwang/internal/sources"
	"github.com/ryanphan07/zugzwang/internal/store/storetest"
	"github.com/ryanphan07/zugzwang/internal/testflag"
)

const exportPath = "/api/games/user/" + me

type fakeGame struct {
	id         string
	start      time.Time
	variant    bool // dropped by the parser
	unreadable bool // a parse error
}

// pgn is the game as Lichess would export it. Colours and results follow n, so
// that a long history has losing streaks and wins.
func (g fakeGame) pgn(n int) string {
	white, black, elo, variant := me, "zzfx_op", "1500", "Standard"
	if n%2 == 1 {
		white, black = black, white
	}
	result := []string{"1-0", "1-0", "0-1", "0-1", "0-1", "1/2-1/2", "1-0"}[n%7]
	if g.variant {
		variant = "Antichess"
	}
	if g.unreadable {
		elo = "?"
	}
	return fmt.Sprintf(`[Event "Rated blitz game"]
[Site "https://lichess.org/%s"]
[White "%s"]
[Black "%s"]
[Result "%s"]
[UTCDate "%s"]
[UTCTime "%s"]
[WhiteElo "%s"]
[BlackElo "1490"]
[Variant "%s"]
[TimeControl "180+2"]
[Termination "Normal"]

1. e4 {[%%clk 0:03:00]} 1... e5 {[%%clk 0:03:00]} 2. Nf3 {[%%clk 0:02:50]} 2... Nc6 {[%%clk 0:02:40]} %s

`, g.id, white, black, result, g.start.Format("2006.01.02"), g.start.Format("15:04:05"), elo, variant, result)
}

var epoch = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

// games makes n games numbered from first, ten a day, six minutes apart.
func games(first, n int) []fakeGame {
	out := make([]fakeGame, n)
	for i := range out {
		k := first + i
		out[i] = fakeGame{id: fmt.Sprintf("zz%06d", k), start: epoch.AddDate(0, 0, k/10).Add(time.Duration(k%10) * 6 * time.Minute)}
	}
	return out
}

func ids(gs []fakeGame) []string {
	var out []string
	for _, g := range gs {
		out = append(out, g.id)
	}
	slices.Sort(out)
	return out
}

type exportCall struct {
	query  url.Values
	served []fakeGame
}

// fakeLichess serves one player's export, honouring since, max and sort as
// Lichess documents them. games is in start order.
type fakeLichess struct {
	mu     sync.Mutex
	games  []fakeGame
	calls  []exportCall
	order  []string // "export" and "other", as the server saw them
	failAt int      // answer this export call (counting from 1) with 404
	hold   func(call int)
}

func (f *fakeLichess) serve(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path == "/other" {
		f.mu.Lock()
		f.order = append(f.order, "other")
		f.mu.Unlock()
		return true
	}
	if r.URL.Path != exportPath {
		return false
	}
	q := r.URL.Query()
	f.mu.Lock()
	since, _ := strconv.ParseInt(q.Get("since"), 10, 64)
	var page []fakeGame
	for _, g := range f.games {
		if q.Get("since") == "" || g.start.UnixMilli() >= since {
			page = append(page, g)
		}
	}
	if q.Get("sort") != "dateAsc" {
		slices.Reverse(page)
	}
	if max, err := strconv.Atoi(q.Get("max")); err == nil && max < len(page) {
		page = page[:max]
	}
	call := len(f.calls) + 1
	fail := call == f.failAt
	f.calls = append(f.calls, exportCall{query: q, served: page})
	f.order = append(f.order, "export")
	var body strings.Builder
	for _, g := range page {
		n, _ := strconv.Atoi(strings.TrimPrefix(g.id, "zz"))
		body.WriteString(g.pgn(n))
	}
	hold := f.hold
	f.mu.Unlock()

	if hold != nil {
		hold(call)
	}
	if fail {
		http.NotFound(w, r)
		return true
	}
	io.WriteString(w, body.String())
	return true
}

// set replaces the history and forgets the calls so far.
func (f *fakeLichess) set(gs []fakeGame, failAt int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.games, f.calls, f.order, f.failAt = gs, nil, nil, failAt
}

func (f *fakeLichess) log() []exportCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func (f *fakeLichess) downloaded() (n int) {
	for _, c := range f.log() {
		n += len(c.served)
	}
	return n
}

type sliceEnv struct {
	*env
	fake   *fakeLichess
	client *sources.Client
}

// sliceSetup is setup with a chosen slice size and the fake above, signed in.
func sliceSetup(t *testing.T, sliceGames int, gs []fakeGame) sliceEnv {
	t.Helper()
	e := &env{sites: importertest.New(t), dir: t.TempDir(), logs: &syncBuffer{}}
	fake := &fakeLichess{games: gs}
	e.sites.Override = fake.serve
	e.store, e.db = storetest.New(t)
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(e.logs, nil)))
	ctx, cancel := context.WithCancel(context.Background())
	client := sources.New("dev@zugzwang.test")
	e.im = importer.New(ctx, importer.Options{
		Store: e.store, DataDir: e.dir, Salt: testflag.Salt, Client: client, LichessURL: e.sites.URL, SliceGames: sliceGames,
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
	e.signIn(t, me)
	return sliceEnv{e, fake, client}
}

func (e sliceEnv) ok(t *testing.T) {
	t.Helper()
	if s := e.run(t, me); len(s.Err) != 0 {
		t.Fatalf("status = %+v\n%s", s, e.logs)
	}
}

func (e sliceEnv) strings(t *testing.T, sql string) []string {
	t.Helper()
	rows, err := e.db.Query(context.Background(), sql)
	if err != nil {
		t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func (e sliceEnv) storedIDs(t *testing.T) []string {
	t.Helper()
	return e.strings(t, `SELECT DISTINCT game_id FROM games ORDER BY game_id`)
}

// cells is the stored profile, without the time it was computed.
func (e sliceEnv) cells(t *testing.T) []string {
	t.Helper()
	return e.strings(t, `SELECT concat_ws('|', speed_class, dimension, band, games, mean, variance) FROM profiles ORDER BY 1`)
}

func sinceParam(at time.Time) string { return strconv.FormatInt(at.UnixMilli(), 10) }

func TestSlicedImportMatchesOneSlice(t *testing.T) {
	gs := games(0, 1000)
	const allRows = `SELECT row_to_json(g)::text FROM games g ORDER BY game_id, color`

	whole := sliceSetup(t, 5000, gs)
	whole.ok(t)
	sliced := sliceSetup(t, 0, gs) // the default, 300
	sliced.ok(t)

	calls := sliced.fake.log()
	if len(calls) < 4 || calls[0].query.Get("max") != "300" || calls[0].query.Has("since") {
		t.Fatalf("%d requests, first %v", len(calls), calls[0].query)
	}
	want, got := whole.strings(t, allRows), sliced.strings(t, allRows)
	if len(want) != 2000 || !reflect.DeepEqual(got, want) {
		t.Errorf("sliced import stored %d rows, one slice %d; want the same 2000", len(got), len(want))
	}
	wantCells, gotCells := whole.cells(t), sliced.cells(t)
	if len(wantCells) != 16 || !reflect.DeepEqual(gotCells, wantCells) {
		t.Errorf("profile cells differ:\n%q\n%q", gotCells, wantCells)
	}
	if !strings.Contains(sliced.logs.String(), fmt.Sprintf("slices=%d", len(calls))) {
		t.Errorf("the log does not give %d slices:\n%s", len(calls), sliced.logs)
	}
	if strings.Contains(sliced.logs.String(), "zzfx") {
		t.Errorf("the log names a player:\n%s", sliced.logs)
	}
}

func TestSecondImportReadsOnlyNewGames(t *testing.T) {
	gs := games(0, 1000)
	e := sliceSetup(t, 0, gs)
	e.ok(t)

	// What the importer asked for before slices: the whole history again.
	e.fake.set(gs, 0)
	if _, err := history.Run(context.Background(), e.client, history.Options{
		Site: history.SiteLichess, User: me, AllowedUser: me, DataDir: t.TempDir(), Salt: testflag.Salt, BaseURL: e.sites.URL,
	}); err != nil {
		t.Fatal(err)
	}
	t.Logf("before: %d request(s), %d games downloaded", len(e.fake.log()), e.fake.downloaded())

	e.fake.set(gs, 0)
	e.ok(t)
	calls := e.fake.log()
	t.Logf("after: %d request(s), %d games downloaded", len(calls), e.fake.downloaded())
	if len(calls) > 2 {
		t.Errorf("%d requests with nothing new, want at most 2", len(calls))
	}
	if want := sinceParam(gs[len(gs)-1].start.Add(-24 * time.Hour)); calls[0].query.Get("since") != want {
		t.Errorf("since = %q, want %s", calls[0].query.Get("since"), want)
	}
	if n := e.rows(t)["lichess"]; n != 2000 {
		t.Errorf("%d rows after a second import, want 2000", n)
	}

	e.fake.set(games(0, 1002), 0)
	e.ok(t)
	if n := e.rows(t)["lichess"]; n != 2004 {
		t.Errorf("%d rows after 2 new games, want 2004", n)
	}
}

func TestFailedSliceKeepsEarlierSlices(t *testing.T) {
	old := games(0, 4)
	e := sliceSetup(t, 5, old)
	e.ok(t)
	before := e.cells(t)

	all := games(0, 30)
	e.fake.set(all, 3)
	if s := e.run(t, me); s.Err["lichess"] == "" {
		t.Fatal("the failed slice was not reported")
	}
	calls := e.fake.log()
	if len(calls) != 3 {
		t.Fatalf("%d requests, want 3 with no retry of a 404", len(calls))
	}
	kept := ids(slices.Concat(old, calls[0].served, calls[1].served))
	kept = slices.Compact(kept)
	if got := e.storedIDs(t); len(kept) <= len(old) || !reflect.DeepEqual(got, kept) {
		t.Errorf("stored %v, want the first two slices and the old games %v", got, kept)
	}
	if after := e.cells(t); !reflect.DeepEqual(after, before) {
		t.Errorf("a failed import changed the profile:\n%q\n%q", before, after)
	}

	newest := all[len(kept)-1].start // the history is in start order
	e.fake.set(all, 0)
	e.ok(t)
	if got, want := e.fake.log()[0].query.Get("since"), sinceParam(newest.Add(-24*time.Hour)); got != want {
		t.Errorf("the next import starts at %s, want %s", got, want)
	}
	if got := e.storedIDs(t); !reflect.DeepEqual(got, ids(all)) {
		t.Errorf("stored %d games, want all %d", len(got), len(all))
	}
	if after := e.cells(t); reflect.DeepEqual(after, before) {
		t.Error("the finished import did not recompute the profile")
	}
}

func TestSliceOfDroppedGamesDoesNotEndImport(t *testing.T) {
	gs := games(0, 12)
	for i := 3; i < 9; i++ {
		gs[i].variant = true
	}
	e := sliceSetup(t, 3, gs)
	e.ok(t)
	if got, want := e.storedIDs(t), ids(slices.Concat(gs[:3], gs[9:])); !reflect.DeepEqual(got, want) {
		t.Errorf("stored %v, want %v", got, want)
	}
	onlyDropped := slices.ContainsFunc(e.fake.log(), func(c exportCall) bool {
		return len(c.served) > 0 && !slices.ContainsFunc(c.served, func(g fakeGame) bool { return !g.variant })
	})
	if !onlyDropped {
		t.Error("no slice held only dropped games, so this test proves nothing")
	}
}

func TestSameStartSecondAtASliceEnd(t *testing.T) {
	gs := games(0, 5)
	gs[3].start = gs[2].start // the third game ends the first slice of 3
	e := sliceSetup(t, 3, gs)
	e.ok(t)
	if got := e.storedIDs(t); !reflect.DeepEqual(got, ids(gs)) {
		t.Errorf("stored %v, want %v", got, ids(gs))
	}
	if first := e.fake.log()[0].served; first[len(first)-1].id != gs[2].id {
		t.Fatalf("the first slice ends at %s, not between the two games", first[len(first)-1].id)
	}
}

func TestOtherRequestIsAnsweredBetweenSlices(t *testing.T) {
	e := sliceSetup(t, 3, games(0, 20))
	entered, release := make(chan struct{}), make(chan struct{})
	e.fake.hold = func(call int) {
		if call == 1 {
			close(entered)
			<-release
		}
	}
	if !e.im.Start(me) {
		t.Fatal("the queue is full")
	}
	<-entered // the first slice now holds the one request slot

	answered := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		resp, err := e.client.Get(ctx, e.sites.URL+"/other")
		if err == nil {
			err = resp.Body.Close()
		}
		answered <- err
	}()
	time.Sleep(200 * time.Millisecond) // let it queue for the slot; the import has many slices to spare
	close(release)
	if err := <-answered; err != nil {
		t.Fatal(err)
	}
	if s := e.wait(t, me); len(s.Err) != 0 {
		t.Fatalf("status = %+v", s)
	}
	e.fake.mu.Lock()
	defer e.fake.mu.Unlock()
	lastExport := 0
	for i, what := range e.fake.order {
		if what == "export" {
			lastExport = i
		}
	}
	if other := slices.Index(e.fake.order, "other"); other < 0 || other > lastExport || lastExport < 3 {
		t.Errorf("order = %v, want the other request before the import's last slice", e.fake.order)
	}
}

func TestUnreadableGamesInSmallSlices(t *testing.T) {
	gs := games(0, 10)
	gs[4].unreadable = true
	gs[9].unreadable = true // the newest, which no later game follows
	e := sliceSetup(t, 4, gs)
	e.ok(t)
	e.ok(t) // and it does not fail every later import
	if got, want := e.storedIDs(t), ids(slices.Concat(gs[:4], gs[5:9])); !reflect.DeepEqual(got, want) {
		t.Errorf("stored %v, want %v", got, want)
	}

	for _, tc := range []struct {
		name            string
		games, readable int
	}{
		{"every game unreadable", 3, 0},
		{"more than 3 unreadable", 8, 4},
	} {
		bad := games(0, tc.games)
		for i := tc.readable; i < len(bad); i++ {
			bad[i].unreadable = true
		}
		t.Run(tc.name, func(t *testing.T) {
			e := sliceSetup(t, 10, bad)
			if s := e.run(t, me); s.Err["lichess"] == "" {
				t.Error("the import did not fail")
			}
			if got := e.storedIDs(t); len(got) != 0 || len(e.cells(t)) != 0 {
				t.Errorf("a failed first slice left games %v or a profile", got)
			}
		})
	}
}
