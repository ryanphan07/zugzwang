package history

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/parquet-go/parquet-go"

	"github.com/ryanphan07/zugzwang/internal/features"
	"github.com/ryanphan07/zugzwang/internal/pgn"
	"github.com/ryanphan07/zugzwang/internal/sources"
	"github.com/ryanphan07/zugzwang/internal/testflag"
)

const me = "zzfx_me" // the synthetic configured account in testdata/history

var nov15 = func() time.Time { return time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC) }

// fakeSites replays testdata/history and records each request path.
type fakeSites struct {
	t        *testing.T
	mu       sync.Mutex
	paths    []string
	tooMany  int  // answer this many requests with 429 first
	otherAcc bool // serve an archive list that names another account
	uuidLink bool // serve Chess.com PGNs whose Link header is a UUID, as the live API now does
	flaky    int  // reset the Lichess export this many times before answering
	status   int  // answer the Lichess export with this status instead
}

var linkValue = regexp.MustCompile(`(\[Link \\"https://www\.chess\.com/game/live/)(\d+)(\\"\])`)

func (f *fakeSites) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.paths = append(f.paths, r.URL.Path)
	limited := f.tooMany > 0
	if limited {
		f.tooMany--
	}
	f.mu.Unlock()
	if limited {
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	file := ""
	switch r.URL.Path {
	case "/pub/player/" + me + "/games/archives":
		file = "chesscom/archives.json"
		if f.otherAcc {
			w.Write([]byte(`{"archives":["https://api.chess.com/pub/player/zzfx_someone/games/2026/10"]}`))
			return
		}
	case "/pub/player/" + me + "/games/2026/10":
		file = "chesscom/2026-10.json"
	case "/pub/player/" + me + "/games/2026/11":
		file = "chesscom/2026-11.json"
	case "/api/games/user/" + me:
		q := r.URL.Query()
		if q.Get("clocks") != "true" || q.Get("opening") != "true" || q.Get("rated") != "true" || r.Header.Get("Accept") != "application/x-chess-pgn" {
			f.t.Errorf("lichess export request lacks clocks, opening, rated or Accept: %s", r.URL)
		}
		f.mu.Lock()
		reset := f.flaky > 0
		if reset {
			f.flaky--
		}
		f.mu.Unlock()
		if f.status != 0 {
			w.WriteHeader(f.status)
			return
		}
		if reset {
			w.Write([]byte("[Event \"partial")) // a half-sent body, then a dropped connection
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		}
		file = "lichess/export.pgn"
	default:
		http.NotFound(w, r)
		return
	}
	data, err := os.ReadFile(filepath.Join("../../testdata/history", file))
	if err != nil {
		f.t.Fatal(err)
	}
	if f.uuidLink {
		data = linkValue.ReplaceAll(data, []byte(`${1}00000000-0000-0000-0000-${2}${3}`))
	}
	w.Write(data)
}

func (f *fakeSites) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.paths...)
}

func setup(t *testing.T, f *fakeSites) (*sources.Client, *[]time.Duration, string) {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	var waits []time.Duration
	c := sources.New("dev@zugzwang.test").WithSleep(func(_ context.Context, d time.Duration) error {
		waits = append(waits, d)
		return nil
	})
	return c, &waits, srv.URL
}

func opts(site, base, dataDir string) Options {
	return Options{Site: site, User: me, AllowedUser: me, DataDir: dataDir, Salt: testflag.Salt, BaseURL: base, Now: nov15}
}

// readParquet returns the rows by (game_id, color) and the part files' bytes.
func readParquet(t *testing.T, dir string) (map[string]features.Row, map[string][]byte) {
	t.Helper()
	paths, _ := filepath.Glob(filepath.Join(dir, "part-*.parquet"))
	rows, files := map[string]features.Row{}, map[string][]byte{}
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		files[filepath.Base(p)] = data
		part, err := parquet.ReadFile[features.Row](p)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range part {
			rows[r.GameID+"/"+r.Color] = r
			if strings.Contains(strings.ToLower(r.Termination+r.Opening+r.MovesSAN), "zzfx") {
				t.Errorf("row %s/%s carries a username", r.GameID, r.Color)
			}
		}
	}
	return rows, files
}

func i32(v int32) *int32 { return &v }

// rowCheck is what one player-game row must hold.
type rowCheck struct {
	key         string // game_id/color
	speed       string
	base, inc   int32
	score       float64
	termination string
	lostOnTime  bool
	clockStart  *int32
	ratingDiff  *int32
}

func checkRows(t *testing.T, rows map[string]features.Row, want []rowCheck) {
	t.Helper()
	if len(rows) != len(want) {
		t.Errorf("%d rows, want %d", len(rows), len(want))
	}
	for _, w := range want {
		r, ok := rows[w.key]
		if !ok {
			t.Errorf("row %s missing", w.key)
			continue
		}
		if r.Speed != w.speed || r.BaseSeconds != w.base || r.IncrementSeconds != w.inc || r.Score != w.score ||
			r.Termination != w.termination || r.LostOnTime != w.lostOnTime ||
			!reflect.DeepEqual(r.ClockStartS, w.clockStart) || !reflect.DeepEqual(r.RatingDiff, w.ratingDiff) {
			t.Errorf("row %s = %+v\nwant %+v", w.key, r, w)
		}
		if w.key[len(w.key)-5:] == "white" && r.PlayerKey == rows[r.GameID+"/black"].PlayerKey {
			t.Errorf("row %s: both colors have the same player key", w.key)
		}
	}
}

func TestChessCom(t *testing.T) {
	f := &fakeSites{t: t}
	client, waits, base := setup(t, f)
	dataDir := t.TempDir()

	res, err := Run(context.Background(), client, opts(SiteChessCom, base, dataDir))
	if err != nil {
		t.Fatal(err)
	}
	if res.Requests != 3 || res.Archives != 2 || res.ArchivesFetched != 2 || len(f.requests()) != 3 {
		t.Errorf("first run: %+v, requests %v", res, f.requests())
	}
	// 8 games: 4 kept (both colors), and one each of variant, daily, no clocks, unrated.
	wantDropped := map[features.DropReason]int{features.DropVariant: 1, features.DropNoClock: 2, DropUnrated: 1}
	if res.Stats.GamesRead != 8 || res.Stats.RowsWritten != 8 || res.Stats.ParseErrors != 0 || !reflect.DeepEqual(res.Stats.Dropped, wantDropped) {
		t.Errorf("stats = %+v", res.Stats)
	}
	if res.FirstDate != "2026.10.03" || res.LastDate != "2026.11.02" || len(*waits) != 0 {
		t.Errorf("dates %s..%s, waits %v", res.FirstDate, res.LastDate, *waits)
	}

	rows, first := readParquet(t, res.OutDir)
	checkRows(t, rows, []rowCheck{
		// both colors of a win by resignation; Chess.com has no RatingDiff (null)
		{"100000000001/white", "blitz", 180, 2, 1, "Normal", false, i32(181), nil},
		{"100000000001/black", "blitz", 180, 2, 0, "Normal", false, i32(180), nil},
		// flagged: "won on time" is Time forfeit, and the loser lost on time
		{"100000000002/white", "bullet", 60, 0, 1, "Time forfeit", false, i32(59), nil},
		{"100000000002/black", "bullet", 60, 0, 0, "Time forfeit", true, i32(58), nil},
		// abandoned
		{"100000000003/white", "rapid", 600, 0, 1, "Abandoned", false, i32(598), nil},
		{"100000000003/black", "rapid", 600, 0, 0, "Abandoned", false, i32(590), nil},
		// the current month's draw
		{"100000000008/white", "blitz", 300, 0, 0.5, "Normal", false, i32(299), nil},
		{"100000000008/black", "blitz", 300, 0, 0.5, "Normal", false, i32(298), nil},
	})
	if r := rows["100000000001/white"]; r.Opening != "" || r.ECO != "C50" {
		t.Errorf("opening %q, eco %q; want empty and C50", r.Opening, r.ECO)
	}

	// Rerun: only the archive list and the current month are fetched, and the
	// output is byte-identical (0 new rows).
	res2, err := Run(context.Background(), client, opts(SiteChessCom, base, dataDir))
	if err != nil {
		t.Fatal(err)
	}
	got := f.requests()[3:]
	wantPaths := []string{"/pub/player/" + me + "/games/archives", "/pub/player/" + me + "/games/2026/11"}
	if res2.Requests != 2 || res2.ArchivesFetched != 1 || !reflect.DeepEqual(got, wantPaths) {
		t.Errorf("rerun requests %v (%+v), want %v", got, res2, wantPaths)
	}
	if _, second := readParquet(t, res2.OutDir); !reflect.DeepEqual(first, second) {
		t.Error("rerun changed the Parquet files")
	}
}

func TestLichess(t *testing.T) {
	f := &fakeSites{t: t}
	client, _, base := setup(t, f)
	dataDir := t.TempDir()

	var first map[string][]byte
	for run := range 2 {
		res, err := Run(context.Background(), client, opts(SiteLichess, base, dataDir))
		if err != nil {
			t.Fatal(err)
		}
		wantDropped := map[features.DropReason]int{features.DropNoClock: 1} // the correspondence game
		if res.Requests != 1 || res.Stats.GamesRead != 3 || res.Stats.RowsWritten != 4 || !reflect.DeepEqual(res.Stats.Dropped, wantDropped) {
			t.Errorf("run %d: %+v", run, res)
		}
		rows, files := readParquet(t, res.OutDir)
		checkRows(t, rows, []rowCheck{
			{"zzfxLi01/white", "blitz", 180, 2, 1, "Normal", false, i32(180), i32(6)},
			{"zzfxLi01/black", "blitz", 180, 2, 0, "Normal", false, i32(180), i32(-6)},
			{"zzfxLi02/white", "bullet", 60, 0, 1, "Time forfeit", false, i32(60), i32(6)},
			{"zzfxLi02/black", "bullet", 60, 0, 0, "Time forfeit", true, i32(60), i32(-6)},
		})
		if run == 0 {
			first = files
		} else if !reflect.DeepEqual(files, first) {
			t.Error("rerun changed the Parquet files")
		}
	}
	if _, err := os.Stat(filepath.Join(dataDir, "personal", "lichess", "raw.pgn")); err != nil {
		t.Errorf("raw export not saved: %v", err)
	}
}

func TestRateLimitWaits(t *testing.T) {
	f := &fakeSites{t: t, tooMany: 1}
	client, waits, base := setup(t, f)
	if _, err := Run(context.Background(), client, opts(SiteChessCom, base, t.TempDir())); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(*waits, []time.Duration{time.Minute}) || len(f.requests()) != 4 {
		t.Errorf("waits %v, requests %d; want one 1m wait and 4 requests", *waits, len(f.requests()))
	}
}

func TestRefusesOtherAccounts(t *testing.T) {
	for _, tt := range []struct {
		name      string
		site      string
		user      string
		allowed   string
		otherAcc  bool
		wantErr   error
		wantCalls int
	}{
		{"chess.com, another name", SiteChessCom, "zzfx_someone", me, false, ErrRefusedUser, 0},
		{"lichess, another name", SiteLichess, "zzfx_someone", me, false, ErrRefusedUser, 0},
		{"same name, other case", SiteLichess, "ZZFX_ME", me, false, nil, 1},
		{"no configured account", SiteLichess, me, "", false, nil, 0},
		{"archive list names another account", SiteChessCom, me, me, true, ErrRefusedUser, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeSites{t: t, otherAcc: tt.otherAcc}
			client, _, base := setup(t, f)
			o := opts(tt.site, base, t.TempDir())
			o.User, o.AllowedUser = tt.user, tt.allowed
			_, err := Run(context.Background(), client, o)
			switch {
			case tt.wantErr != nil && !errors.Is(err, tt.wantErr):
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			case tt.wantErr == nil && tt.wantCalls == 0 && err == nil:
				t.Error("an unset account was accepted")
			case tt.wantErr == nil && tt.wantCalls > 0 && err != nil:
				t.Errorf("err = %v", err)
			}
			if n := len(f.requests()); n != tt.wantCalls {
				t.Errorf("%d requests, want %d", n, tt.wantCalls)
			}
			if err != nil && strings.Contains(err.Error(), "someone") {
				t.Errorf("error quotes the refused name: %v", err)
			}
		})
	}
}

func TestNormalizeChessCom(t *testing.T) {
	for _, tt := range []struct {
		name, link, tc, term string
		wantTC, wantTerm     string
		wantErr              bool
	}{
		{"resignation", "https://www.chess.com/game/live/12", "180+2", "zzfx_a won by resignation", "180+2", "Normal", false},
		{"no increment", "https://www.chess.com/game/live/12", "60", "zzfx_a won by checkmate", "60+0", "Normal", false},
		{"on time", "https://www.chess.com/game/live/12", "60", "zzfx_a won on time", "60+0", "Time forfeit", false},
		{"timeout draw", "https://www.chess.com/game/live/12", "60", "Game drawn by timeout vs insufficient material", "60+0", "Time forfeit", false},
		{"abandoned", "https://www.chess.com/game/live/12", "600", "zzfx_a won - game abandoned", "600+0", "Abandoned", false},
		{"stalemate", "https://www.chess.com/game/live/12", "600", "Game drawn by stalemate", "600+0", "Normal", false},
		{"insufficient", "https://www.chess.com/game/live/12", "600", "Game drawn by insufficient material", "600+0", "Normal", false},
		{"50-move", "https://www.chess.com/game/live/12", "600", "Game drawn by 50-move rule", "600+0", "Normal", false},
		{"unknown termination", "https://www.chess.com/game/live/12", "600", "zzfx_a won somehow", "", "", true},
		{"no link", "", "600", "Game drawn by agreement", "", "", true},
		{"link not numeric", "https://www.chess.com/game/live/abc", "600", "Game drawn by agreement", "", "", true},
		{"daily control", "https://www.chess.com/game/daily/12", "1/86400", "Game drawn by agreement", "", "", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := &pgn.Game{Headers: map[string]string{"Link": tt.link, "TimeControl": tt.tc, "Termination": tt.term}}
			err := NormalizeChessCom(g)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v", err)
			}
			if err != nil {
				if strings.Contains(err.Error(), "zzfx") {
					t.Errorf("error quotes a header: %v", err)
				}
				return
			}
			if g.ID != "12" || g.Headers["TimeControl"] != tt.wantTC || g.Headers["Termination"] != tt.wantTerm {
				t.Errorf("got id %q tc %q term %q", g.ID, g.Headers["TimeControl"], g.Headers["Termination"])
			}
		})
	}
}

// The raw files are only ever written by the reader; this checks a Chess.com
// archive on disk is what the server sent.
func TestArchiveSavedVerbatim(t *testing.T) {
	f := &fakeSites{t: t}
	client, _, base := setup(t, f)
	dataDir := t.TempDir()
	if _, err := Run(context.Background(), client, opts(SiteChessCom, base, dataDir)); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(dataDir, "personal", "chesscom", "raw", "2026-10.json"))
	want, _ := os.ReadFile("../../testdata/history/chesscom/2026-10.json")
	if !bytes.Equal(got, want) {
		t.Error("saved archive differs from the response")
	}
}

// Chess.com's live PGN carries a UUID Link, so the game ID comes from the
// archive entry's url; the rows must equal those of the numeric-Link shape.
func TestChessComUUIDLink(t *testing.T) {
	run := func(uuid bool) map[string]features.Row {
		f := &fakeSites{t: t, uuidLink: uuid}
		client, _, base := setup(t, f)
		dataDir := t.TempDir()
		res, err := Run(context.Background(), client, opts(SiteChessCom, base, dataDir))
		if err != nil {
			t.Fatalf("uuid=%t: %v", uuid, err)
		}
		if res.Stats.ParseErrors != 0 {
			t.Errorf("uuid=%t: %d parse errors", uuid, res.Stats.ParseErrors)
		}
		rows, _ := readParquet(t, res.OutDir)
		return rows
	}
	want, got := run(false), run(true)
	if len(got) == 0 || !reflect.DeepEqual(want, got) {
		t.Errorf("rows differ with a UUID Link: %d rows, want %d", len(got), len(want))
	}
}

func TestWithLink(t *testing.T) {
	const url = "https://www.chess.com/game/live/123"
	for _, tt := range []struct{ name, in, url, want string }{
		{"replaces a UUID", "[Event \"x\"]\n[Link \"https://www.chess.com/game/live/aaaa-bbbb\"]\n\n1. e4", url, "[Link \"" + url + "\"]\n[Event \"x\"]\n\n1. e4"},
		{"adds a missing Link", "[Event \"x\"]\n\n1. e4", url, "[Link \"" + url + "\"]\n[Event \"x\"]\n\n1. e4"},
		{"odd url leaves the PGN", "[Event \"x\"]\n\n1. e4", "https://example.com/\"]", "[Event \"x\"]\n\n1. e4"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := withLink(tt.in, tt.url); got != tt.want {
				t.Errorf("got %q", got)
			}
		})
	}
}

func lichessRun(t *testing.T, f *fakeSites) (Result, error, []time.Duration, []string) {
	t.Helper()
	f.t = t
	client, _, base := setup(t, f)
	var waits []time.Duration
	o := opts(SiteLichess, base, t.TempDir())
	o.Sleep = func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }
	res, err := Run(context.Background(), client, o)
	return res, err, waits, f.requests()
}

func TestLichessRetriesTransportErrors(t *testing.T) {
	res, err, waits, paths := lichessRun(t, &fakeSites{flaky: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 2 || !reflect.DeepEqual(waits, []time.Duration{5 * time.Second}) {
		t.Errorf("requests %d, waits %v", len(paths), waits)
	}
	if res.Stats.GamesRead == 0 {
		t.Error("no games parsed after the retry")
	}
	partial, _ := filepath.Glob(filepath.Join(filepath.Dir(res.OutDir), ".download-*"))
	if len(partial) != 0 {
		t.Errorf("partial files left: %v", partial)
	}
}

func TestLichessGivesUpAfterThreeAttempts(t *testing.T) {
	_, err, waits, paths := lichessRun(t, &fakeSites{flaky: 99})
	if err == nil {
		t.Fatal("want an error")
	}
	if len(paths) != 3 || !reflect.DeepEqual(waits, []time.Duration{5 * time.Second, 15 * time.Second}) {
		t.Errorf("requests %d, waits %v", len(paths), waits)
	}
}

func TestLichessRetriesServerErrorsOnly(t *testing.T) {
	for _, tt := range []struct {
		status, requests int
	}{{http.StatusBadGateway, 3}, {http.StatusNotFound, 1}, {http.StatusUnauthorized, 1}} {
		_, err, _, paths := lichessRun(t, &fakeSites{status: tt.status})
		if err == nil || len(paths) != tt.requests {
			t.Errorf("status %d: err %v, %d requests, want %d", tt.status, err, len(paths), tt.requests)
		}
	}
}

func TestLichessNeverRetriesRateLimit(t *testing.T) {
	_, err, waits, paths := lichessRun(t, &fakeSites{tooMany: 99})
	if !errors.Is(err, sources.ErrRateLimited) {
		t.Fatalf("err = %v", err)
	}
	for _, w := range waits {
		if w == 5*time.Second || w == 15*time.Second {
			t.Errorf("retry wait %v after a 429", w)
		}
	}
	_ = paths
}

// The follower's reader gives the same rows as an import, without a file.
func TestLichessRows(t *testing.T) {
	f, err := os.Open("../../testdata/history/lichess/export.pgn")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rows, st, err := LichessRows(context.Background(), f, "salt")
	if err != nil {
		t.Fatal(err)
	}
	if st.GamesRead == 0 || len(rows) != st.RowsWritten || len(rows)%2 != 0 || len(rows) == 0 {
		t.Errorf("%d rows of %d games read", len(rows), st.GamesRead)
	}
	since := time.Date(2026, 10, 2, 12, 0, 0, 0, time.UTC)
	got := LichessSinceURL("https://lichess.test", "someone", since)
	want := "https://lichess.test/api/games/user/someone?clocks=true&opening=true&rated=true&ongoing=false&sort=dateAsc&since=1790942400000"
	if got != want {
		t.Errorf("LichessSinceURL = %s", got)
	}
}
