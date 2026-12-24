package web

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/ryanphan07/zugzwang/internal/store"
	"github.com/ryanphan07/zugzwang/internal/store/storetest"
)

// proxy passes connections on to Postgres until it is stalled; then they stay
// open and nothing answers, as on a host that hangs.
type proxy struct {
	addr string

	mu      sync.Mutex
	stalled bool
	conns   []net.Conn
}

func newProxy(t *testing.T, target string) *proxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &proxy{addr: ln.Addr().String()}
	go func() {
		for {
			in, err := ln.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", target)
			if err != nil {
				in.Close()
				continue
			}
			p.mu.Lock()
			p.conns = append(p.conns, in, out)
			p.mu.Unlock()
			go p.pass(out, in)
			go p.pass(in, out)
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		p.mu.Lock()
		defer p.mu.Unlock()
		for _, c := range p.conns {
			c.Close()
		}
	})
	return p
}

func (p *proxy) pass(to, from net.Conn) {
	buf := make([]byte, 32<<10)
	for {
		n, err := from.Read(buf)
		if err != nil {
			to.Close()
			return
		}
		p.mu.Lock()
		stalled := p.stalled
		p.mu.Unlock()
		if !stalled {
			to.Write(buf[:n]) // an error shows up at the next Read
		}
	}
}

func (p *proxy) stall() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stalled = true
}

func TestHealth(t *testing.T) {
	w := newWorld(t, "")
	health := func() (int, string) {
		t.Helper()
		resp, err := http.Get(w.url + "/healthz")
		if err != nil {
			t.Fatal(err)
		}
		if ct, cc := resp.Header.Get("Content-Type"), resp.Header.Get("Cache-Control"); !strings.HasPrefix(ct, "text/plain") || cc != "no-store" {
			t.Errorf("Content-Type %q, Cache-Control %q", ct, cc)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, string(body)
	}
	if status, body := health(); status != http.StatusOK || body != "ok" {
		t.Errorf("healthz = %d %q", status, body)
	}
	w.get("/about")
	if log := w.logs.String(); !strings.Contains(log, "GET /about") || strings.Contains(log, "healthz") {
		t.Errorf("the request log should have /about and not /healthz:\n%s", log)
	}
	w.store.Close()
	if status, body := health(); status != http.StatusServiceUnavailable || body != "database unavailable" {
		t.Errorf("healthz with the database closed = %d %q", status, body)
	}
}

func TestHealthStalledDatabase(t *testing.T) {
	_, conn := storetest.New(t)
	u, err := url.Parse(conn.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	p := newProxy(t, u.Host)
	u.Host = p.addr
	db, err := store.Open(context.Background(), u.String())
	if err != nil {
		t.Fatal(err)
	}
	// db is not closed: that would wait for the stalled connections.
	h, err := New(Options{Store: db})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(newServer(h).Handler)
	t.Cleanup(srv.Close)
	if status, body, _ := fetch(t, srv.URL+"/healthz", nil); status != http.StatusOK || body != "ok" {
		t.Errorf("healthz through the proxy = %d %q", status, body)
	}
	p.stall()
	status, body, took := fetch(t, srv.URL+"/healthz", nil)
	if status != http.StatusServiceUnavailable || body != "database unavailable" || took >= pageWait {
		t.Errorf("healthz with the database stalled = %d %q after %v, want 503 within %v", status, body, took, pageWait)
	}
}
