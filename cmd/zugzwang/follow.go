package main

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/ryanphan07/zugzwang/internal/follow"
	"github.com/ryanphan07/zugzwang/internal/stream"
)

// followTopic is a variable only so that a test can send games to its own topic.
var followTopic = stream.Topic

const (
	minFollowWait = time.Second
	maxFollowWait = time.Minute
)

// siteFollower runs the Lichess follower inside serve, so its requests share the
// site's one request slot (D2). Kafka being away stops only the follower.
type siteFollower struct {
	brokers []string
	opts    follow.Options // everything but the Producer and Metrics, which once sets

	metrics follow.Metrics // for the life of the process, over every Follower

	current atomic.Pointer[follow.Follower] // nil until Kafka first answers
}

// State is what the session page tells the player.
func (s *siteFollower) State(user string) follow.State {
	if f := s.current.Load(); f != nil {
		return f.State(user)
	}
	return follow.Connecting
}

// Refused is follow.Follower.Refused; false until the follower runs.
func (s *siteFollower) Refused(user string, sealed []byte) bool {
	f := s.current.Load()
	return f != nil && f.Refused(user, sealed)
}

// Open is the number of Lichess event streams open right now.
func (s *siteFollower) Open() int {
	if f := s.current.Load(); f != nil {
		return f.Open()
	}
	return 0
}

// Counts is what every Follower of this process has counted.
func (s *siteFollower) Counts() follow.Counts { return s.metrics.Counts() }

// run follows players until ctx ends, and starts again after an error.
func (s *siteFollower) run(ctx context.Context) {
	for wait := minFollowWait; ; wait = min(2*wait, maxFollowWait) {
		err := s.once(ctx)
		if ctx.Err() != nil {
			slog.Info("follower stopped")
			return
		}
		slog.Warn("follower not running", "error", err, "retry_in", wait)
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
}

func (s *siteFollower) once(ctx context.Context) error {
	producer, err := stream.NewProducer(ctx, s.brokers, followTopic)
	if err != nil {
		return err
	}
	defer producer.Close() // after Run, which waits for every player
	opts := s.opts
	opts.Producer = producer
	opts.Metrics = &s.metrics
	f := follow.New(opts)
	s.current.Store(f)
	slog.Info("follower started", "limit", opts.Max)
	return f.Run(ctx)
}
