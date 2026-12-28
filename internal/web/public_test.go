package web

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ryanphan07/zugzwang/internal/auth"
)

// publicSite is the site with no database: these tests touch none of its pages
// that read one. lichess answers every sign-in call with a refusal and counts it.
func publicSite(t *testing.T, change func(*Options)) (h http.Handler, lichess *atomic.Int32) {
	t.Helper()
	lichess = new(atomic.Int32)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		lichess.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	t.Cleanup(srv.Close)
	sealer, err := auth.NewSealer(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	o := Options{
		BaseURL: "https://site.test", Lichess: auth.NewLichess(srv.URL, "https://site.test", http.DefaultTransport),
		Cookies: &auth.Cookies{Sealer: sealer, Secure: true, Now: time.Now},
	}
	if change != nil {
		change(&o)
	}
	h, err = New(o)
	if err != nil {
		t.Fatal(err)
	}
	return h, lichess
}

func ask(h http.Handler, path string, header map[string]string, cookies ...*http.Cookie) *http.Response {
	r := httptest.NewRequest(http.MethodGet, path, nil)
	for k, v := range header {
		r.Header.Set(k, v)
	}
	for _, c := range cookies {
		r.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec.Result()
}

func TestSecurityHeadersOnEveryResponse(t *testing.T) {
	h, _ := publicSite(t, nil)
	for path, status := range map[string]int{
		"/": 200, "/about": 200, "/nothing-here": 404, "/static/style.css": 200, "/static/none.css": 404,
		"/auth/login": 303, auth.CallbackPath: 400,
	} {
		resp := ask(h, path, nil)
		if resp.StatusCode != status {
			t.Errorf("%s = %d, want %d", path, resp.StatusCode, status)
		}
		for name, want := range map[string]string{
			"Strict-Transport-Security": "max-age=31536000",
			"X-Content-Type-Options":    "nosniff",
			"Referrer-Policy":           "same-origin",
			"Content-Security-Policy":   "default-src 'none'; style-src 'self'; img-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'",
		} {
			if got := resp.Header.Get(name); got != want {
				t.Errorf("%s: %s = %q, want %q", path, name, got, want)
			}
		}
	}

	// On http a browser must not be told to insist on https.
	h, _ = publicSite(t, func(o *Options) { o.BaseURL = "http://localhost:8080" })
	if got := ask(h, "/", nil).Header.Get("Strict-Transport-Security"); got != "" {
		t.Errorf("an http site sends HSTS %q", got)
	}
}

func TestOnlyStaticFilesMayBeCached(t *testing.T) {
	h, _ := publicSite(t, nil)
	for path, want := range map[string]string{
		"/static/style.css": "public, max-age=300",
		"/static/none.css":  "", // a missing file must not stay missing
		"/":                 "no-store",
		"/about":            "no-store",
		"/nothing-here":     "no-store",
	} {
		if got := ask(h, path, nil).Header.Get("Cache-Control"); got != want {
			t.Errorf("%s: Cache-Control = %q, want %q", path, got, want)
		}
	}
}

func TestOldTLSIsRefused(t *testing.T) {
	h, _ := publicSite(t, func(o *Options) { o.BehindCloudFront = true })
	for value, want := range map[string]int{
		"TLSv1:ECDHE-RSA-AES256-SHA:fullHandshake":             403,
		"TLSv1.1:ECDHE-RSA-AES128-SHA256:fullHandshake":        403,
		"TLSv1.2:ECDHE-RSA-AES128-GCM-SHA256:connectionReused": 200,
		"TLSv1.3:TLS_AES_128_GCM_SHA256:sessionResumed":        200,
	} {
		if got := ask(h, "/about", map[string]string{"CloudFront-Viewer-TLS": value}).StatusCode; got != want {
			t.Errorf("%s = %d, want %d", value, got, want)
		}
	}
}

func from(address string) map[string]string {
	return map[string]string{"CloudFront-Viewer-Address": address}
}

func TestSignInLimit(t *testing.T) {
	now := time.Now()
	h, lichess := publicSite(t, func(o *Options) {
		o.BehindCloudFront = true
		o.Now = func() time.Time { return now }
	})
	for i := range signInMax {
		if got := ask(h, "/auth/login", from(fmt.Sprintf("198.51.100.10:%d", 1000+i))).StatusCode; got != http.StatusSeeOther {
			t.Fatalf("sign-in %d = %d", i+1, got)
		}
	}
	if got := ask(h, "/auth/login", from("198.51.100.10:9")).StatusCode; got != http.StatusTooManyRequests {
		t.Errorf("a flood of /auth/login = %d, want 429", got)
	}
	if got := ask(h, auth.CallbackPath, from("198.51.100.10:9")).StatusCode; got != http.StatusTooManyRequests {
		t.Errorf("the callback after a flood = %d, want 429", got)
	}
	if got := ask(h, "/about", from("198.51.100.10:9")).StatusCode; got != http.StatusOK {
		t.Errorf("another page after a flood = %d, want 200", got)
	}
	if got := ask(h, "/auth/login", from("198.51.100.11:9")).StatusCode; got != http.StatusSeeOther {
		t.Errorf("another visitor = %d, want 303", got)
	}
	now = now.Add(signInWindow)
	if got := ask(h, "/auth/login", from("198.51.100.10:9")).StatusCode; got != http.StatusSeeOther {
		t.Errorf("the next window = %d, want 303", got)
	}
	if n := lichess.Load(); n != 0 {
		t.Errorf("/auth/login called Lichess %d times", n)
	}
}

// One login cookie can be sent to the callback again and again, each time with a
// made-up code, and every one of those reaches Lichess until the limit stops it.
func TestReplayedCallbacksCannotHoldTheLichessSlot(t *testing.T) {
	h, lichess := publicSite(t, func(o *Options) { o.BehindCloudFront = true })
	visitor := from("198.51.100.10:46532")
	login := ask(h, "/auth/login", visitor)
	to, err := login.Location()
	if err != nil {
		t.Fatal(err)
	}
	for range 3 * signInMax {
		ask(h, auth.CallbackPath+"?code=made-up&state="+to.Query().Get("state"), visitor, login.Cookies()...)
	}
	if n := lichess.Load(); n != signInMax-1 {
		t.Errorf("Lichess was called %d times, want %d", n, signInMax-1)
	}
}

func TestVisitor(t *testing.T) {
	const remote = "192.0.2.7:5000"
	for _, tt := range []struct {
		name, header string
		behind       bool
		want         string
	}{
		{"direct", "", false, "192.0.2.7/32"},
		{"a forged header on a direct connection", "198.51.100.10:1", false, "192.0.2.7/32"},
		{"IPv4", "198.51.100.10:46532", true, "198.51.100.10/32"},
		{"IPv6", "2001:db8:1:2:3:4:5:6:46532", true, "2001:db8:1:2::/64"},
		{"IPv6 in brackets", "[2001:db8:1:2::9]:46532", true, "2001:db8:1:2::/64"},
		{"no header", "", true, "invalid Prefix"},
		{"not an address", "x", true, "invalid Prefix"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r.RemoteAddr = remote
			if tt.header != "" {
				r.Header.Set("CloudFront-Viewer-Address", tt.header)
			}
			if got := (&site{Options: Options{BehindCloudFront: tt.behind}}).visitor(r).String(); got != tt.want {
				t.Errorf("visitor = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestLimiterMemoryIsBounded(t *testing.T) {
	var l limiter
	now := time.Now()
	address := func(i int) netip.Prefix {
		return netip.PrefixFrom(netip.AddrFrom4([4]byte{10, byte(i >> 16), byte(i >> 8), byte(i)}), 32)
	}
	for i := range signInVisitors + 5 {
		if got, want := l.allow(address(i), now), i < signInVisitors; got != want {
			t.Fatalf("visitor %d allowed = %t", i, got)
		}
	}
	if len(l.seen) != signInVisitors {
		t.Errorf("%d visitors remembered", len(l.seen))
	}
	if !l.allow(address(0), now) {
		t.Error("a visitor already counted is refused when the table is full")
	}
}

// The policy allows no inline style and no script, so no page may use one.
func TestTemplatesFitTheContentPolicy(t *testing.T) {
	pages, err := files.ReadDir("templates")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pages {
		text, err := files.ReadFile("templates/" + p.Name())
		if err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{"<script", "<style", " style=", "<img", "<iframe", " onclick="} {
			if strings.Contains(string(text), bad) {
				t.Errorf("%s contains %q, which the content security policy blocks", p.Name(), bad)
			}
		}
	}
}
