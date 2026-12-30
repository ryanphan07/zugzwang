package web

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/ryanphan07/zugzwang/internal/importer"
)

func TestProgressSaysHowManyAreAhead(t *testing.T) {
	const waiting = "Your import is waiting for its turn."
	for ahead, want := range map[int]string{
		0: waiting,
		1: waiting + " 1 player is ahead of you.",
		3: waiting + " 3 players are ahead of you.",
	} {
		if got := progress(importer.Status{State: importer.Queued, Ahead: ahead}); got != want {
			t.Errorf("progress with %d ahead = %q, want %q", ahead, got, want)
		}
	}
}

func TestWaitingProfileSaysWhoIsAhead(t *testing.T) {
	var im *importer.Importer
	w := newWorld(t, "", func(o *Options) { im = o.Importer })
	entered, release := make(chan struct{}, 1), make(chan struct{})
	defer close(release)
	fake := w.sites.Override
	w.sites.Override = func(rw http.ResponseWriter, r *http.Request) bool {
		if !strings.HasSuffix(r.URL.Path, "/slow") {
			return fake(rw, r)
		}
		entered <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
		}
		return true
	}
	w.get("/auth/login") // before the slow export takes the one request slot
	w.profile()
	if _, err := w.db.Exec(context.Background(), `INSERT INTO users (lichess_id) VALUES ('slow')`); err != nil {
		t.Fatal(err)
	}
	im.Start("slow")
	<-entered
	im.Start(me)
	if _, page := w.get("/profile"); !strings.Contains(page, "1 player is ahead of you.") {
		t.Errorf("the waiting profile does not say who is ahead:\n%s", page)
	}
}
