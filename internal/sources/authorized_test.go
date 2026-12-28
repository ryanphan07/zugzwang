package sources

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestGetAuthorized(t *testing.T) {
	var got []http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Header.Clone())
		switch {
		case r.URL.Path == "/refused":
			w.WriteHeader(http.StatusUnauthorized)
		case len(got) == 1:
			w.WriteHeader(http.StatusTooManyRequests)
		}
	}))
	defer srv.Close()
	var waits []time.Duration
	c := testClient(&waits)

	resp, err := c.GetAuthorized(context.Background(), srv.URL+"/x", "text/plain", "lio_secret")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(got) != 2 || len(waits) != 1 || waits[0] != time.Minute {
		t.Fatalf("%d requests, waits %v; want a retry after 60 s", len(got), waits)
	}
	for _, h := range got {
		if h.Get("Authorization") != "Bearer lio_secret" || h.Get("Accept") != "text/plain" || !strings.HasPrefix(h.Get("User-Agent"), "Zugzwang/") {
			t.Errorf("headers = %v", h)
		}
	}

	// A refusal, a token no header can carry, and a dead server: none quotes it.
	for url, token := range map[string]string{srv.URL + "/refused": "lio_secret", srv.URL + "/y": "lio_secret\n", "http://127.0.0.1:1": "lio_secret"} {
		_, err := c.GetAuthorized(context.Background(), url, "text/plain", token)
		if err == nil || strings.Contains(err.Error(), "lio_secret") {
			t.Errorf("%s: error = %v", url, err)
		}
	}
}
