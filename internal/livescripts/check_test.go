package livescripts

import (
	"bufio"
	"crypto/tls"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// sniffed serves https and plain http on one port, as CloudFront's one host
// name does on two: a TLS connection starts with the byte 0x16.
type sniffed struct {
	net.Listener
	config *tls.Config
}

type peeked struct {
	net.Conn
	r io.Reader
}

func (p peeked) Read(b []byte) (int, error) { return p.r.Read(b) }

func (l sniffed) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	r := bufio.NewReader(c)
	first, err := r.Peek(1)
	if err == nil && first[0] == 0x16 {
		return tls.Server(peeked{c, r}, l.config), nil
	}
	return peeked{c, r}, nil
}

// fakeSite answers as the live site should, except for what fault breaks.
func fakeSite(fault string, https bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secure := r.TLS != nil
		if https && !secure && fault != "no redirect" {
			http.Redirect(w, r, "https://"+r.Host+r.URL.Path, http.StatusMovedPermanently)
			return
		}
		h := w.Header()
		if fault != "no csp" {
			h.Set("Content-Security-Policy", "default-src 'none'; style-src 'self'")
		}
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		if secure && fault != "no hsts" {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		switch r.URL.Path {
		case "/healthz":
			io.WriteString(w, "ok")
		case "/", "/about":
			if fault != "no notice" {
				io.WriteString(w, "Zugzwang is not affiliated with Chess.com or Lichess.")
			}
		case "/auth/login":
			scheme := "http"
			if secure {
				scheme = "https"
			}
			back := scheme + "://" + r.Host + "/auth/callback"
			if fault == "wrong callback" {
				back = "http://localhost:8080/auth/callback"
			}
			q := url.Values{"client_id": {"zugzwang"}, "redirect_uri": {back}, "state": {"s"}}
			http.Redirect(w, r, "https://lichess.org/oauth?"+q.Encode(), http.StatusFound)
		case "/metrics":
			if fault != "public metrics" {
				http.NotFound(w, r)
			}
		default:
			http.NotFound(w, r)
		}
	})
}

func liveCheck(t *testing.T, env []string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("bash", append([]string{"../../scripts/live-check.sh"}, args...)...)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestLiveCheck(t *testing.T) {
	// Read here so that go test's cache sees a changed script.
	if _, err := os.ReadFile("../../scripts/live-check.sh"); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		fault string // what the fake site gets wrong
		fails string // the line that must say FAIL
	}{
		{"", ""},
		{"no redirect", "http redirects"},
		{"no csp", "header content-security-policy"},
		{"no hsts", "header strict-transport-security"},
		{"no notice", "page /about"},
		{"wrong callback", "/auth/login"},
		{"public metrics", "/metrics"},
	}
	// Borrow httptest's certificate, which is for 127.0.0.1, and trust it.
	lender := httptest.NewTLSServer(http.NotFoundHandler())
	defer lender.Close()
	cert := filepath.Join(t.TempDir(), "cert.pem")
	block := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: lender.Certificate().Raw})
	if err := os.WriteFile(cert, block, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range tests {
		t.Run(tc.fault, func(t *testing.T) {
			server := httptest.NewUnstartedServer(fakeSite(tc.fault, true))
			server.Listener = sniffed{server.Listener, lender.TLS.Clone()}
			server.Start()
			defer server.Close()
			address := "https://" + server.Listener.Addr().String()

			out, err := liveCheck(t, []string{"CURL_CA_BUNDLE=" + cert}, address)
			if tc.fails == "" {
				if err != nil || strings.Contains(out, "FAIL") || strings.Contains(out, "SKIP") {
					t.Fatalf("a good site: %v\n%s", err, out)
				}
				return
			}
			if err == nil || !strings.Contains(out, "FAIL  "+tc.fails) {
				t.Fatalf("want exit 1 and FAIL %q, got %v\n%s", tc.fails, err, out)
			}
		})
	}

	t.Run("untrusted certificate", func(t *testing.T) {
		server := httptest.NewTLSServer(fakeSite("", true))
		defer server.Close()
		out, err := liveCheck(t, nil, server.URL)
		if err == nil || !strings.Contains(out, "FAIL  certificate") {
			t.Fatalf("want FAIL certificate, got %v\n%s", err, out)
		}
	})

	t.Run("no certificate", func(t *testing.T) {
		server := httptest.NewServer(fakeSite("", false))
		defer server.Close()
		out, err := liveCheck(t, nil, "--no-certificate", server.URL+"/")
		if err != nil || strings.Count(out, "SKIP") != 3 || strings.Contains(out, "FAIL") {
			t.Fatalf("over http: %v\n%s", err, out)
		}
		// Without the flag, plain http is refused, not checked.
		if out, err := liveCheck(t, nil, server.URL); err == nil || !strings.Contains(out, "usage") {
			t.Fatalf("want a usage error for http, got %v\n%s", err, out)
		}
	})
}
