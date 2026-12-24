package sources

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRoundTripSharesSlotAndUserAgent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		io.WriteString(w, r.Method+" "+r.Header.Get("User-Agent")+" "+string(body))
	}))
	defer srv.Close()
	c := New("dev@zugzwang.test")
	hc := &http.Client{Transport: c}

	resp, err := hc.Post(srv.URL, "text/plain", strings.NewReader("sent"))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(resp.Body)
	if s := string(got); !strings.HasPrefix(s, "POST Zugzwang/") || !strings.Contains(s, "dev@zugzwang.test") || !strings.HasSuffix(s, " sent") {
		t.Errorf("server saw %q", s)
	}

	// The body is still open, so a Get must wait for the slot.
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := c.Get(ctx, srv.URL); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Get while a RoundTrip body is open = %v, want it to wait", err)
	}
	resp.Body.Close()
	next, err := c.Get(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	next.Body.Close()
}

// A 429 makes the next request wait 60 s, whichever method got it and even if
// the request that was waiting is cancelled.
func TestRateLimitOutlivesTheRequest(t *testing.T) {
	status := http.StatusTooManyRequests
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
	defer srv.Close()

	var waits []time.Duration
	var sleepErr error
	c := New("dev@zugzwang.test").WithSleep(func(_ context.Context, d time.Duration) error {
		waits = append(waits, d)
		return sleepErr
	})
	hc := &http.Client{Transport: c}

	resp, err := hc.Get(srv.URL)
	if err != nil || resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("RoundTrip on a 429 = %v, %v; want the response back", resp, err)
	}
	resp.Body.Close()
	if len(waits) != 0 {
		t.Fatalf("RoundTrip waited %v itself", waits)
	}

	sleepErr = context.Canceled // the next caller gives up mid-wait
	if _, err := c.Get(context.Background(), srv.URL); !errors.Is(err, context.Canceled) {
		t.Fatalf("Get = %v, want cancelled", err)
	}

	sleepErr, status = nil, http.StatusOK
	for range 2 {
		ok, err := c.Get(context.Background(), srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		ok.Body.Close()
	}
	if len(waits) != 2 || waits[1] != time.Minute {
		t.Errorf("waits = %v, want the cancelled one and then exactly one full 1m", waits)
	}
}

// An open stream holds no slot, and a 429 on one pauses every later request.
func TestStreamFreesTheSlotAndKeepsThePause(t *testing.T) {
	limit := make(chan struct{}, 1)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/stream":
			w.(http.Flusher).Flush() // headers now, body later
			select {
			case <-release:
				io.WriteString(w, "event "+r.Header.Get("User-Agent"))
			case <-r.Context().Done():
			}
		case "/limited":
			select {
			case limit <- struct{}{}:
				w.WriteHeader(http.StatusTooManyRequests)
			default:
			}
		}
	}))
	defer srv.Close()
	var waits []time.Duration
	c := testClient(&waits)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	open := func(path string) *http.Response {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := c.Stream(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	stream := open("/stream")
	defer stream.Body.Close()
	other := open("/stream") // two at once
	defer other.Body.Close()

	limited := open("/limited")
	limited.Body.Close()
	if limited.StatusCode != http.StatusTooManyRequests || len(waits) != 0 {
		t.Fatalf("status %d after %v; want the 429 back without a wait", limited.StatusCode, waits)
	}
	after := open("/limited")
	after.Body.Close()
	if len(waits) != 1 || waits[0] != time.Minute {
		t.Errorf("waits before the next stream = %v, want one of 1m", waits)
	}
	resp, err := c.Get(ctx, srv.URL+"/ok") // the streams are still open
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	close(release)
	if got, err := io.ReadAll(stream.Body); err != nil || !strings.HasPrefix(string(got), "event Zugzwang/") {
		t.Errorf("read %q, %v from the stream", got, err)
	}
}
