package follow

import (
	"slices"
	"sync"
	"time"
)

// SendBounds are the upper bounds in seconds of the histogram of the time from a
// "game finished" event to the game being in Kafka.
var SendBounds = [...]float64{0.5, 1, 2, 5, 10, 30, 60, 120, 300}

// Counts is what Metrics has counted. It names nobody.
type Counts struct {
	// Buckets holds each only its own range; a time over the last bound is in
	// none of them and in Events.
	Buckets [len(SendBounds)]int64
	Seconds float64 // the sum of the times
	Events  int64   // games sent after an event, each of them timed
	// CatchUp counts games found by catching up. Nothing says when Lichess
	// finished them for us, so they have no time.
	CatchUp       int64
	Interruptions int64 // connections given up and tried again
}

// Metrics counts what followers do. It is safe for concurrent use, a nil
// *Metrics counts nothing and the zero value is ready. It lives apart from the
// Follower so that a new Follower goes on from the same counts.
type Metrics struct {
	mu     sync.Mutex
	counts Counts
}

// Counts returns a copy of the counts.
func (m *Metrics) Counts() Counts {
	if m == nil {
		return Counts{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.counts
}

func (m *Metrics) sentAfterEvent(took time.Duration) {
	if m == nil {
		return
	}
	seconds := took.Seconds()
	m.mu.Lock()
	defer m.mu.Unlock()
	if i, _ := slices.BinarySearch(SendBounds[:], seconds); i < len(SendBounds) {
		m.counts.Buckets[i]++
	}
	m.counts.Seconds += seconds
	m.counts.Events++
}

func (m *Metrics) caughtUp(games int) {
	if m != nil {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.counts.CatchUp += int64(games)
	}
}

func (m *Metrics) interrupted() {
	if m != nil {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.counts.Interruptions++
	}
}
