package stream

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/twmb/franz-go/pkg/kerr"
)

const (
	firstWait   = time.Second
	longestWait = 30 * time.Second
	// An attempt this long was working, so the next failure is a new outage. It
	// is longer than a failing attempt normally takes (batchTimeout, leaveTimeout).
	steadyRun = time.Minute
)

// Supervisor keeps a tracker running through database and broker outages. Each
// attempt is a new Tracker, which starts at the offsets in Postgres, so nothing
// is lost or scored twice between two attempts.
type Supervisor struct {
	opts Options

	// Replaced in tests.
	run  func(context.Context) error // one attempt
	wait func(context.Context, time.Duration)
	now  func() time.Time

	mu       sync.Mutex
	finished Counts   // of the attempts that ended
	current  *Tracker // nil between attempts
}

// NewSupervisor returns a Supervisor; Run starts it. Every attempt uses the same
// opts, so opts.Metrics covers all of them.
func NewSupervisor(opts Options) *Supervisor {
	s := &Supervisor{opts: opts, wait: sleep, now: time.Now}
	s.run = s.attempt
	return s
}

// Run consumes until ctx ends and returns nil. After a temporary error it waits
// and tries again, without a limit on attempts. Any other error is returned: a
// real fault must not hide behind retries.
func (s *Supervisor) Run(ctx context.Context) error {
	wait := firstWait
	for n := 1; ctx.Err() == nil; n++ {
		start := s.now()
		err := s.run(ctx)
		if err == nil { // only when ctx has ended
			return nil
		}
		if !temporary(err) {
			return err
		}
		if ctx.Err() != nil { // the last batch did not commit; the next start reads it again
			slog.Warn("tracker stopped during an outage", "attempt", n, "error", err)
			return nil
		}
		if s.now().Sub(start) >= steadyRun {
			wait = firstWait
		}
		slog.Warn("tracker interrupted; it will try again", "attempt", n, "wait", wait, "error", err)
		s.wait(ctx, wait)
		wait = min(2*wait, longestWait)
	}
	return nil
}

// attempt runs one Tracker and keeps its counts.
func (s *Supervisor) attempt(ctx context.Context) error {
	t := NewTracker(s.opts)
	s.mu.Lock()
	s.current = t
	s.mu.Unlock()
	err := t.Run(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.finished.add(t.Counts())
	s.current = nil
	return err
}

// Counts returns what all attempts have committed. It can be slightly low after
// an outage: if the connection dies while a commit is being confirmed, the rows
// are stored but not counted.
func (s *Supervisor) Counts() Counts {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.finished
	if s.current != nil {
		n.add(s.current.Counts())
	}
	return n
}

// sleep waits for d or until ctx ends.
func sleep(ctx context.Context, d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

// temporary reports whether err is known to pass by itself: the database or the
// broker is away, starting, or out of connections.
func temporary(err error) bool {
	// If Postgres answered, its code decides, even inside a ConnectError: a wrong
	// password does not get better.
	var answer *pgconn.PgError
	if errors.As(err, &answer) {
		return strings.HasPrefix(answer.Code, "08") || // connection exception
			strings.HasPrefix(answer.Code, "53") || // insufficient resources
			strings.HasPrefix(answer.Code, "57P") // shutting down, crashed or starting up
	}
	var connect *pgconn.ConnectError
	var network *net.OpError
	return errors.As(err, &connect) || errors.As(err, &network) ||
		pgconn.SafeToRetry(err) || // nothing was sent, for example on a closed connection
		// The connection died during a statement. pgx will not call that safe to
		// retry, but a new attempt starts at the offsets in Postgres either way.
		errors.Is(err, pgconn.ErrConnClosed) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, context.DeadlineExceeded) || // a frozen database reaches batchTimeout
		kerr.IsRetriable(err)
}
