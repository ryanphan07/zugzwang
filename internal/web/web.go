// Package web is the site: Lichess sign-in, the signed-in player's own profile
// and session, the findings and an about page, as server-rendered Go templates (D12, D78-D80). There is no
// route that takes a username, so nobody can open another player's profile (D10).
package web

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/ryanphan07/zugzwang/internal/auth"
	"github.com/ryanphan07/zugzwang/internal/follow"
	"github.com/ryanphan07/zugzwang/internal/history"
	"github.com/ryanphan07/zugzwang/internal/importer"
	"github.com/ryanphan07/zugzwang/internal/store"
)

//go:embed templates/*.html static/style.css static/favicon.svg static/preview.png
var files embed.FS

const (
	signInWait = 45 * time.Second // all of sign-in's Lichess calls; an import may hold the request slot
	revokeWait = 30 * time.Second
	// deleteWait is for all of an account deletion: the revoke and the database.
	deleteWait = revokeWait + 10*time.Second

	healthWait = 2 * time.Second // under pageWait, so /healthz itself says what is wrong

	importRefresh = 3 // seconds, while an import runs
)

// Options are the parts the site is made of.
type Options struct {
	Store    *store.Store
	Importer *importer.Importer
	Lichess  *auth.Lichess
	Cookies  *auth.Cookies
	Sealer   *auth.Sealer
	BaseURL  string // ZZ_BASE_URL
	// IsOwner reports the one account whose profile has a Chess.com section, and
	// OwnerChessCom is that section's account (D78).
	IsOwner       func(lichessID string) bool
	OwnerChessCom string
	// FollowState is how a followed player stands; nil means the page says nothing.
	FollowState func(user string) follow.State
	// TokenRefused reports that following was turned off because this stored token
	// is of no use; nil means the page never asks for a new sign-in.
	TokenRefused func(user string, sealed []byte) bool
	deleteWait   time.Duration // 0 means the constant; tests shorten it
	// BehindCloudFront says that only CloudFront can reach this server, so its
	// request headers can be believed.
	BehindCloudFront bool
	Metrics          *Metrics         // nil counts nothing
	Now              func() time.Time // nil means time.Now
}

type site struct {
	Options
	pages    map[string]*template.Template
	signIns  limiter
	findings template.HTML // converted once, at start
	example  exampleView   // built once, at start
}

// New returns the site's handler.
func New(o Options) (http.Handler, error) {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.deleteWait == 0 {
		o.deleteWait = deleteWait
	}
	s := &site{Options: o, pages: map[string]*template.Template{}}
	// The layout's preview tags need a full address.
	funcs := template.FuncMap{"baseURL": func() string { return o.BaseURL }}
	for _, name := range []string{"home", "profile", "session", "about", "findings", "example", "message"} {
		t, err := template.New(name).Funcs(funcs).ParseFS(files, "templates/layout.html", "templates/"+name+".html")
		if err != nil {
			return nil, err
		}
		s.pages[name] = t
	}
	s.example = example()
	var err error
	if s.findings, err = findingsHTML(); err != nil {
		return nil, fmt.Errorf("findings: %w", err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.home)
	mux.HandleFunc(healthRoute, s.health)
	mux.HandleFunc("GET /about", s.about)
	mux.HandleFunc("GET /findings", s.showFindings)
	mux.HandleFunc("GET /example", s.showExample)
	mux.HandleFunc("GET /profile", s.profile)
	mux.HandleFunc("GET /session", s.session)
	mux.HandleFunc("GET /auth/login", s.limited(s.login))
	mux.HandleFunc("GET "+auth.CallbackPath, s.limited(s.callback))
	mux.HandleFunc("POST /import", s.reimport)
	mux.HandleFunc("POST /following", s.follow)
	mux.HandleFunc("POST /account/delete", s.deleteAccount)
	static := http.FileServerFS(files)
	mux.HandleFunc("GET /static/", func(w http.ResponseWriter, r *http.Request) {
		// CloudFront and browsers may keep it. Short, because the address of the
		// stylesheet stays the same after a deploy.
		w.Header().Set("Cache-Control", "public, max-age=300")
		static.ServeHTTP(w, r)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		s.message(w, http.StatusNotFound, "Page not found", "There is nothing at this address.")
	})
	return logged(s.Metrics, s.secured(s.modernTLS(mux))), nil
}

// page is what every template gets; the layout reads the first three.
type page struct {
	Title    string
	SignedIn bool
	Refresh  int // seconds until the page reloads itself; 0 means never
	Data     any
}

// render builds the page in memory first, so a template error is a clean 500.
func (s *site) render(w http.ResponseWriter, status int, name string, p page) {
	var buf bytes.Buffer
	if err := s.pages[name].ExecuteTemplate(&buf, "layout", p); err != nil {
		slog.Error("render page", "page", name, "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	w.Write(buf.Bytes())
}

func (s *site) message(w http.ResponseWriter, status int, title, text string) {
	s.render(w, status, "message", page{Title: title, Data: text})
}

// broken answers a failure on our side. Store errors hold no player data.
func (s *site) broken(w http.ResponseWriter, what string, err error) {
	slog.Error(what, "error", err)
	s.message(w, http.StatusInternalServerError, "Something went wrong", "That did not work. Please try again in a moment.")
}

// user returns the signed-in player's Lichess ID, or "".
func (s *site) user(r *http.Request) (string, error) {
	hash := s.Cookies.Session(r)
	if hash == nil {
		return "", nil
	}
	id, err := s.Store.SessionUser(r.Context(), hash)
	if errors.Is(err, store.ErrNotFound) {
		return "", nil
	}
	return id, err
}

// healthRoute answers a supervisor. It checks the database only: a restart does
// not bring Kafka or Lichess back.
const healthRoute = "GET /healthz"

func (s *site) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), healthWait)
	defer cancel()
	status, text := http.StatusOK, "ok"
	if err := s.Store.Ping(ctx); err != nil {
		status, text = http.StatusServiceUnavailable, "database unavailable"
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	io.WriteString(w, text)
}

func (s *site) home(w http.ResponseWriter, r *http.Request) {
	user, err := s.user(r)
	if err != nil {
		s.broken(w, "read session", err)
		return
	}
	s.render(w, http.StatusOK, "home", page{Title: "Zugzwang", SignedIn: user != ""})
}

func (s *site) about(w http.ResponseWriter, r *http.Request) {
	user, err := s.user(r)
	if err != nil {
		s.broken(w, "read session", err)
		return
	}
	s.render(w, http.StatusOK, "about", page{Title: "About Zugzwang", SignedIn: user != ""})
}

func (s *site) showExample(w http.ResponseWriter, r *http.Request) {
	user, err := s.user(r)
	if err != nil {
		s.broken(w, "read session", err)
		return
	}
	s.render(w, http.StatusOK, "example", page{Title: "Zugzwang example", SignedIn: user != "", Data: s.example})
}

func (s *site) login(w http.ResponseWriter, r *http.Request) {
	state, verifier, url := s.Lichess.Begin()
	if err := s.Cookies.StartLogin(w, state, verifier); err != nil {
		s.broken(w, "start sign-in", err)
		return
	}
	s.Metrics.signInStarted()
	http.Redirect(w, r, url, http.StatusSeeOther)
}

func (s *site) callback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	verifier, err := s.Cookies.FinishLogin(w, r, q.Get("state"))
	if err != nil {
		s.message(w, http.StatusBadRequest, "Sign-in expired", "This sign-in link is old or belongs to another browser. Please start again from the home page.")
		return
	}
	if q.Get("error") != "" || q.Get("code") == "" {
		s.message(w, http.StatusOK, "Sign-in cancelled", "Lichess did not grant access, so nothing was stored.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), signInWait)
	defer cancel()
	token, err := s.Lichess.Exchange(ctx, q.Get("code"), verifier)
	if err != nil {
		s.signInFailed(w, err)
		return
	}
	user, err := s.Lichess.AccountID(ctx, token)
	if err != nil {
		s.revoke(context.WithoutCancel(r.Context()), []string{token})
		s.signInFailed(w, err)
		return
	}
	hash, expires := s.Cookies.StartSession(w)
	replaced, err := s.Store.SignIn(ctx, user, s.Sealer.Seal([]byte(token), user), hash, expires)
	if err != nil {
		s.Cookies.EndSession(w)
		s.revoke(context.WithoutCancel(r.Context()), []string{token})
		s.broken(w, "store sign-in", err)
		return
	}
	s.Metrics.signInFinished()
	// A second sign-in gets a new token; the one it replaces would otherwise stay
	// valid at Lichess with no row left to revoke it from.
	if old, err := s.Sealer.Open(replaced, user); err == nil && string(old) != token {
		s.revoke(context.WithoutCancel(r.Context()), []string{string(old)})
	}
	if !s.Importer.Start(user) {
		s.message(w, http.StatusServiceUnavailable, "Many imports are waiting", "You are signed in, but the import queue is full. Please sign in again later to import your games.")
		return
	}
	slog.Info("signed in")
	http.Redirect(w, r, "/profile", http.StatusSeeOther)
}

func (s *site) signInFailed(w http.ResponseWriter, err error) {
	slog.Warn("sign-in failed", "error", err)
	if errors.Is(err, auth.ErrBusy) {
		s.message(w, http.StatusServiceUnavailable, "Lichess is busy", "Zugzwang sends Lichess one request at a time, and another import is using it. Please try again in a few minutes.")
		return
	}
	s.message(w, http.StatusBadGateway, "Sign-in did not finish", "Lichess did not confirm the sign-in. Please try again.")
}

// revoke ends tokens at Lichess within revokeWait, or ctx's deadline if that is
// sooner, and reports whether every one is now dead. A caller that must go on
// after the browser leaves passes a context that ignores that.
func (s *site) revoke(ctx context.Context, tokens []string) bool {
	ctx, cancel := context.WithTimeout(ctx, revokeWait)
	defer cancel()
	ok := true
	for _, t := range tokens {
		if err := s.Lichess.Revoke(ctx, t); err != nil {
			slog.Warn("revoke token", "error", err)
			ok = false
		}
	}
	return ok
}

// postUser is the start of every signed-in POST: the Origin check, then the
// session. It writes the refusal itself and reports false.
func (s *site) postUser(w http.ResponseWriter, r *http.Request) (string, bool) {
	if o := r.Header.Get("Origin"); o != "" && o != s.BaseURL {
		s.message(w, http.StatusForbidden, "Request refused", "This request did not come from Zugzwang.")
		return "", false
	}
	user, err := s.user(r)
	if err != nil {
		s.broken(w, "read session", err)
		return "", false
	}
	if user == "" {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return "", false
	}
	return user, true
}

// reimport runs one site's import again for the signed-in player. The site is
// a fixed name from the form, never an account name (D10, D78).
func (s *site) reimport(w http.ResponseWriter, r *http.Request) {
	user, ok := s.postUser(w, r)
	if !ok {
		return
	}
	site := r.PostFormValue("site")
	if site != history.SiteLichess && !(site == history.SiteChessCom && s.IsOwner(user)) {
		s.message(w, http.StatusBadRequest, "Unknown site", "Zugzwang cannot import that site for you.")
		return
	}
	if s.Importer.Status(user).Active() {
		s.message(w, http.StatusConflict, "An import is already running", "Wait for it to finish, then retry from your profile.")
		return
	}
	if !s.Importer.Start(user, site) {
		s.message(w, http.StatusServiceUnavailable, "Many imports are waiting", "The import queue is full. Please try again later.")
		return
	}
	http.Redirect(w, r, "/profile", http.StatusSeeOther)
}

// deleteAccount is "Sign out and delete my data": stop the import, revoke the
// token, delete every row, drop the cookie. The rows go even if Lichess does not
// answer; the page then says the token is still listed there. If the rows cannot
// be deleted in time, the sign-in stays, so that a second press can finish.
func (s *site) deleteAccount(w http.ResponseWriter, r *http.Request) {
	// SameSite=Lax already keeps other sites' posts signed out. This also stops
	// another port on the same host, which counts as the same site.
	user, ok := s.postUser(w, r)
	if !ok {
		return
	}
	s.Importer.Cancel(user) // also frees the request slot the revoke needs
	// A browser that goes away does not stop a deletion, but a stalled database
	// must not hold the request for ever.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), s.deleteWait)
	defer cancel()
	revoked := false
	if sealed, err := s.Store.Token(ctx, user); err == nil {
		if token, err := s.Sealer.Open(sealed, user); err == nil {
			revoked = s.revoke(ctx, []string{string(token)})
		}
	}
	if err := s.Store.DeleteUser(ctx, user); err != nil {
		slog.Error("delete user", "error", err)
		s.message(w, http.StatusInternalServerError, "Not everything was deleted",
			"Zugzwang could not delete all of your data just now. Please wait a minute, then open your profile and press \"Sign out and delete my data\" again.")
		return
	}
	s.Cookies.EndSession(w)
	slog.Info("account deleted", "token_revoked", revoked)
	text := "Your games, profile and sign-in were deleted, and Zugzwang's access to your Lichess account was revoked."
	if !revoked {
		text = "Your games, profile and sign-in were deleted. Lichess did not confirm that access was revoked, so please remove Zugzwang under Preferences, API access tokens, on lichess.org."
	}
	s.message(w, http.StatusOK, "Signed out", text)
}

func (s *site) profile(w http.ResponseWriter, r *http.Request) {
	user, err := s.user(r)
	if err != nil {
		s.broken(w, "read session", err)
		return
	}
	if user == "" {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	status := s.Importer.Status(user)
	view := profileView{Player: user, Active: status.Active(), Progress: progress(status)}
	sites := []section{{Site: history.SiteLichess, Title: "Lichess", Account: user}}
	if s.IsOwner(user) { // D78: the only place a Chess.com account appears
		sites = append(sites, section{Site: history.SiteChessCom, Title: "Chess.com", Account: s.OwnerChessCom})
	}
	for _, sec := range sites {
		cells, computed, err := s.Store.Profile(r.Context(), user, sec.Site)
		if err != nil {
			s.broken(w, "read profile", err)
			return
		}
		sec.Error = status.Err[sec.Site]
		sec.fill(cells, computed)
		view.Sections = append(view.Sections, sec)
	}
	refresh := 0
	if view.Active {
		refresh = importRefresh
	}
	s.render(w, http.StatusOK, "profile", page{Title: "Your profile", SignedIn: true, Refresh: refresh, Data: view})
}

// secured sets the headers every response carries. The policy allows this site's
// own stylesheet, images and forms and nothing else: no scripts at all.
func (s *site) secured(next http.Handler) http.Handler {
	https := strings.HasPrefix(s.BaseURL, "https://")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; img-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin") // the callback URL holds the code
		if https {
			h.Set("Strict-Transport-Security", "max-age=31536000") // a year of https only
		}
		next.ServeHTTP(w, r)
	})
}

// modernTLS refuses visitors whose connection to CloudFront is older than TLS
// 1.2. On its free address CloudFront accepts TLS 1.0 and has no setting for it.
func (s *site) modernTLS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.BehindCloudFront {
			switch version, _, _ := strings.Cut(r.Header.Get("CloudFront-Viewer-TLS"), ":"); version {
			case "SSLv3", "TLSv1", "TLSv1.1":
				s.message(w, http.StatusForbidden, "Browser too old", "This browser's connection is not secure enough for Zugzwang. Please use a newer one.")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

// logged writes one line per request with the route's pattern, never the URL:
// the callback's query holds the authorization code, and a path can hold anything.
// Health checks come every few seconds and are left out of the log. Every
// request is counted in m under the same pattern.
func logged(m *Metrics, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{w, http.StatusOK}
		next.ServeHTTP(sw, r)
		took := time.Since(start)
		m.request(r.Pattern, sw.status, took)
		if r.Pattern == healthRoute {
			return
		}
		slog.Info("request", "route", r.Pattern, "status", sw.status, "duration", took.Round(time.Millisecond))
	})
}
