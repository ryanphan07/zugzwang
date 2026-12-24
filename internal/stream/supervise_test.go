package stream

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/twmb/franz-go/pkg/kerr"

	"github.com/ryanphan07/zugzwang/internal/store"
	"github.com/ryanphan07/zugzwang/internal/store/storetest"
	"github.com/ryanphan07/zugzwang/internal/stream/streamtest"
)

// proxy is a TCP proxy in front of Postgres that can go away and come back on
// the same port, as a restarted server does.
type proxy struct {
	addr, target string

	mu       sync.Mutex
	listener net.Listener // nil while down
	conns    []net.Conn
	wg       sync.WaitGroup
}

func newProxy(t *testing.T, target string) *proxy {
	t.Helper()
	p := &proxy{addr: "127.0.0.1:0", target: target}
	p.up(t)
	t.Cleanup(func() { p.down(); p.wg.Wait() })
	return p
}

// up accepts connections again.
func (p *proxy) up(t *testing.T) {
	t.Helper()
	l, err := net.Listen("tcp", p.addr)
	if err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.addr, p.listener = l.Addr().String(), l
	p.wg.Add(1)
	go p.accept(l)
}

// down cuts every connection and refuses new ones.
func (p *proxy) down() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.listener == nil {
		return
	}
	p.listener.Close()
	p.listener = nil
	for _, c := range p.conns {
		c.Close()
	}
	p.conns = nil
}

func (p *proxy) accept(l net.Listener) {
	defer p.wg.Done()
	for {
		client, err := l.Accept()
		if err != nil {
			return
		}
		server, err := net.Dial("tcp", p.target)
		if err != nil {
			client.Close()
			continue
		}
		p.mu.Lock()
		if p.listener != l { // went down while dialing
			p.mu.Unlock()
			client.Close()
			server.Close()
			return
		}
		p.conns = append(p.conns, client, server)
		p.wg.Add(2)
		p.mu.Unlock()
		pipe := func(dst, src net.Conn) {
			defer p.wg.Done()
			io.Copy(dst, src)
			dst.Close()
			src.Close()
		}
		go pipe(server, client)
		go pipe(client, server)
	}
}

const trackerApp = "supervised-tracker" // its connections' name in pg_stat_activity

// throughProxy opens a second Store on conn's database that connects through a
// proxy, for the tracker alone.
func throughProxy(t *testing.T, conn *pgx.Conn) (*store.Store, *proxy) {
	t.Helper()
	u, err := url.Parse(conn.Config().ConnString())
	if err != nil {
		t.Fatal("the test database's address is not a URL")
	}
	p := newProxy(t, u.Host)
	u.Host = p.addr
	q := u.Query()
	q.Set("application_name", trackerApp)
	u.RawQuery = q.Encode()
	db, err := store.Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return db, p
}

// supervise starts a Supervisor and returns it with a channel that gets the
// error of every attempt that ends in a wait, and a function that stops it. The
// waits are 50 ms, so the tests take seconds.
func supervise(t *testing.T, opts Options) (s *Supervisor, outages chan error, stop func()) {
	t.Helper()
	opts.PlayerKey, opts.SessionTimeout = ownKey, 6*time.Second
	opts.Group = opts.Topic + "-supervised"
	s = NewSupervisor(opts)
	outages = make(chan error, 1000)
	var last error
	s.run = func(ctx context.Context) error {
		last = s.attempt(ctx)
		return last
	}
	s.wait = func(ctx context.Context, _ time.Duration) {
		outages <- last
		sleep(ctx, 50*time.Millisecond)
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- s.Run(runCtx) }()
	stop = sync.OnceFunc(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("supervisor: %v", err)
		}
	})
	t.Cleanup(stop)
	return s, outages, stop
}

// interrupted waits until an attempt has failed, and returns its error.
func interrupted(t *testing.T, outages chan error) error {
	t.Helper()
	select {
	case err := <-outages:
		return err
	case <-time.After(30 * time.Second):
		t.Fatal("timed out waiting until the tracker is interrupted")
		return nil
	}
}

// results is every stored result without the time it was written, so that two
// runs over one topic can be compared.
func results(t *testing.T, db *pgx.Conn) string {
	t.Helper()
	var out string
	if err := db.QueryRow(ctx, `SELECT jsonb_pretty(jsonb_build_object(
		'points', (SELECT jsonb_agg(p ORDER BY user_id, site, game_id) FROM game_points p),
		'states', (SELECT jsonb_agg(to_jsonb(s) - 'updated_at' ORDER BY user_id, site) FROM player_state s),
		'offsets', (SELECT jsonb_agg(o ORDER BY topic, partition) FROM stream_offsets o)))`).Scan(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func applied(t *testing.T, db *store.Store, topic string) (n int64) {
	t.Helper()
	offsets, err := db.StreamOffsets(ctx, topic)
	if err != nil {
		t.Fatal(err)
	}
	for _, next := range offsets {
		n += next
	}
	return n
}

// Outages in the middle of a replay leave the rows of a run without any. Rows
// are compared, not counts: see Supervisor.Counts.
func TestSupervisorRidesOutOutages(t *testing.T) {
	t.Parallel()
	brokers, _, topic := streamtest.Topic(t)
	const users, games, messages = 24, 20, 24 * 20 * 2
	calm, calmConn := storetest.New(t)
	direct, conn := storetest.New(t)
	db, proxy := throughProxy(t, conn)
	p := producer(t, brokers, topic)
	for i := range users {
		user := fmt.Sprintf("user%02d", i)
		addUsers(t, calmConn, user)
		addUsers(t, conn, user)
		send(t, p, user, "lichess", streamtest.Games(rand.New(rand.NewPCG(uint64(i), 2)), user, games))
	}
	_, stopCalm := run(t, Options{Brokers: brokers, Topic: topic, Store: calm})
	consumed(t, calm, topic, messages)
	stopCalm()

	_, outages, stop := supervise(t, Options{Brokers: brokers, Topic: topic, Store: db, Batch: 5})
	for i := 1; i <= 3; i++ {
		consumed(t, direct, topic, i*messages/5)
		proxy.down()
		if n := applied(t, direct, topic); n >= messages {
			t.Fatalf("outage %d came after the replay had ended", i)
		}
		for range i { // the later outages outlast some attempts
			interrupted(t, outages)
		}
		proxy.up(t)
		// An attempt that failed just before the proxy came back is not the next outage's.
		consumed(t, direct, topic, int(applied(t, direct, topic))+1)
		for len(outages) > 0 {
			<-outages
		}
	}
	consumed(t, direct, topic, messages)
	stop()
	if got, want := results(t, conn), results(t, calmConn); got != want {
		t.Error("the rows differ from an uninterrupted run's")
	}
	if n := len(points(t, conn)); n != users*games {
		t.Errorf("game_points has %d rows, want %d", n, users*games)
	}
}

// Postgres shutting down tells each connection so, with 57P01. The tracker's
// connections are killed while they wait for a lock, so that they surely hear it.
func TestSupervisorSurvivesTerminatedConnections(t *testing.T) {
	t.Parallel()
	brokers, _, topic := streamtest.Topic(t)
	direct, conn := storetest.New(t)
	db, _ := throughProxy(t, conn)
	addUsers(t, conn, "ann")
	rows := streamtest.Games(rand.New(rand.NewPCG(21, 22)), "ann", 30)
	send(t, producer(t, brokers, topic), "ann", "lichess", rows)

	locker, err := pgx.Connect(ctx, conn.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	defer locker.Close(ctx)
	if _, err := locker.Exec(ctx, `BEGIN; LOCK TABLE game_points`); err != nil {
		t.Fatal(err)
	}
	_, outages, stop := supervise(t, Options{Brokers: brokers, Topic: topic, Store: db})
	eventually(t, "a waiting connection is terminated", func() bool {
		tag, err := conn.Exec(ctx, `SELECT pg_terminate_backend(pid) FROM pg_stat_activity
			WHERE datname = current_database() AND application_name = $1 AND wait_event_type = 'Lock'`, trackerApp)
		if err != nil {
			t.Fatal(err)
		}
		return tag.RowsAffected() > 0
	})
	var answer *pgconn.PgError
	if err := interrupted(t, outages); !errors.As(err, &answer) || answer.Code != "57P01" {
		t.Errorf("the attempt ended with %v, want SQLSTATE 57P01", err)
	}
	if _, err := locker.Exec(ctx, `ROLLBACK`); err != nil {
		t.Fatal(err)
	}
	consumed(t, direct, topic, len(rows))
	stop()
	checkPoints(t, points(t, conn), "ann", "lichess", rows)
}

// Postgres is away when Run starts, and again while the topic is idle. No commit
// is in progress either time, so here the counts are exact, over all attempts.
func TestSupervisorWaitsForPostgres(t *testing.T) {
	t.Parallel()
	brokers, _, topic := streamtest.Topic(t)
	direct, conn := storetest.New(t)
	db, proxy := throughProxy(t, conn)
	addUsers(t, conn, "ann")
	rows := streamtest.Games(rand.New(rand.NewPCG(23, 24)), "ann", 40)
	p := producer(t, brokers, topic)
	send(t, p, "ann", "lichess", rows[:40])
	proxy.down()
	s, outages, stop := supervise(t, Options{Brokers: brokers, Topic: topic, Store: db})
	interrupted(t, outages)
	proxy.up(t)
	consumed(t, direct, topic, 40)
	counted := func(games int64) func() bool {
		return func() bool { n := s.Counts(); return n.Scored+n.Excluded == games }
	}
	eventually(t, "the first 20 games are counted", counted(20))

	proxy.down()
	for len(outages) > 0 {
		<-outages
	}
	send(t, p, "ann", "lichess", rows[40:])
	interrupted(t, outages)
	if !counted(20)() {
		t.Errorf("counts %+v after an attempt ended, want the 20 games it scored", s.Counts())
	}
	proxy.up(t)
	consumed(t, direct, topic, 80)
	eventually(t, "all 40 games are counted", counted(40))
	stop()
	checkPoints(t, points(t, conn), "ann", "lichess", rows)
}

func TestSupervisorStopsOnMissingOffset(t *testing.T) {
	t.Parallel()
	brokers, _, topic := streamtest.Topic(t)
	db, conn := storetest.New(t)
	if _, err := conn.Exec(ctx, `INSERT INTO stream_offsets SELECT $1, p, 1000 FROM generate_series(0, 5) p`, topic); err != nil {
		t.Fatal(err)
	}
	s := NewSupervisor(Options{Brokers: brokers, Topic: topic, Group: topic, Store: db, PlayerKey: ownKey})
	attempts := 0
	s.run = func(ctx context.Context) error { attempts++; return s.attempt(ctx) }
	runCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := s.Run(runCtx); !errors.Is(err, kerr.OffsetOutOfRange) || attempts != 1 {
		t.Errorf("%d attempts, then %v; want 1 and an offset out of range", attempts, err)
	}
}

// The waits double from 1 s to 30 s and start again after a steady attempt. A
// permanent error ends the loop. Nothing here touches a network or a real clock.
func TestSupervisorWaits(t *testing.T) {
	broken := errors.New("broken")
	clock := time.Unix(0, 0)
	attempts := []struct {
		lasts time.Duration
		err   error
		wait  time.Duration // expected after it, in seconds
	}{
		{0, io.EOF, 1}, {0, io.EOF, 2}, {0, io.EOF, 4}, {0, io.EOF, 8}, {0, io.EOF, 16}, {0, io.EOF, 30}, {0, io.EOF, 30},
		{time.Minute - 1, io.EOF, 30}, // not steady yet
		{time.Minute, io.EOF, 1}, {0, io.EOF, 2},
		{time.Hour, io.EOF, 1}, {0, io.EOF, 2},
		{0, broken, 0},
	}
	s := NewSupervisor(Options{})
	next := 0
	s.now = func() time.Time { return clock }
	s.run = func(context.Context) error {
		a := attempts[next]
		next++
		clock = clock.Add(a.lasts)
		return a.err
	}
	s.wait = func(_ context.Context, d time.Duration) {
		if want := attempts[next-1].wait * time.Second; d != want {
			t.Errorf("wait %v after attempt %d, want %v", d, next, want)
		}
		clock = clock.Add(d) // waiting is not running
	}
	if err := s.Run(ctx); err != broken || next != len(attempts) {
		t.Errorf("Run returned %v after %d attempts, want %v after %d", err, next, broken, len(attempts))
	}
}

func TestSupervisorStopsDuringWait(t *testing.T) {
	s := NewSupervisor(Options{})
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	s.run = func(context.Context) error { return io.EOF }
	waiting := make(chan struct{})
	s.wait = func(ctx context.Context, _ time.Duration) {
		close(waiting) // a second wait would panic
		sleep(ctx, longestWait)
	}
	done := make(chan error, 1)
	go func() { done <- s.Run(runCtx) }()
	<-waiting
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Run returned %v, want nil", err)
		}
	case <-time.After(time.Second):
		t.Error("Run did not return within a second")
	}
}

// Told to stop, a Supervisor whose last batch failed ends quietly if that was an
// outage, and says so if it was a fault.
func TestSupervisorStoppedByAFailure(t *testing.T) {
	broken := errors.New("broken")
	for _, c := range []struct{ attempt, want error }{{io.EOF, nil}, {broken, broken}} {
		s := NewSupervisor(Options{})
		runCtx, cancel := context.WithCancel(ctx)
		s.run = func(context.Context) error { cancel(); return c.attempt }
		s.wait = func(context.Context, time.Duration) { t.Error("waited after being stopped") }
		if err := s.Run(runCtx); err != c.want {
			t.Errorf("Run returned %v after %v, want %v", err, c.attempt, c.want)
		}
	}
}

// refusedBy returns what pgx reports when a server answers a new connection with
// this SQLSTATE: a ConnectError with the PgError inside.
func refusedBy(t *testing.T, code string) error {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		server := pgproto3.NewBackend(c, c)
		server.ReceiveStartupMessage()
		server.Send(&pgproto3.ErrorResponse{Severity: "FATAL", Code: code, Message: "refused"})
		server.Flush()
	}()
	_, err = pgconn.Connect(ctx, "postgres://u:p@"+l.Addr().String()+"/d?sslmode=disable")
	var connect *pgconn.ConnectError
	if !errors.As(err, &connect) {
		t.Fatalf("got %v, want a ConnectError", err)
	}
	return err
}

func TestTemporary(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := l.Addr().String()
	l.Close()
	_, refusedDial := net.Dial("tcp", closed)
	_, refusedConnect := pgconn.Connect(ctx, "postgres://u:p@"+closed+"/d?sslmode=disable")
	code := func(c string) error { return &pgconn.PgError{Code: c} }
	for _, c := range []struct {
		name string
		err  error
		want bool
	}{
		{"57P01 shutdown", code("57P01"), true},
		{"57P03 starting up", code("57P03"), true},
		{"53300 too many connections", code("53300"), true},
		{"08006 connection failure", code("08006"), true},
		{"28P01 wrong password", code("28P01"), false},
		{"23505 unique violation", code("23505"), false},
		{"57014 query canceled", code("57014"), false},
		{"57P03 on connecting", refusedBy(t, "57P03"), true},
		{"28P01 on connecting", refusedBy(t, "28P01"), false},
		{"refused connection", refusedDial, true},
		{"refused Postgres connection", refusedConnect, true},
		{"deadline", context.DeadlineExceeded, true},
		{"connection closed mid-statement", pgconn.ErrConnClosed, true},
		{"EOF", io.EOF, true},
		{"unexpected EOF", io.ErrUnexpectedEOF, true},
		{"leader moved", kerr.NotLeaderForPartition, true},
		{"offset out of range", kerr.OffsetOutOfRange, false},
		{"plain error", errors.New("stream_offsets went back from 9 to 3"), false},
	} {
		if c.err == nil {
			t.Errorf("%s: no error to test", c.name)
		}
		if got := temporary(fmt.Errorf("partition 2: %w", c.err)); got != c.want {
			t.Errorf("%s (%v): temporary = %v, want %v", c.name, c.err, got, c.want)
		}
	}
}
