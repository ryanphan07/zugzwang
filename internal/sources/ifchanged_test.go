package sources

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestGetIfChanged(t *testing.T) {
	var sent []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent = append(sent, r.Header.Get("If-None-Match"))
		if r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		io.WriteString(w, "body")
	}))
	defer srv.Close()
	c := New("x@example.org")
	// A slot that a 304 left taken would block the next request until this ends.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	resp, err := c.GetIfChanged(ctx, srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	etag := resp.Header.Get("ETag")
	resp.Body.Close()
	if _, err := c.GetIfChanged(ctx, srv.URL, etag); !errors.Is(err, ErrNotModified) {
		t.Fatalf("err = %v, want ErrNotModified", err)
	}
	resp, err = c.Get(ctx, srv.URL)
	if err != nil {
		t.Fatalf("the slot is not free after a 304: %v", err)
	}
	resp.Body.Close()
	if want := []string{"", `"v1"`, ""}; len(sent) != 3 || sent[0] != want[0] || sent[1] != want[1] || sent[2] != want[2] {
		t.Errorf("If-None-Match sent = %q, want %q", sent, want)
	}
}
