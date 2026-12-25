package stream

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/ryanphan07/zugzwang/internal/store"
)

const (
	defaultBatch          = 500 // messages per transaction
	defaultSessionTimeout = 45 * time.Second
	batchTimeout          = 30 * time.Second // one transaction, shutdown included
	leaveTimeout          = 10 * time.Second
)

// Options configures a Tracker.
type Options struct {
	Brokers []string
	Topic   string
	Group   string
	Store   *store.Store
	// PlayerKey returns the salted key a user's own rows carry on a site, or
	// false if the user has no account there that Zugzwang may track (D78).
	PlayerKey      func(userID, site string) (string, bool)
	Batch          int           // most messages per transaction; 0 means 500
	SessionTimeout time.Duration // how long the group waits for a dead tracker; 0 means 45 s
	Metrics        *Metrics      // if set, gets every committed message's lag
}

// Tracker consumes the topic as one member of a group and writes game_points.
type Tracker struct {
	opts   Options
	cancel context.CancelFunc // stops Run

	mu     sync.Mutex
	err    error                // the first error that stops Run
	parts  map[int32]*partition // the partitions this tracker owns now
	counts Counts
}

// partition is one assigned partition. Its goroutine is the only user of next
// and players.
type partition struct {
	id   int32
	in   chan []*kgo.Record
	stop chan struct{} // closed to end the goroutine after its current batch
	done chan struct{} // closed when it has ended

	next    int64 // the offset players is valid for; -1 before the first batch
	players map[store.PlayerSite]player
}

// player is a cached player_state row. created tells a user who deleted their
// data and signed in again from the one the state belongs to.
type player struct {
	created time.Time
	state   playerState
}

// NewTracker returns a Tracker; Run starts it, once.
func NewTracker(opts Options) *Tracker {
	if opts.Batch == 0 {
		opts.Batch = defaultBatch
	}
	if opts.SessionTimeout == 0 {
		opts.SessionTimeout = defaultSessionTimeout
	}
	return &Tracker{opts: opts, parts: map[int32]*partition{}}
}

// Counts returns what this tracker has committed since it started.
func (t *Tracker) Counts() Counts {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.counts
}

// Run consumes until ctx ends, then finishes the batches in progress, commits
// them and leaves the group, and returns nil. A database error or a broken topic
// ends it early: a new Tracker resumes exactly where the last commit was, which
// is how Supervisor rides out an outage.
func (t *Tracker) Run(ctx context.Context) error {
	if err := EnsureTopic(ctx, t.opts.Brokers, t.opts.Topic); err != nil {
		if ctx.Err() != nil { // told to stop before there was anything to finish
			return nil
		}
		return err
	}
	ctx, t.cancel = context.WithCancel(ctx)
	defer t.cancel()
	cl, err := kgo.NewClient(
		kgo.SeedBrokers(t.opts.Brokers...),
		kgo.ConsumerGroup(t.opts.Group),
		kgo.ConsumeTopics(t.opts.Topic),
		kgo.SessionTimeout(t.opts.SessionTimeout),
		kgo.HeartbeatInterval(t.opts.SessionTimeout/15),
		kgo.FetchMaxBytes(8<<20),
		// Postgres holds the offsets: nothing is committed to Kafka, and a stored
		// offset the topic no longer has is an error, never a silent jump.
		kgo.DisableAutoCommit(),
		kgo.AdjustFetchOffsetsFn(t.startOffsets),
		kgo.ConsumeResetOffset(kgo.NoResetOffset()),
		// Partitions change hands only between a poll and the next one, so a
		// polled record always meets the goroutine of the assignment it came from.
		kgo.BlockRebalanceOnPoll(),
		kgo.OnPartitionsAssigned(func(_ context.Context, _ *kgo.Client, m map[string][]int32) {
			t.start(ctx, m[t.opts.Topic])
		}),
		kgo.OnPartitionsRevoked(func(_ context.Context, _ *kgo.Client, m map[string][]int32) { t.drop(m[t.opts.Topic]) }),
		kgo.OnPartitionsLost(func(_ context.Context, _ *kgo.Client, m map[string][]int32) { t.drop(m[t.opts.Topic]) }),
	)
	if err != nil {
		return fmt.Errorf("kafka client: %w", err)
	}

	for ctx.Err() == nil {
		fetches := cl.PollRecords(ctx, t.opts.Batch*partitions)
		if err := fatal(fetches); err != nil {
			t.fail(err)
		}
		fetches.EachPartition(func(f kgo.FetchTopicPartition) {
			if len(f.Records) > 0 {
				t.dispatch(ctx, f.Partition, f.Records)
			}
		})
		cl.AllowRebalance()
	}

	t.dropAll() // commits first, so it does not depend on Kafka answering
	leave, done := context.WithTimeout(context.WithoutCancel(ctx), leaveTimeout)
	defer done()
	if err := cl.LeaveGroupContext(leave); err != nil {
		slog.Warn("tracker did not leave its group; the others wait for the session timeout", "error", err)
	}
	cl.Close()
	t.dropAll() // anything assigned while leaving; it got no records
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.err
}

// fail stops Run, which returns the first error it was given.
func (t *Tracker) fail(err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.err == nil {
		t.err = err
	}
	t.cancel()
}

// fatal returns the first fetch error the client cannot recover from.
func fatal(fetches kgo.Fetches) error {
	for _, e := range fetches.Errors() {
		var session *kgo.ErrGroupSession
		switch {
		case errors.Is(e.Err, context.Canceled):
		case errors.As(e.Err, &session): // the client joins again by itself
			slog.Warn("tracker lost its group session", "error", e.Err)
		case errors.Is(e.Err, kerr.OffsetOutOfRange):
			return fmt.Errorf("partition %d no longer has the offset in stream_offsets: messages expired, or the topic was recreated: %w", e.Partition, e.Err)
		default:
			return fmt.Errorf("fetch partition %d: %w", e.Partition, e.Err)
		}
	}
	return nil
}

// startOffsets replaces the group's committed offsets with stream_offsets.
func (t *Tracker) startOffsets(ctx context.Context, assigned map[string]map[int32]kgo.Offset) (map[string]map[int32]kgo.Offset, error) {
	stored, err := t.opts.Store.StreamOffsets(ctx, t.opts.Topic)
	if err != nil {
		if ctx.Err() == nil { // not just this assignment ending
			t.fail(err)
		}
		return nil, err
	}
	for id := range assigned[t.opts.Topic] {
		offset := kgo.NewOffset().AtStart()
		if next := stored[id]; next > 0 {
			offset = kgo.NewOffset().At(next)
		}
		assigned[t.opts.Topic][id] = offset
	}
	return assigned, nil
}

// start gives each newly assigned partition its goroutine. Players' states load
// from Postgres when their first message arrives.
func (t *Tracker) start(ctx context.Context, ids []int32) {
	if len(ids) == 0 { // a rebalance that gave this tracker nothing new
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, id := range ids {
		p := &partition{
			id: id, in: make(chan []*kgo.Record, 1), stop: make(chan struct{}), done: make(chan struct{}),
			next: -1, players: map[store.PlayerSite]player{},
		}
		t.parts[id] = p
		go t.work(ctx, p)
	}
	slog.Info("partitions assigned", "partitions", ids)
}

// drop ends the partitions' goroutines, waits for the batches they are in, and
// forgets their players. Records not yet applied stay in Kafka for the next owner.
func (t *Tracker) drop(ids []int32) {
	t.mu.Lock()
	var dropped []*partition
	for _, id := range ids {
		if p := t.parts[id]; p != nil {
			close(p.stop)
			dropped = append(dropped, p)
			delete(t.parts, id)
		}
	}
	t.mu.Unlock()
	for _, p := range dropped {
		<-p.done
	}
	if len(dropped) > 0 {
		slog.Info("partitions dropped", "partitions", ids)
	}
}

func (t *Tracker) dropAll() {
	t.mu.Lock()
	var ids []int32
	for id := range t.parts {
		ids = append(ids, id)
	}
	t.mu.Unlock()
	t.drop(ids)
}

// dispatch hands records to the partition's goroutine. It waits while that one
// is two batches behind, which bounds the records in memory.
func (t *Tracker) dispatch(ctx context.Context, id int32, records []*kgo.Record) {
	t.mu.Lock()
	p := t.parts[id]
	t.mu.Unlock()
	if p == nil {
		return
	}
	select {
	case p.in <- records:
	case <-p.done:
	case <-ctx.Done():
	}
}

// work applies a partition's records in order, one transaction per batch.
func (t *Tracker) work(ctx context.Context, p *partition) {
	defer close(p.done)
	for {
		var records []*kgo.Record
		select {
		case <-p.stop:
			return
		case records = <-p.in:
		}
		for batch := range slices.Chunk(records, t.opts.Batch) {
			select {
			case <-p.stop:
				return
			default:
			}
			// Not ctx: a shutdown lets the batch in progress commit.
			batchCtx, done := context.WithTimeout(context.WithoutCancel(ctx), batchTimeout)
			err := t.apply(batchCtx, p, batch)
			done()
			if err != nil {
				t.fail(fmt.Errorf("partition %d: %w", p.id, err))
				return
			}
		}
	}
}

// apply scores one batch and commits it with its offset. The stored offset
// decides what is new: if another tracker has moved it (this one was cut off and
// the group gave the partition away), the cached players are stale and dropped,
// and records below it are already applied. Nothing in memory changes unless the
// transaction commits.
func (t *Tracker) apply(ctx context.Context, p *partition, records []*kgo.Record) error {
	var (
		n       Counts
		touched map[store.PlayerSite]*player
		gone    []store.PlayerSite // players whose user row does not exist
		next    int64
		rejects []store.Reject
	)
	err := t.opts.Store.ApplyStream(ctx, t.opts.Topic, p.id, func(tx store.StreamTx, stored int64) (*store.StreamBatch, error) {
		if stored < p.next {
			return nil, fmt.Errorf("stream_offsets went back from %d to %d", p.next, stored)
		}
		if stored > p.next {
			p.players, p.next = map[store.PlayerSite]player{}, stored
		}
		next = stored
		records = slices.DeleteFunc(slices.Clone(records), func(r *kgo.Record) bool { return r.Offset < stored })
		if len(records) == 0 {
			return nil, nil
		}
		next = records[len(records)-1].Offset + 1
		b := &store.StreamBatch{Next: next, States: map[store.PlayerSite]json.RawMessage{}}
		reject := func(offset int64, reason string) {
			b.Rejects = append(b.Rejects, store.Reject{Offset: offset, Reason: reason})
			if reason == rejectNoUser {
				n.Gone++
			} else {
				n.Rejected++
			}
		}

		type item struct {
			offset int64
			game   store.GameKey
			own    string
			msg    message
		}
		var items []item
		users := map[string]time.Time{}
		for _, r := range records {
			m, reason := decode(r)
			if reason != "" {
				reject(r.Offset, reason)
				continue
			}
			own, ok := t.opts.PlayerKey(m.UserID, m.Site)
			if !ok || (m.Row.PlayerKey == own) == (m.Row.OpponentKey == own) {
				reject(r.Offset, rejectPlayer)
				continue
			}
			users[m.UserID] = time.Time{}
			items = append(items, item{r.Offset, store.GameKey{PlayerSite: store.PlayerSite{UserID: m.UserID, Site: m.Site}, GameID: m.Row.GameID}, own, m})
		}

		ids := make([]string, 0, len(users))
		for id := range users {
			ids = append(ids, id)
		}
		users, err := tx.Users(ctx, ids)
		if err != nil {
			return nil, err
		}
		touched = map[store.PlayerSite]*player{}
		var load []store.PlayerSite
		games := make([]store.GameKey, 0, len(items))
		for _, it := range items {
			k := it.game.PlayerSite
			created, ok := users[k.UserID]
			if !ok {
				gone = append(gone, k)
				continue
			}
			games = append(games, it.game)
			if touched[k] != nil {
				continue
			}
			pl, ok := p.players[k]
			if !ok || !pl.created.Equal(created) {
				pl = player{created: created}
				load = append(load, k)
			}
			pl.state.Pending = slices.Clone(pl.state.Pending) // the cached state stays as committed
			touched[k] = &pl
		}
		states, err := tx.States(ctx, load)
		if err != nil {
			return nil, err
		}
		for k, data := range states {
			if err := json.Unmarshal(data, &touched[k].state); err != nil {
				return nil, fmt.Errorf("read player state: %w", err)
			}
		}
		scored, err := tx.Scored(ctx, games)
		if err != nil {
			return nil, err
		}

		changed := map[store.PlayerSite]bool{}
		for _, it := range items {
			k := it.game.PlayerSite
			pl := touched[k]
			if pl == nil {
				reject(it.offset, rejectNoUser)
				continue
			}
			point, moved := pl.state.add(*it.msg.Row, it.own, scored[it.game], &n)
			changed[k] = changed[k] || moved
			if point != nil {
				point.PlayerSite = k
				b.Points = append(b.Points, *point)
				scored[it.game] = true
			}
		}
		for k := range changed {
			if !changed[k] {
				continue
			}
			if b.States[k], err = json.Marshal(touched[k].state); err != nil {
				return nil, fmt.Errorf("write player state: %w", err)
			}
		}
		rejects = b.Rejects
		return b, nil
	})
	if err != nil {
		return err
	}
	if t.opts.Metrics != nil {
		t.opts.Metrics.committed(records, time.Now()) // only those this transaction applied
	}
	p.next = next
	for k, pl := range touched {
		p.players[k] = *pl
	}
	for _, k := range gone {
		delete(p.players, k)
	}
	t.mu.Lock()
	t.counts.add(n)
	t.mu.Unlock()
	// After the commit: a batch that rolls back is read again.
	if level, attrs, ok := rejectSummary(p.id, rejects); ok {
		slog.LogAttrs(ctx, level, "messages not scored", attrs...)
	}
	return nil
}

// rejectSummary is the one log line for a batch's rejects, or false if it had
// none: Warn if any message is broken, Info if their users are all gone. It is
// built from offsets and fixed reasons only, never from a message.
func rejectSummary(partition int32, rejects []store.Reject) (slog.Level, []slog.Attr, bool) {
	if len(rejects) == 0 {
		return 0, nil, false
	}
	level := slog.LevelInfo
	first, last := rejects[0].Offset, rejects[0].Offset // not in offset order
	count := map[string]int{}
	for _, r := range rejects {
		first, last = min(first, r.Offset), max(last, r.Offset)
		count[r.Reason]++
		if r.Reason != rejectNoUser {
			level = slog.LevelWarn
		}
	}
	attrs := []slog.Attr{slog.Int("partition", int(partition)), slog.Int64("first_offset", first), slog.Int64("last_offset", last)}
	for _, reason := range slices.Sorted(maps.Keys(count)) {
		attrs = append(attrs, slog.Int(reason, count[reason]))
	}
	return level, attrs, true
}
