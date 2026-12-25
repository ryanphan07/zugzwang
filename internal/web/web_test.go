package web

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ryanphan07/zugzwang/internal/auth"
	"github.com/ryanphan07/zugzwang/internal/importer"
	"github.com/ryanphan07/zugzwang/internal/importer/importertest"
	"github.com/ryanphan07/zugzwang/internal/sources"
	"github.com/ryanphan07/zugzwang/internal/store"
	"github.com/ryanphan07/zugzwang/internal/store/storetest"
	"github.com/ryanphan07/zugzwang/internal/testflag"
)

const (
	me          = importertest.Player
	affiliation = "Zugzwang is not affiliated with Chess.com or Lichess."
	code        = "liu_test-code"
)

type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// world is the whole site on a test server, a browser, and a fake Lichess that
// replays the documented token, account and revoke responses.
type world struct {
	t       *testing.T
	url     string
	browser *http.Client
	db      *pgx.Conn
	store   *store.Store
	sites   *importertest.Sites
	logs    *logBuffer

	mu        sync.Mutex
	challenge string // code_challenge of the last authorize request
	issued    []string
	revoked   []string
	noRevoke  bool

	hangRevoke atomic.Bool // the revoke is never answered
}

func newWorld(t *testing.T, owner string, change ...func(*Options)) *world {
	t.Helper()
	w := &world{t: t, sites: importertest.New(t), logs: &logBuffer{}}
	w.sites.Override = w.lichess
	db, conn := storetest.New(t)
	w.db, w.store = conn, db

	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(w.logs, &slog.HandlerOptions{Level: slog.LevelDebug})))

	sealer, err := auth.NewSealer(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	var handler http.Handler
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) { handler.ServeHTTP(rw, r) }))
	w.url = srv.URL
	client := sources.New("dev@zugzwang.test").WithSleep(func(context.Context, time.Duration) error { return nil })
	opts := importer.Options{
		Store: db, Client: client, DataDir: t.TempDir(), Salt: testflag.Salt, Owner: owner, OwnerChessCom: me,
		LichessURL: w.sites.URL, ChessComURL: w.sites.URL,
		Now: func() time.Time { return time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC) },
	}
	ctx, cancel := context.WithCancel(context.Background())
	im := importer.New(ctx, opts)
	done := make(chan error, 1)
	go func() { done <- im.Run() }()
	t.Cleanup(func() {
		srv.Close()
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
		slog.SetDefault(old)
	})
	site := Options{
		Store: db, Importer: im, Sealer: sealer, BaseURL: srv.URL, Lichess: auth.NewLichess(w.sites.URL, srv.URL, client),
		Cookies: &auth.Cookies{Sealer: sealer, Now: time.Now}, IsOwner: opts.IsOwner, OwnerChessCom: me,
	}
	for _, f := range change {
		f(&site)
	}
	handler, err = New(site)
	if err != nil {
		t.Fatal(err)
	}
	w.browser = w.newBrowser()
	return w
}

func (w *world) newBrowser() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar}
}

func (w *world) lichess(rw http.ResponseWriter, r *http.Request) bool {
	if w.hangRevoke.Load() && r.Method == http.MethodDelete && r.URL.Path == "/api/token" {
		<-r.Context().Done() // before the lock, which other requests need
		return true
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	switch r.Method + " " + r.URL.Path {
	case "GET /oauth": // the player approves
		q := r.URL.Query()
		w.challenge = q.Get("code_challenge")
		http.Redirect(rw, r, q.Get("redirect_uri")+"?"+url.Values{"code": {code}, "state": {q.Get("state")}}.Encode(), http.StatusSeeOther)
	case "POST /api/token":
		sum := sha256.Sum256([]byte(r.PostFormValue("code_verifier")))
		if r.PostFormValue("code") != code || base64.RawURLEncoding.EncodeToString(sum[:]) != w.challenge {
			rw.WriteHeader(http.StatusBadRequest)
			return true
		}
		token := "lio_secret-" + string(rune('a'+len(w.issued)))
		w.issued = append(w.issued, token)
		rw.Header().Set("Content-Type", "application/json")
		io.WriteString(rw, `{"token_type":"Bearer","access_token":"`+token+`","expires_in":31536000}`)
	case "GET /api/account":
		io.WriteString(rw, `{"id":"`+me+`","username":"ZZFX_me"}`)
	case "DELETE /api/token":
		if w.noRevoke {
			rw.WriteHeader(http.StatusInternalServerError)
			return true
		}
		w.revoked = append(w.revoked, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		rw.WriteHeader(http.StatusNoContent)
	default:
		return false
	}
	return true
}

func (w *world) body(resp *http.Response, err error) (int, string) {
	w.t.Helper()
	if err != nil {
		w.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		w.t.Fatal(err)
	}
	page := string(data)
	if !strings.Contains(page, affiliation) {
		w.t.Errorf("%s has no affiliation line", resp.Request.URL.Path)
	}
	return resp.StatusCode, page
}

func (w *world) get(path string) (int, string) {
	w.t.Helper()
	return w.body(w.browser.Get(w.url + path))
}

// profile reloads the page, as the refresh tag does, until the import is done.
func (w *world) profile() string {
	w.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		status, page := w.get("/profile")
		if status != http.StatusOK {
			w.t.Fatalf("profile = %d", status)
		}
		if !strings.Contains(page, `http-equiv="refresh"`) {
			return page
		}
	}
	w.t.Fatal("the import did not finish")
	return ""
}

func (w *world) count(table string) (n int) {
	w.t.Helper()
	if err := w.db.QueryRow(context.Background(), "SELECT count(*) FROM "+pgx.Identifier{table}.Sanitize()).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

func TestSignInProfileAndDelete(t *testing.T) {
	w := newWorld(t, "ZZFX_Me") // the owner
	if status, page := w.get("/"); status != http.StatusOK || !strings.Contains(page, "Sign in with Lichess") {
		t.Fatalf("home = %d", status)
	}
	w.get("/auth/login") // the browser follows Lichess's redirect back and on to the profile
	first := w.profile()
	for _, want := range []string{"<h2>Lichess ", "<h2>Chess.com ", "Bullet", "Blitz"} {
		if !strings.Contains(first, want) {
			t.Errorf("the owner's profile lacks %q", want)
		}
	}
	for _, r := range []string{"UltraBullet", "<script", "tilted"} {
		if strings.Contains(first, r) {
			t.Errorf("the profile contains %q", r)
		}
	}
	var sealed []byte
	if err := w.db.QueryRow(context.Background(), "SELECT sealed FROM tokens").Scan(&sealed); err != nil || bytes.Contains(sealed, []byte("lio_")) {
		t.Errorf("the stored token is readable (%v)", err)
	}
	games := w.count("games")

	// A second sign-in adds no rows and revokes the token it replaced.
	w.get("/auth/login")
	w.profile()
	if n := w.count("games"); n != games || games == 0 {
		t.Errorf("games went from %d to %d rows", games, n)
	}
	if len(w.revoked) != 1 || w.revoked[0] != w.issued[0] {
		t.Errorf("revoked %d tokens after a second sign-in, want the first", len(w.revoked))
	}

	status, page := w.body(w.browser.PostForm(w.url+"/account/delete", nil))
	if status != http.StatusOK || !strings.Contains(page, "was revoked") {
		t.Errorf("delete = %d\n%s", status, page)
	}
	if len(w.revoked) != 2 || w.revoked[1] != w.issued[1] {
		t.Errorf("delete revoked %d tokens in all, want both", len(w.revoked))
	}
	for _, table := range []string{"users", "sessions", "tokens", "games", "profiles"} {
		if n := w.count(table); n != 0 {
			t.Errorf("%s has %d rows after delete", table, n)
		}
	}
	if _, page := w.get("/profile"); !strings.Contains(page, "Sign in with Lichess") {
		t.Error("the profile opens after delete")
	}

	logs := w.logs.String()
	if !strings.Contains(logs, "import finished") {
		t.Fatal("the logger was not captured")
	}
	for _, secret := range append([]string{code, "zzfx", "ZZFX", w.challenge}, w.issued...) {
		if strings.Contains(logs, secret) {
			t.Errorf("the log contains %q", secret)
		}
	}
}

func TestOnlyTheOwnerSeesChessCom(t *testing.T) {
	w := newWorld(t, "someone_else")
	w.get("/auth/login")
	pages := map[string]string{"/profile": w.profile()}
	for _, path := range []string{"/", "/about", "/nothing-here"} {
		_, pages[path] = w.get(path)
	}
	for path, page := range pages {
		if rest := strings.Replace(page, affiliation, "", 1); strings.Contains(rest, "Chess.com") || strings.Contains(rest, "chesscom") {
			t.Errorf("%s mentions Chess.com to a player who is not the owner", path)
		}
	}
	if !strings.Contains(pages["/profile"], "<h2>Lichess ") {
		t.Error("the Lichess section is missing")
	}
}

func TestCallbackRefusals(t *testing.T) {
	w := newWorld(t, "")
	noFollow := func(c *http.Client) *http.Client {
		c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		return c
	}
	w.browser = noFollow(w.browser)
	resp, err := w.browser.Get(w.url + "/auth/login")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	to, err := resp.Location()
	if err != nil {
		t.Fatal(err)
	}
	good := url.Values{"code": {code}, "state": {to.Query().Get("state")}}.Encode()

	stranger := noFollow(w.newBrowser()) // has the link but not the cookie
	if status, _ := w.body(stranger.Get(w.url + auth.CallbackPath + "?" + good)); status != http.StatusBadRequest {
		t.Errorf("another browser's callback = %d, want 400", status)
	}
	if status, _ := w.get(auth.CallbackPath + "?code=" + code + "&state=wrong"); status != http.StatusBadRequest {
		t.Errorf("a wrong state = %d, want 400", status)
	}
	if status, _ := w.get(auth.CallbackPath + "?" + good); status != http.StatusBadRequest {
		t.Errorf("the login cookie was good for a second callback: %d", status)
	}
	if paths := w.sites.Paths(); len(paths) != 0 {
		t.Errorf("a refused callback still called Lichess: %v", paths)
	}

	resp, err = w.browser.Get(w.url + "/auth/login")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	to, _ = resp.Location()
	denied := url.Values{"error": {"access_denied"}, "state": {to.Query().Get("state")}}.Encode()
	if status, page := w.get(auth.CallbackPath + "?" + denied); status != http.StatusOK || !strings.Contains(page, "cancelled") {
		t.Errorf("a refused approval = %d", status)
	}
	if w.count("users") != 0 {
		t.Error("a refused sign-in stored a user")
	}
}

func TestDeleteSurvivesAFailedRevokeAndChecksOrigin(t *testing.T) {
	w := newWorld(t, "")
	w.get("/auth/login")
	w.profile()

	req, _ := http.NewRequest(http.MethodPost, w.url+"/account/delete", nil)
	req.Header.Set("Origin", "http://localhost:9999")
	if status, _ := w.body(w.browser.Do(req)); status != http.StatusForbidden || w.count("users") != 1 {
		t.Errorf("another origin's post = %d with %d users left", status, w.count("users"))
	}

	w.mu.Lock()
	w.noRevoke = true
	w.mu.Unlock()
	status, page := w.body(w.browser.PostForm(w.url+"/account/delete", nil))
	if status != http.StatusOK || !strings.Contains(page, "did not confirm") || w.count("users") != 0 {
		t.Errorf("delete with a failed revoke = %d with %d users left", status, w.count("users"))
	}
}

// A stored population curve changes nothing: profiles show the player's own
// numbers, with no column saying what they are based on (D120).
func TestProfileIgnoresCohortCurves(t *testing.T) {
	w := newWorld(t, "")
	w.get("/auth/login")
	before := w.profile()
	if _, err := w.db.Exec(context.Background(), `INSERT INTO cohort_curves SELECT speed_class, dimension, band, -0.042, 0 FROM profiles`); err != nil {
		t.Fatal(err)
	}
	_, page := w.get("/profile")
	if page != before {
		t.Errorf("a stored curve changed the page:\n%s", page)
	}
	for _, gone := range []string{"Based on", "personal only", "cohort"} {
		if strings.Contains(page, gone) {
			t.Errorf("the profile still says %q", gone)
		}
	}
}

func TestRetryImportRoute(t *testing.T) {
	w := newWorld(t, "ZZFX_Me")
	noFollow := func(c *http.Client) *http.Client {
		c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		return c
	}
	post := func(c *http.Client, origin, site string) (int, string) {
		w.t.Helper()
		req, _ := http.NewRequest(http.MethodPost, w.url+"/import", strings.NewReader(url.Values{"site": {site}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		return resp.StatusCode, ""
	}

	// Signed out: sent home, nothing imported.
	if status, _ := post(noFollow(w.newBrowser()), "", "lichess"); status != http.StatusSeeOther {
		t.Errorf("signed-out post = %d, want 303", status)
	}
	if paths := w.sites.Paths(); len(paths) != 0 {
		t.Errorf("a signed-out post called the sites: %v", paths)
	}

	w.get("/auth/login")
	page := w.profile()
	for _, site := range []string{"lichess", "chesscom"} {
		if !strings.Contains(page, `action="/import"><input type="hidden" name="site" value="`+site+`"><button type="submit">Re-import`) {
			t.Errorf("no Re-import form for %s", site)
		}
	}
	w.browser = noFollow(w.browser)
	if status, _ := post(w.browser, "http://localhost:9999", "lichess"); status != http.StatusForbidden {
		t.Errorf("another origin = %d, want 403", status)
	}
	if status, _ := post(w.browser, "", "elsewhere"); status != http.StatusBadRequest {
		t.Errorf("unknown site = %d, want 400", status)
	}

	// A Chess.com retry runs Chess.com alone.
	before := len(w.sites.Paths())
	if status, _ := post(w.browser, w.url, "chesscom"); status != http.StatusSeeOther {
		t.Fatalf("retry = %d, want 303", status)
	}
	w.profile()
	for _, p := range w.sites.Paths()[before:] {
		if strings.Contains(p, "/api/games/") {
			t.Errorf("a Chess.com retry called Lichess: %s", p)
		}
	}

	// While an import is active, a second is refused.
	entered, release := make(chan struct{}, 1), make(chan struct{})
	w.sites.Override = func(rw http.ResponseWriter, r *http.Request) bool {
		if strings.HasPrefix(r.URL.Path, "/api/games/") {
			entered <- struct{}{}
			select {
			case <-release:
			case <-r.Context().Done():
			}
			return true
		}
		return false
	}
	if status, _ := post(w.browser, "", "lichess"); status != http.StatusSeeOther {
		t.Fatalf("retry = %d, want 303", status)
	}
	<-entered
	if status, _ := post(w.browser, "", "lichess"); status != http.StatusConflict {
		t.Errorf("a second import = %d, want 409", status)
	}
	close(release)
	w.profile()
}

func TestNonOwnerCannotRetryChessCom(t *testing.T) {
	w := newWorld(t, "someone_else")
	w.get("/auth/login")
	page := w.profile()
	if strings.Contains(strings.Replace(page, affiliation, "", 1), "Chess.com") {
		t.Error("a non-owner's profile has a Chess.com section")
	}
	if !strings.Contains(page, `value="lichess"><button type="submit">Re-import`) {
		t.Error("no Lichess Re-import form")
	}
	before := len(w.sites.Paths())
	resp, err := w.browser.PostForm(w.url+"/import", url.Values{"site": {"chesscom"}})
	if status, _ := w.body(resp, err); status != http.StatusBadRequest {
		t.Errorf("chesscom retry = %d, want 400", status)
	}
	if len(w.sites.Paths()) != before {
		t.Error("a refused retry called a site")
	}
}

// The About page and the delete button say how long backup copies last.
func TestPagesSayHowLongBackupsLast(t *testing.T) {
	w := newWorld(t, "someone_else")
	w.get("/auth/login")
	_, about := w.get("/about")
	for path, page := range map[string]string{"/about": about, "/profile": w.profile()} {
		if !strings.Contains(page, "before you delete") || !strings.Contains(page, "are gone after about 7 days") {
			t.Errorf("%s does not say how long backup copies last", path)
		}
	}
}

func TestSignInsAreCounted(t *testing.T) {
	m := NewMetrics()
	w := newWorld(t, "", func(o *Options) { o.Metrics = m })
	w.get("/auth/login")
	w.profile()
	_, text := scrape(t, MetricsHandler(m, func(*http.Request) Gauges { return Gauges{} }), "/metrics")
	for _, want := range []string{
		"zugzwang_site_signins_started_total 1\n",
		"zugzwang_site_signins_finished_total 1\n",
		`zugzwang_site_requests_total{page="GET /auth/callback",status="303"} 1`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("metrics lack %q", want)
		}
	}
	for _, secret := range []string{me, code, "lio_"} {
		if strings.Contains(text, secret) {
			t.Errorf("the metrics hold %q", secret)
		}
	}
}

// A database that does not answer must not hold a deletion for ever, and a
// second press finishes it.
func TestDeleteAgainstStalledDatabase(t *testing.T) {
	w := newWorld(t, "", func(o *Options) { o.deleteWait = 500 * time.Millisecond })
	w.get("/auth/login")
	w.profile()

	// The session lookup still works; reading the token and deleting do not.
	ctx := context.Background()
	tx, err := w.db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "LOCK TABLE tokens IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	w.browser.Timeout = 10 * time.Second // no deadline would fail here, not hang
	status, page := w.body(w.browser.PostForm(w.url+"/account/delete", nil))
	if status != http.StatusInternalServerError || !strings.Contains(page, "Not everything was deleted") {
		t.Errorf("delete during the stall = %d\n%s", status, page)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}

	status, page = w.body(w.browser.PostForm(w.url+"/account/delete", nil))
	if status != http.StatusOK || !strings.Contains(page, "access to your Lichess account was revoked") || w.count("users") != 0 {
		t.Errorf("second delete = %d with %d users left\n%s", status, w.count("users"), page)
	}
}

// The deletion's deadline covers the revoke too, not only the database.
func TestDeleteDeadlineCoversTheRevoke(t *testing.T) {
	w := newWorld(t, "", func(o *Options) { o.deleteWait = 500 * time.Millisecond })
	w.get("/auth/login")
	w.profile()

	w.hangRevoke.Store(true)
	w.browser.Timeout = 10 * time.Second // revokeWait is longer than this
	status, page := w.body(w.browser.PostForm(w.url+"/account/delete", nil))
	if status != http.StatusInternalServerError || !strings.Contains(page, "Not everything was deleted") {
		t.Errorf("delete with a hanging revoke = %d\n%s", status, page)
	}
	w.hangRevoke.Store(false)

	status, page = w.body(w.browser.PostForm(w.url+"/account/delete", nil))
	if status != http.StatusOK || w.count("users") != 0 {
		t.Errorf("second delete = %d with %d users left\n%s", status, w.count("users"), page)
	}
}

func TestSessionAsksToSignInAgain(t *testing.T) {
	var refused atomic.Bool
	w := newWorld(t, "", func(o *Options) {
		o.TokenRefused = func(_ string, sealed []byte) bool { return len(sealed) > 0 && refused.Load() }
	})
	w.get("/auth/login")
	w.profile()
	const ask = "Sign in with Lichess again"
	if _, page := w.get("/session"); strings.Contains(page, ask) {
		t.Error("asked to sign in again with a usable token")
	}
	refused.Store(true)
	if _, page := w.get("/session"); !strings.Contains(page, ask) || strings.Contains(page, "Follow my games") {
		t.Errorf("want the request to sign in again:\n%s", page)
	}
}
