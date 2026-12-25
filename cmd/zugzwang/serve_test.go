package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ryanphan07/zugzwang/internal/auth"
	"github.com/ryanphan07/zugzwang/internal/store/storetest"
	"github.com/ryanphan07/zugzwang/internal/stream/streamtest"
)

var serveKey = []byte(strings.Repeat("k", 32))

// site is the serve command as its own process.
type site struct {
	t     *testing.T
	url   string
	cmd   *exec.Cmd
	out   *bytes.Buffer // read it only after ended has answered
	ended chan error
}

func startSite(t *testing.T, dbURL string, env ...string) *site {
	t.Helper()
	return startServe(t, dbURL, []string{"serve"}, env...)
}

// freeAddr is a 127.0.0.1 address that is free now.
func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ln.Close()
	return ln.Addr().String()
}

// startServe is startSite with the command's arguments.
func startServe(t *testing.T, dbURL string, args []string, env ...string) *site {
	t.Helper()
	addr := freeAddr(t)
	cmd, out := zugzwang(t, dbURL, args...)
	cmd.Env = append(cmd.Env, "ZZ_LISTEN="+addr, "ZZ_CONTACT_EMAIL=dev@zugzwang.test",
		"ZZ_TOKEN_KEY="+base64.StdEncoding.EncodeToString(serveKey))
	cmd.Env = append(cmd.Env, env...) // the last value of a variable wins
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	s := &site{t, "http://" + addr, cmd, out, make(chan error, 1)}
	go func() { s.ended <- cmd.Wait() }()
	t.Cleanup(func() { cmd.Process.Kill() }) // an error if it has ended, as it should have
	return s
}

// fail ends the process, so that its output is safe to read, and the test.
func (s *site) fail(what string) {
	s.t.Helper()
	s.cmd.Process.Kill()
	<-s.ended
	s.t.Fatalf("%s; serve said:\n%s", what, s.out)
}

// get waits until the site listens.
func (s *site) get(path string) (int, string) {
	s.t.Helper()
	client := http.Client{Timeout: 10 * time.Second}
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		resp, err := client.Get(s.url + path)
		if err != nil {
			continue
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			s.t.Fatal(err)
		}
		return resp.StatusCode, string(body)
	}
	s.fail("no answer from " + path)
	return 0, ""
}

// stop sends SIGTERM and returns the output once the process has ended with 0.
func (s *site) stop() string {
	s.t.Helper()
	if err := s.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		s.t.Fatal(err)
	}
	select {
	case err := <-s.ended:
		if err != nil {
			s.t.Errorf("after SIGTERM: %v\n%s", err, s.out)
		}
	case <-time.After(30 * time.Second):
		s.fail("serve did not stop on SIGTERM")
	}
	return s.out.String()
}

// The command, as its own process, follows a player on a fake Lichess, answers
// its health check and ends by itself on SIGTERM.
func TestServeFollowsAndStopsOnSIGTERM(t *testing.T) {
	t.Parallel()
	_, _, topic := streamtest.Topic(t)
	s, db := storetest.New(t)
	sealer, err := auth.NewSealer(serveKey)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := s.SignIn(ctx, "zzfx_alice", sealer.Seal([]byte("token"), "zzfx_alice"), []byte("session"), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.SetFollowing(ctx, "zzfx_alice", true); err != nil {
		t.Fatal(err)
	}

	streaming := make(chan struct{}, 1)
	exported := make(chan struct{}, 1)
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen := exported
		if r.URL.Path == "/api/stream/event" {
			seen = streaming
		}
		select {
		case seen <- struct{}{}:
		default:
		}
		if seen == streaming {
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		} // else no games missed
	}))
	defer fake.Close()

	site := startSite(t, db.Config().ConnString(), "ZZ_TEST_LICHESS_URL="+fake.URL, "ZZ_TEST_TOPIC="+topic)
	defer site.cmd.Process.Kill() // before fake.Close, which waits for the open stream
	for _, c := range []chan struct{}{streaming, exported} {
		select {
		case <-c:
		case <-time.After(60 * time.Second):
			site.fail("the follower did not connect")
		}
	}
	if status, body := site.get("/healthz"); status != http.StatusOK || body != "ok" {
		t.Errorf("healthz = %d %q", status, body)
	}
	if out := site.stop(); !strings.Contains(out, "follower stopped") || strings.Contains(out, "zzfx_alice") {
		t.Errorf("the output lacks the follower's end or names the player:\n%s", out)
	}
}

// Without Kafka only the follower waits.
func TestServeWithoutKafka(t *testing.T) {
	t.Parallel()
	_, db := storetest.New(t)
	site := startSite(t, db.Config().ConnString(), "ZZ_KAFKA_BROKERS=127.0.0.1:1")
	if status, _ := site.get("/"); status != http.StatusOK {
		t.Errorf("home = %d", status)
	}
	// Past the first attempt, which gives up after stream.EnsureTopic's 15 s.
	select {
	case err := <-site.ended:
		t.Fatalf("serve ended: %v\n%s", err, site.out)
	case <-time.After(18 * time.Second):
	}
	if status, _ := site.get("/"); status != http.StatusOK {
		t.Errorf("home after the follower gave up once = %d", status)
	}
	if out := site.stop(); !strings.Contains(out, "follower not running") {
		t.Errorf("the output does not say that the follower waits:\n%s", out)
	}
}

// The metrics have a listener of their own; the public port does not serve them.
func TestServeMetricsAreNotOnThePublicPort(t *testing.T) {
	t.Parallel()
	_, db := storetest.New(t)
	metrics := freeAddr(t)
	_, port, err := net.SplitHostPort(metrics)
	if err != nil {
		t.Fatal(err)
	}
	site := startServe(t, db.Config().ConnString(), []string{"serve", "-metrics-port", port}, "ZZ_KAFKA_BROKERS=127.0.0.1:1")
	for _, path := range []string{"/", "/about"} {
		if status, _ := site.get(path); status != http.StatusOK {
			t.Fatalf("%s = %d", path, status)
		}
	}
	if status, body := site.get("/metrics"); status != http.StatusNotFound || strings.Contains(body, "zugzwang_site_") {
		t.Errorf("the public port answers /metrics with %d", status)
	}

	res, err := http.Get("http://" + metrics + "/metrics")
	if err != nil {
		site.fail(err.Error())
	}
	body, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("metrics = %d %v", res.StatusCode, err)
	}
	for _, want := range []string{
		`zugzwang_site_requests_total{page="GET /about",status="200"} 1`,
		`zugzwang_site_requests_total{page="/",status="404"} 1`,
		"zugzwang_site_imports_waiting 0\n",
		"zugzwang_site_lichess_streams 0\n",
		"zugzwang_site_players 0\n",
		`zugzwang_site_db_connections{state="idle"} `,
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("metrics lack %q in:\n%s", want, body)
		}
	}
	if res, err := http.Get("http://" + metrics + "/about"); err != nil || res.StatusCode != http.StatusNotFound {
		t.Errorf("the metrics port serves pages: %v", err)
	} else {
		res.Body.Close()
	}
	if out := site.stop(); !strings.Contains(out, "http://"+metrics+"/metrics") {
		t.Errorf("serve did not say where its metrics are:\n%s", out)
	}
}

// The profiler is on 127.0.0.1 at its own port, and never on the site.
func TestServePprofIsApart(t *testing.T) {
	t.Parallel()
	_, db := storetest.New(t)
	_, port, err := net.SplitHostPort(freeAddr(t))
	if err != nil {
		t.Fatal(err)
	}
	site := startServe(t, db.Config().ConnString(), []string{"serve", "-pprof-port", port}, "ZZ_KAFKA_BROKERS=127.0.0.1:1")
	if status, _ := site.get("/debug/pprof/cmdline"); status != http.StatusNotFound {
		t.Errorf("the site answers %d to /debug/pprof/cmdline", status)
	}
	res, err := http.Get("http://127.0.0.1:" + port + "/debug/pprof/cmdline")
	if err != nil {
		site.fail(err.Error())
	}
	defer res.Body.Close()
	if body, err := io.ReadAll(res.Body); err != nil || res.StatusCode != http.StatusOK || !strings.Contains(string(body), "serve") {
		t.Errorf("profiler: %d %v", res.StatusCode, err)
	}
	site.stop()
}

func TestServeRefusesBadFlags(t *testing.T) {
	for _, args := range [][]string{{"-metrics-port", "70000"}, {"-metrics-port", "-1"}, {"-pprof-port", "70000"}, {"-pprof-port", "-1"}, {"extra"}, {"-nope"}} {
		if err := run(context.Background(), append([]string{"serve"}, args...)); !errors.Is(err, errUsage) {
			t.Errorf("serve %v = %v, want the usage", args, err)
		}
	}
}
