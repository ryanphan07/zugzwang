package main

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ryanphan07/zugzwang/internal/auth"
	"github.com/ryanphan07/zugzwang/internal/store/storetest"
	"github.com/ryanphan07/zugzwang/internal/stream/streamtest"
)

// The command, as its own process, holds a stream open to a fake Lichess and
// ends by itself on SIGTERM.
func TestFollowStopsOnSIGTERM(t *testing.T) {
	t.Parallel()
	_, _, topic := streamtest.Topic(t)
	s, db := storetest.New(t)
	key := []byte(strings.Repeat("k", 32))
	sealer, err := auth.NewSealer(key)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := s.SignIn(ctx, "zzfx_alice", sealer.Seal([]byte("token"), "zzfx_alice"), []byte("session"), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `UPDATE users SET following = true`); err != nil {
		t.Fatal(err)
	}

	streaming := make(chan struct{}, 1)
	exported := make(chan struct{}, 1)
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/stream/event" {
			select {
			case exported <- struct{}{}:
			default:
			}
			return // no games missed
		}
		w.(http.Flusher).Flush()
		streaming <- struct{}{}
		<-r.Context().Done()
	}))
	defer fake.Close()

	cmd, out := zugzwang(t, db.Config().ConnString(), "follow", "-topic", topic)
	cmd.Env = append(cmd.Env, "ZZ_TEST_LICHESS_URL="+fake.URL, "ZZ_CONTACT_EMAIL=dev@zugzwang.test",
		"ZZ_TOKEN_KEY="+base64.StdEncoding.EncodeToString(key))
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill() // an error if it has ended, as it should have
	for _, c := range []chan struct{}{streaming, exported} {
		select {
		case <-c:
		case <-time.After(60 * time.Second):
			cmd.Process.Kill()
			cmd.Wait() // the output buffer is safe to read once the process has gone
			t.Fatalf("follow did not connect; it said:\n%s", out)
		}
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	select {
	case err := <-ended:
		if err != nil || !strings.Contains(out.String(), "follow stopped") || strings.Contains(out.String(), "zzfx_alice") {
			t.Errorf("after SIGTERM: %v\n%s", err, out)
		}
	case <-time.After(30 * time.Second):
		t.Error("follow did not stop on SIGTERM")
	}
}
