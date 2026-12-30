package livescripts

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
)

type answer struct {
	status int
	body   string
}

func TestLiveUptime(t *testing.T) {
	ok := answer{200, "ok"}
	home := answer{200, "<title>Zugzwang</title>\n<p>hello</p>\n"}
	down := answer{503, "database unavailable"}
	tests := []struct {
		name string
		// Each path gives its answers in turn, and then repeats the last.
		health, home []answer
		fails        bool
		want         string
		requests     []string
	}{
		{name: "healthy", health: []answer{ok}, home: []answer{home},
			want: "answered", requests: []string{"/healthz", "/"}},
		{name: "second try works", health: []answer{down, ok}, home: []answer{home},
			want: "on the second try", requests: []string{"/healthz", "/healthz", "/"}},
		{name: "two failures", health: []answer{down}, home: []answer{home}, fails: true,
			want: "failed twice", requests: []string{"/healthz", "/healthz"}},
		{name: "health says more than ok", health: []answer{{200, "ok but"}}, home: []answer{home}, fails: true,
			want: "did not say ok", requests: []string{"/healthz", "/healthz"}},
		{name: "wrong page", health: []answer{ok}, home: []answer{{200, "<p>It works!</p>"}}, fails: true,
			want: "does not say Zugzwang", requests: []string{"/healthz", "/", "/healthz", "/"}},
		{name: "error page", health: []answer{ok}, home: []answer{{502, "Zugzwang"}}, fails: true,
			want: "/ answered 502", requests: []string{"/healthz", "/", "/healthz", "/"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var requests []string
			left := map[string][]answer{"/healthz": tc.health, "/": tc.home}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				requests = append(requests, r.URL.Path)
				answers := left[r.URL.Path]
				if len(answers) == 0 {
					http.NotFound(w, r)
					return
				}
				if len(answers) > 1 {
					left[r.URL.Path] = answers[1:]
				}
				w.WriteHeader(answers[0].status)
				_, _ = io.WriteString(w, answers[0].body)
			}))
			defer server.Close()

			out, err := exec.Command("bash", "../../scripts/live-uptime.sh", server.URL, "0").CombinedOutput()
			if (err != nil) != tc.fails {
				t.Fatalf("err %v, want failure %v\n%s", err, tc.fails, out)
			}
			if exit, isExit := err.(*exec.ExitError); isExit && exit.ExitCode() != 1 {
				t.Errorf("exit %d, want 1", exit.ExitCode())
			}
			if line := string(out); strings.Count(line, "\n") != 1 || !strings.Contains(line, tc.want) {
				t.Errorf("want one line with %q, got:\n%s", tc.want, line)
			}
			mu.Lock()
			defer mu.Unlock()
			// Exact paths, so nothing else (/auth/login above all) was asked for.
			if !slices.Equal(requests, tc.requests) {
				t.Errorf("requested %v, want %v", requests, tc.requests)
			}
		})
	}
}

func TestLiveUptimeIsWired(t *testing.T) {
	workflow, err := os.ReadFile("../../.github/workflows/uptime.yml")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"\n  schedule:\n    - cron: \"17 * * * *\"\n",
		"run: bash scripts/live-uptime.sh \"$LIVE_URL\"\n",
	} {
		if !strings.Contains(string(workflow), want) {
			t.Errorf("uptime.yml lacks %q", want)
		}
	}
}
