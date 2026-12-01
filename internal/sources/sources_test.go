package sources

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/ryanphan07/zugzwang/internal/testflag" // defines -update
)

// testClient records waits instead of sleeping.
func testClient(waits *[]time.Duration) *Client {
	c := New("dev@zugzwang.test")
	c.sleep = func(_ context.Context, d time.Duration) error {
		*waits = append(*waits, d)
		return nil
	}
	return c
}

func TestGet(t *testing.T) {
	tests := []struct {
		name      string
		statuses  []int // one per request; the last repeats
		wantErr   bool
		wantLimit bool
		requests  int32
		waits     int
	}{
		{"ok", []int{200}, false, false, 1, 0},
		{"429 then ok", []int{429, 200}, false, false, 2, 1},
		{"always 429", []int{429}, true, true, maxAttempts, maxAttempts},
		{"not found", []int{404}, true, false, 1, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var n atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if ua := r.Header.Get("User-Agent"); !strings.HasPrefix(ua, "Zugzwang/") || !strings.Contains(ua, "dev@zugzwang.test") {
					t.Errorf("User-Agent %q lacks the project name or contact", ua)
				}
				i := min(int(n.Add(1))-1, len(tt.statuses)-1)
				w.WriteHeader(tt.statuses[i])
				io.WriteString(w, "body")
			}))
			defer srv.Close()

			var waits []time.Duration
			resp, err := testClient(&waits).Get(context.Background(), srv.URL)
			if (err != nil) != tt.wantErr || errors.Is(err, ErrRateLimited) != tt.wantLimit {
				t.Fatalf("Get error = %v", err)
			}
			if resp != nil {
				resp.Body.Close()
			}
			if n.Load() != tt.requests || len(waits) != tt.waits {
				t.Errorf("requests = %d, waits = %d; want %d, %d", n.Load(), len(waits), tt.requests, tt.waits)
			}
			for _, w := range waits {
				if w != time.Minute {
					t.Errorf("waited %v after a 429, want 1m", w)
				}
			}
		})
	}
}

func TestGetOneAtATime(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, "body")
	}))
	defer srv.Close()
	c := New("dev@zugzwang.test")

	first, err := c.Get(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := c.Get(ctx, srv.URL); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("second Get while the first body is open = %v, want it to wait", err)
	}
	first.Body.Close()
	first.Body.Close() // closing twice must not free a second slot

	second, err := c.Get(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	second.Body.Close()
}

func TestGetRangeAndAccept(t *testing.T) {
	data := []byte("0123456789")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ignores-range":
			w.Write(data) // 200 with the whole body
		case "/accept":
			io.WriteString(w, r.Header.Get("Accept"))
		default:
			http.ServeContent(w, r, "f", time.Time{}, bytes.NewReader(data))
		}
	}))
	defer srv.Close()
	c := New("dev@zugzwang.test")
	ctx := context.Background()

	resp, err := c.GetRange(ctx, srv.URL+"/file", 2, 4)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(got) != "234" {
		t.Errorf("range 2-4 = %q, want 234", got)
	}
	if _, err := c.GetRange(ctx, srv.URL+"/ignores-range", 0, 1); err == nil {
		t.Error("a 200 answer to a range request was accepted")
	}
	if _, err := c.GetRange(ctx, srv.URL+"/file", 5, 4); err == nil {
		t.Error("an empty range was accepted")
	}

	resp, err = c.GetAccept(ctx, srv.URL+"/accept", "application/x-chess-pgn")
	if err != nil {
		t.Fatal(err)
	}
	got, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(got) != "application/x-chess-pgn" {
		t.Errorf("Accept sent = %q", got)
	}
}
