package follow_test

import (
	"cmp"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// game is one game on the fake Lichess. A zero result means "1-0" and an empty
// variant "Standard"; "*" is a game still in progress.
type game struct {
	id, white, black, result, variant string
	at                                time.Time
}

func (g game) pgn() string {
	result, variant := cmp.Or(g.result, "1-0"), cmp.Or(g.variant, "Standard")
	return fmt.Sprintf(`[Event "Rated blitz game"]
[Site "https://lichess.org/%s"]
[White "%s"]
[Black "%s"]
[Result "%s"]
[UTCDate "%s"]
[UTCTime "%s"]
[WhiteElo "1500"]
[BlackElo "1490"]
[Variant "%s"]
[TimeControl "180+2"]
[ECO "C50"]
[Opening "Italian Game"]
[Termination "Normal"]

1. e4 {[%%clk 0:03:00]} 1... e5 {[%%clk 0:03:00]} 2. Nf3 {[%%clk 0:02:58]} 2... Nc6 {[%%clk 0:02:55]} %s


`, g.id, g.white, g.black, result, g.at.Format("2006.01.02"), g.at.Format("15:04:05"), variant, result)
}

// lichess is the three endpoints the follower uses, as the API documents them:
// the event stream (one per token, newest wins), one game, a user's games.
type lichess struct {
	t   *testing.T
	url string

	mu      sync.Mutex
	tokens  map[string]string // token to user
	games   []game
	streams map[string]chan string // the user's open stream
	opened  map[string]int         // streams ever opened, per user
	calls   []string               // every request: path, then ? and the query
	refuse  map[string]int         // path to the number of 429s still to send
	pace    time.Duration          // wait before each game of a user's export
}

func newLichess(t *testing.T) *lichess {
	l := &lichess{t: t, tokens: map[string]string{}, streams: map[string]chan string{}, opened: map[string]int{}, refuse: map[string]int{}}
	srv := httptest.NewServer(l)
	l.url = srv.URL
	t.Cleanup(srv.Close) // registered first, so it runs after the follower has stopped
	return l
}

func (l *lichess) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	l.mu.Lock()
	l.calls = append(l.calls, r.URL.Path+"?"+r.URL.RawQuery)
	// The games as they are when the request is logged: a test that has seen the
	// request in calls can add a game and know this export does not hold it.
	games := slices.Clone(l.games)
	pace := l.pace
	refused := l.refuse[r.URL.Path] > 0
	if refused {
		l.refuse[r.URL.Path]--
	}
	l.mu.Unlock()
	if ua := r.Header.Get("User-Agent"); !strings.HasPrefix(ua, "Zugzwang/") {
		l.t.Errorf("request without the project's User-Agent: %q", ua)
	}
	switch {
	case refused:
		w.WriteHeader(http.StatusTooManyRequests)
	case r.URL.Path == "/api/stream/event":
		l.stream(w, r)
	case strings.HasPrefix(r.URL.Path, "/game/export/"):
		id := strings.TrimPrefix(r.URL.Path, "/game/export/")
		l.mu.Lock()
		defer l.mu.Unlock()
		i := slices.IndexFunc(l.games, func(g game) bool { return g.id == id })
		if i < 0 {
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, l.games[i].pgn())
	case strings.HasPrefix(r.URL.Path, "/api/games/user/"):
		q := r.URL.Query()
		if q.Get("ongoing") != "false" || q.Get("rated") != "true" || q.Get("clocks") != "true" {
			l.t.Errorf("export asked with %q", r.URL.RawQuery)
		}
		since, err := strconv.ParseInt(q.Get("since"), 10, 64)
		if err != nil {
			l.t.Errorf("export without since: %q", r.URL.RawQuery)
		}
		user := strings.TrimPrefix(r.URL.Path, "/api/games/user/")
		if q.Get("sort") != "dateAsc" {
			slices.Reverse(games) // newest first, Lichess's default; tests add games oldest first
		}
		for _, g := range games {
			if (g.white == user || g.black == user) && g.result != "*" && g.at.UnixMilli() >= since {
				select {
				case <-time.After(pace):
				case <-r.Context().Done():
					return
				}
				io.WriteString(w, g.pgn())
				w.(http.Flusher).Flush()
			}
		}
	default:
		http.NotFound(w, r)
	}
}

func (l *lichess) stream(w http.ResponseWriter, r *http.Request) {
	l.mu.Lock()
	user, ok := l.tokens[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
	if !ok {
		l.mu.Unlock()
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	lines := make(chan string, 100)
	if old := l.streams[user]; old != nil {
		close(old)
	}
	l.streams[user] = lines
	l.opened[user]++
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.streams[user] == lines {
			delete(l.streams, user)
		}
	}()
	f := w.(http.Flusher)
	f.Flush()
	for {
		select {
		case line, ok := <-lines:
			if !ok {
				return
			}
			io.WriteString(w, line+"\n")
			f.Flush()
		case <-r.Context().Done():
			return
		}
	}
}

// send writes one line to the user's open stream.
func (l *lichess) send(user, line string) {
	l.t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.streams[user] == nil {
		l.t.Fatalf("%s has no open stream", user)
	}
	l.streams[user] <- line
}

func (l *lichess) start(user, id string) {
	l.t.Helper()
	l.send(user, fmt.Sprintf(`{"type":"gameStart","game":{"gameId":%q,"rated":true}}`, id))
}

func (l *lichess) finish(user, id string) {
	l.t.Helper()
	l.send(user, fmt.Sprintf(`{"type":"gameFinish","game":{"gameId":%q,"rated":true,"status":{"name":"resign"}}}`, id))
}

// drop ends the user's stream from the server's side.
func (l *lichess) drop(user string) {
	l.t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.streams[user] == nil {
		l.t.Fatalf("%s has no open stream", user)
	}
	close(l.streams[user])
	delete(l.streams, user)
}

func (l *lichess) add(games ...game) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.games = append(l.games, games...)
}

func (l *lichess) setResult(id, result string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.games[slices.IndexFunc(l.games, func(g game) bool { return g.id == id })].result = result
}

// count is the number of requests whose path and query start with prefix.
func (l *lichess) count(prefix string) (n int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, c := range l.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func (l *lichess) since(user string) (out []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, c := range l.calls {
		if strings.HasPrefix(c, "/api/games/user/"+user+"?") {
			out = append(out, c[strings.LastIndex(c, "since=")+len("since="):])
		}
	}
	return out
}

func (l *lichess) streamsOpened(user string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.opened[user]
}

func (l *lichess) streaming(user string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.streams[user] != nil
}
