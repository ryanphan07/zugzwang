package auth

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ryanphan07/zugzwang/internal/sources"
	_ "github.com/ryanphan07/zugzwang/internal/testflag" // defines -update
)

const token = "lio_test-token-never-logged"

func sealer(t *testing.T, fill byte) *Sealer {
	t.Helper()
	s, err := NewSealer(bytes.Repeat([]byte{fill}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSealer(t *testing.T) {
	if _, err := NewSealer(make([]byte, 16)); err == nil {
		t.Error("a 16-byte key was accepted; AES-256 needs 32")
	}
	s := sealer(t, 1)
	a, b := s.Seal([]byte(token), "ann"), s.Seal([]byte(token), "ann")
	if bytes.Equal(a, b) {
		t.Error("two seals of one token are equal: the nonce is reused")
	}
	if bytes.Contains(a, []byte("lio_")) {
		t.Error("the sealed token holds plain text")
	}
	if got, err := s.Open(a, "ann"); err != nil || string(got) != token {
		t.Errorf("Open = %q, %v", got, err)
	}
	changed := append([]byte(nil), a...)
	changed[len(changed)-1] ^= 1
	for name, open := range map[string]func() ([]byte, error){
		"another user's row": func() ([]byte, error) { return s.Open(a, "bob") },
		"another key":        func() ([]byte, error) { return sealer(t, 2).Open(a, "ann") },
		"a changed byte":     func() ([]byte, error) { return s.Open(changed, "ann") },
		"nothing":            func() ([]byte, error) { return s.Open(nil, "ann") },
	} {
		if got, err := open(); err == nil {
			t.Errorf("%s opened to %q", name, got)
		}
	}
}

// carry returns a request with the cookies w set.
func carry(w *httptest.ResponseRecorder) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	for _, c := range w.Result().Cookies() {
		r.AddCookie(c)
	}
	return r
}

func TestLoginCookie(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	c := &Cookies{Sealer: sealer(t, 1), Now: func() time.Time { return now }}
	w := httptest.NewRecorder()
	if err := c.StartLogin(w, "state-1", "verifier-1"); err != nil {
		t.Fatal(err)
	}
	ck := w.Result().Cookies()[0]
	if !ck.HttpOnly || ck.SameSite != http.SameSiteLaxMode || ck.Secure || ck.MaxAge != 600 || ck.Path != "/auth/" {
		t.Errorf("login cookie = %+v", ck)
	}
	r := carry(w)

	done := httptest.NewRecorder()
	if v, err := c.FinishLogin(done, r, "state-1"); err != nil || v != "verifier-1" {
		t.Errorf("FinishLogin = %q, %v", v, err)
	}
	if left := done.Result().Cookies(); len(left) != 1 || left[0].MaxAge != -1 {
		t.Errorf("the login cookie was not removed: %+v", left)
	}
	if _, err := c.FinishLogin(httptest.NewRecorder(), r, "state-2"); !errors.Is(err, ErrState) {
		t.Errorf("state mismatch = %v, want ErrState", err)
	}
	if _, err := c.FinishLogin(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil), "state-1"); !errors.Is(err, ErrState) {
		t.Errorf("no cookie = %v, want ErrState", err)
	}
	now = now.Add(10 * time.Minute) // a browser may keep the cookie past its life
	if _, err := c.FinishLogin(httptest.NewRecorder(), r, "state-1"); !errors.Is(err, ErrState) {
		t.Errorf("expired = %v, want ErrState", err)
	}
}

func TestSessionCookie(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	c := &Cookies{Sealer: sealer(t, 1), Secure: true, Now: func() time.Time { return now }}
	w := httptest.NewRecorder()
	hash, expires := c.StartSession(w)
	ck := w.Result().Cookies()[0]
	if !ck.HttpOnly || !ck.Secure || ck.SameSite != http.SameSiteLaxMode || ck.Path != "/" {
		t.Errorf("session cookie = %+v", ck)
	}
	if !expires.Equal(now.AddDate(0, 0, 30)) {
		t.Errorf("expires %v, want 30 days on", expires)
	}
	id, _ := base64.RawURLEncoding.DecodeString(ck.Value)
	if sum := sha256.Sum256(id); len(id) != 32 || !bytes.Equal(hash, sum[:]) {
		t.Error("the stored value is not the sha256 of a 32-byte ID")
	}
	if !bytes.Equal(c.Session(carry(w)), hash) {
		t.Error("Session does not read back the same hash")
	}
	bad := httptest.NewRequest(http.MethodGet, "/", nil)
	bad.AddCookie(&http.Cookie{Name: sessionCookie, Value: "short"})
	if c.Session(bad) != nil {
		t.Error("a malformed session cookie was accepted")
	}
}

// fakeLichess replays the documented responses of /api/token and /api/account.
type fakeLichess struct {
	status  int // answer everything with this, if set
	form    url.Values
	revoked []string
}

func (f *fakeLichess) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if f.status != 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(f.status)
		io.WriteString(w, `{"error":"invalid_grant","error_description":"`+token+`"}`)
		return
	}
	switch r.Method + " " + r.URL.Path {
	case "POST /api/token":
		r.ParseForm()
		f.form = r.PostForm
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"token_type":"Bearer","access_token":"`+token+`","expires_in":31536000}`)
	case "GET /api/account":
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		io.WriteString(w, `{"id":"bobby","username":"Bobby","perfs":{}}`)
	case "DELETE /api/token":
		f.revoked = append(f.revoked, r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func client(t *testing.T, f *fakeLichess) *Lichess {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return NewLichess(srv.URL, "http://localhost:8080", sources.New("dev@zugzwang.test"))
}

func TestPKCERoundTrip(t *testing.T) {
	f := &fakeLichess{}
	l := client(t, f)
	ctx := context.Background()

	state, verifier, to := l.Begin()
	u, err := url.Parse(to)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(verifier))
	for k, want := range map[string]string{
		"response_type": "code", "client_id": "zugzwang", "redirect_uri": "http://localhost:8080/auth/callback",
		"code_challenge_method": "S256", "code_challenge": base64.RawURLEncoding.EncodeToString(sum[:]),
		"scope": "challenge:read", "state": state,
	} {
		if got := u.Query().Get(k); got != want {
			t.Errorf("authorize %s = %q, want %q", k, got, want)
		}
	}
	if u.Path != "/oauth" || strings.Contains(to, verifier) {
		t.Errorf("authorize URL %s has the wrong path or shows the verifier", to)
	}
	if s2, v2, _ := l.Begin(); s2 == state || v2 == verifier {
		t.Error("two sign-ins share a state or verifier")
	}

	got, err := l.Exchange(ctx, "liu_code", verifier)
	if err != nil || got != token {
		t.Fatalf("Exchange = %q, %v", got, err)
	}
	for k, want := range map[string]string{
		"grant_type": "authorization_code", "code": "liu_code", "code_verifier": verifier,
		"redirect_uri": "http://localhost:8080/auth/callback", "client_id": "zugzwang",
	} {
		if f.form.Get(k) != want {
			t.Errorf("token request %s = %q, want %q", k, f.form.Get(k), want)
		}
	}
	if f.form.Has("client_secret") {
		t.Error("a client_secret was sent; a public client has none")
	}

	if id, err := l.AccountID(ctx, got); err != nil || id != "bobby" {
		t.Errorf("AccountID = %q, %v", id, err)
	}
	if err := l.Revoke(ctx, got); err != nil || len(f.revoked) != 1 || f.revoked[0] != "Bearer "+token {
		t.Errorf("Revoke = %v, server saw %v", err, f.revoked)
	}
}

func TestLichessErrors(t *testing.T) {
	ctx := context.Background()
	for _, tt := range []struct {
		status   int
		busy     bool
		revokeOK bool
	}{{400, false, false}, {401, false, true}, {429, true, false}, {500, false, false}} {
		// A new client each time: after a 429 the next request waits 60 s (D2).
		_, exchange := client(t, &fakeLichess{status: tt.status}).Exchange(ctx, "liu_code", "verifier")
		_, account := client(t, &fakeLichess{status: tt.status}).AccountID(ctx, token)
		revoke := client(t, &fakeLichess{status: tt.status}).Revoke(ctx, token)
		if exchange == nil || account == nil || (revoke == nil) != tt.revokeOK {
			t.Errorf("status %d: exchange %v, account %v, revoke %v", tt.status, exchange, account, revoke)
		}
		for _, err := range []error{exchange, account, revoke} {
			if err == nil {
				continue
			}
			if errors.Is(err, ErrBusy) != tt.busy {
				t.Errorf("status %d: %v, busy want %t", tt.status, err, tt.busy)
			}
			if strings.Contains(err.Error(), token) || strings.Contains(err.Error(), "liu_code") {
				t.Errorf("status %d: the error holds a secret: %v", tt.status, err)
			}
		}
	}
}
