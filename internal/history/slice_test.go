package history

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ryanphan07/zugzwang/internal/sources"
)

// sliceGame is one synthetic export entry with the given start and variant.
func sliceGame(id, date, clock, variant string) string {
	return fmt.Sprintf(`[Event "Rated blitz game"]
[Site "https://lichess.org/%s"]
[White "zzfx_me"]
[Black "zzfx_oak"]
[Result "1-0"]
[UTCDate "%s"]
[UTCTime "%s"]
[WhiteElo "1500"]
[BlackElo "1490"]
[Variant "%s"]
[TimeControl "180+2"]
[Termination "Normal"]

1. e4 {[%%clk 0:03:00]} 1... e5 {[%%clk 0:03:00]} 1-0

`, id, date, clock, variant)
}

// exportOnce serves body for any request and records each request URI.
func exportOnce(t *testing.T, body string) (string, func() []string) {
	var mu sync.Mutex
	var uris []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		uris = append(uris, r.URL.RequestURI())
		mu.Unlock()
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), uris...)
	}
}

func TestLichessURLWithAndWithoutSlicing(t *testing.T) {
	since := time.Date(2026, 10, 2, 19, 0, 0, 0, time.UTC)
	const whole = "/api/games/user/zzfx_me?clocks=true&opening=true&rated=true"
	for _, tc := range []struct {
		name  string
		since time.Time
		max   int
		want  string
	}{
		{"whole history, as before", time.Time{}, 0, whole},
		{"first slice", time.Time{}, 300, whole + "&ongoing=false&sort=dateAsc&max=300"},
		{"later slice", since, 300, fmt.Sprintf("%s&ongoing=false&sort=dateAsc&max=300&since=%d", whole, since.UnixMilli())},
	} {
		base, uris := exportOnce(t, sliceGame("zzfxSl01", "2026.10.02", "19:00:00", "Standard"))
		o := opts(SiteLichess, base, t.TempDir())
		o.Since, o.Max = tc.since, tc.max
		if _, err := Run(context.Background(), sources.New("dev@zugzwang.test"), o); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got := uris(); !reflect.DeepEqual(got, []string{tc.want}) {
			t.Errorf("%s: requested %q, want %q", tc.name, got, tc.want)
		}
	}
}

// LastStart is the latest start of any game that parsed, kept or dropped, but
// not of one whose headers cannot be read.
func TestLastStart(t *testing.T) {
	unreadable := strings.Replace(sliceGame("zzfxSl03", "2026.10.05", "10:00:00", "Standard"), `[WhiteElo "1500"]`, `[WhiteElo "?"]`, 1)
	body := sliceGame("zzfxSl02", "2026.10.04", "08:30:15", "Antichess") +
		sliceGame("zzfxSl01", "2026.10.02", "19:00:00", "Standard") + unreadable
	base, _ := exportOnce(t, body)
	o := opts(SiteLichess, base, t.TempDir())
	o.Max = 300
	res, err := Run(context.Background(), sources.New("dev@zugzwang.test"), o)
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2026, 10, 4, 8, 30, 15, 0, time.UTC); !res.LastStart.Equal(want) {
		t.Errorf("LastStart = %v, want %v", res.LastStart, want)
	}
	if res.Stats.GamesRead != 3 || res.Stats.ParseErrors != 1 || res.Stats.RowsWritten != 2 {
		t.Errorf("stats = %+v", res.Stats)
	}
}

func TestChessComSinceSkipsEarlierMonths(t *testing.T) {
	f := &fakeSites{t: t}
	client, _, base := setup(t, f)
	o := opts(SiteChessCom, base, t.TempDir())
	o.Since = time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	res, err := Run(context.Background(), client, o)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/pub/player/" + me + "/games/archives", "/pub/player/" + me + "/games/2026/11"}
	if got := f.requests(); !reflect.DeepEqual(got, want) {
		t.Errorf("requested %q, want %q", got, want)
	}
	if res.ArchivesFetched != 1 || !strings.HasPrefix(res.FirstDate, "2026.11.") {
		t.Errorf("result = %+v, want November only", res)
	}
}
