package web

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ryanphan07/zugzwang/internal/auth"
	"github.com/ryanphan07/zugzwang/internal/importer"
	"github.com/ryanphan07/zugzwang/internal/store/storetest"
)

const testWait = 200 * time.Millisecond

// stallSite is the site on a real database, with a signed-in synthetic player.
func stallSite(t *testing.T) (http.Handler, *pgx.Conn, *http.Cookie) {
	t.Helper()
	db, conn := storetest.New(t)
	sealer, err := auth.NewSealer(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	cookies := &auth.Cookies{Sealer: sealer, Now: time.Now}
	h, err := New(Options{
		Store: db, Importer: importer.New(context.Background(), importer.Options{Store: db}),
		Cookies: cookies, Sealer: sealer, IsOwner: func(string) bool { return false },
	})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	hash, expires := cookies.StartSession(rec)
	if _, err := db.SignIn(context.Background(), "zzfx_stall", []byte("sealed"), hash, expires); err != nil {
		t.Fatal(err)
	}
	return h, conn, rec.Result().Cookies()[0]
}

// stall blocks every session lookup until the returned function is called.
func stall(t *testing.T, conn *pgx.Conn) (release func()) {
	t.Helper()
	ctx := context.Background()
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "LOCK TABLE sessions IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := tx.Rollback(ctx); err != nil {
			t.Error(err)
		}
	}
}

// fetch gets a page and reports how long it took. The client gives up after ten
// seconds, so a request with no deadline fails the test instead of hanging it.
func fetch(t *testing.T, url string, cookie *http.Cookie) (int, string, time.Duration) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	start := time.Now()
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(body), time.Since(start)
}

func TestDeadlineStalledDatabase(t *testing.T) {
	h, conn, cookie := stallSite(t)
	srv := httptest.NewServer(withDeadline(h, testWait))
	t.Cleanup(srv.Close)

	release := stall(t, conn)
	status, page, took := fetch(t, srv.URL+"/profile", cookie)
	if status != http.StatusInternalServerError || !strings.Contains(page, "Something went wrong") || !strings.Contains(page, affiliation) {
		t.Errorf("stalled profile = %d, want the site's 500 page:\n%s", status, page)
	}
	if took >= 2*time.Second {
		t.Errorf("stalled profile took %v", took)
	}
	t.Logf("stalled /profile: %d after %v", status, took)

	if status, _, _ := fetch(t, srv.URL+"/", nil); status != http.StatusOK {
		t.Errorf("home without a cookie during the stall = %d", status)
	}

	release()
	if status, _, _ := fetch(t, srv.URL+"/profile", cookie); status != http.StatusOK {
		t.Errorf("profile after the stall = %d", status)
	}
}

// deadlineProbe records the deadline of the last request it served.
type deadlineProbe struct {
	at time.Time
	ok bool
}

func (p *deadlineProbe) ServeHTTP(_ http.ResponseWriter, r *http.Request) {
	p.at, p.ok = r.Context().Deadline()
}

func TestDeadlineSkipsOnlyTheCallback(t *testing.T) {
	for _, tc := range []struct {
		path string
		want bool
	}{
		{"/profile", true},
		{auth.CallbackPath, false},
	} {
		p := &deadlineProbe{}
		withDeadline(p, testWait).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, tc.path, nil))
		if p.ok != tc.want {
			t.Errorf("%s has a deadline: %v, want %v", tc.path, p.ok, tc.want)
		}
	}
}

func TestDeadlineOnServer(t *testing.T) {
	p := &deadlineProbe{}
	start := time.Now()
	newServer(p).Handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/profile", nil))
	if wait := p.at.Sub(start); !p.ok || wait < pageWait || wait > pageWait+time.Second {
		t.Errorf("deadline set: %v, %v from now, want %v", p.ok, wait, pageWait)
	}
}
