package load

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/ryanphan07/zugzwang/internal/features"
	"github.com/ryanphan07/zugzwang/internal/history"
	"github.com/ryanphan07/zugzwang/internal/store"
	"github.com/ryanphan07/zugzwang/internal/stream"
)

const (
	joinTimeout  = time.Minute // for the tracker to join its group
	stallTimeout = time.Minute // with nothing more committed, the run has failed
	stopTimeout  = 30 * time.Second
	pollEvery    = 100 * time.Millisecond

	// ReportFile is what Run writes in Options.Out.
	ReportFile = "report.json"
)

// Options configures one replay.
type Options struct {
	In       string        // loadgen's output
	Out      string        // where report.json goes
	Rate     float64       // events (messages) a second; 0 means as fast as possible
	Duration time.Duration // how long to produce; 0 means the whole dataset
	Brokers  []string
	// Topic is one that no run has used; empty means a new one, deleted after.
	Topic string
	Salt  string // the tracker's ZZ_PLAYER_SALT: it accepts only rows keyed with it
	Store *store.Store
	// Tracker returns the command that runs a tracker on the topic, as its own
	// process so that what it measures and profiles is its own work. It must
	// write its stream.Report to report when it is told to stop.
	Tracker func(ctx context.Context, topic, group, report string) *exec.Cmd
}

// Produced is what the replayer managed to send.
type Produced struct {
	Events    int64   `json:"events"` // acknowledged by the broker
	Seconds   float64 `json:"seconds"`
	PerSecond float64 `json:"events_per_second"`
	// Exhausted says the dataset ran out before the duration did.
	Exhausted bool `json:"data_exhausted"`
}

// Report is one replay: what was asked, what was sent and what the tracker
// measured.
type Report struct {
	RateAsked       float64       `json:"rate_asked"`
	DurationSeconds float64       `json:"duration_s"`
	Players         int           `json:"players"`
	Produced        Produced      `json:"produced"`
	DrainSeconds    float64       `json:"drain_s"` // from the last event sent to the last applied
	Tracker         stream.Report `json:"tracker"`
}

// Run replays a dataset into a tracker and writes the report. It fails unless
// the tracker committed exactly the events the broker acknowledged.
func Run(ctx context.Context, opts Options) (rep Report, err error) {
	rep.RateAsked, rep.DurationSeconds = opts.Rate, opts.Duration.Seconds()
	if err := os.MkdirAll(opts.Out, 0o755); err != nil {
		return rep, fmt.Errorf("create output directory: %w", err)
	}
	out := filepath.Join(opts.Out, ReportFile)
	// A run that fails must not leave an earlier run's numbers behind.
	if err := os.Remove(out); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return rep, err
	}
	ids, err := players(ctx, opts.In)
	if err != nil {
		return rep, err
	}
	rep.Players = len(ids)
	if err := opts.Store.ResetSyntheticUsers(ctx, Prefix, ids); err != nil {
		return rep, err
	}

	cl, err := kgo.NewClient(kgo.SeedBrokers(opts.Brokers...))
	if err != nil {
		return rep, fmt.Errorf("kafka client: %w", err)
	}
	defer cl.Close()
	adm := kadm.NewClient(cl)
	topic := opts.Topic
	if topic == "" {
		topic = fmt.Sprintf("zz-load-%d", time.Now().UnixNano())
	}
	producer, err := stream.NewProducer(ctx, opts.Brokers, topic) // creates the topic
	if err != nil {
		return rep, err
	}
	defer producer.Close()
	if opts.Topic == "" {
		defer func() {
			cleanup, done := context.WithTimeout(context.WithoutCancel(ctx), stopTimeout)
			defer done()
			_, delErr := adm.DeleteTopic(cleanup, topic)
			err = errors.Join(err, delErr)
		}()
	}
	if err := unused(ctx, adm, opts.Store, topic); err != nil {
		return rep, err
	}

	trackerReport := filepath.Join(opts.Out, "tracker.json")
	tracker, err := start(ctx, opts.Tracker, topic, trackerReport)
	if err != nil {
		return rep, err
	}
	defer tracker.kill()
	if err := tracker.joined(ctx, adm, topic); err != nil {
		return rep, err
	}

	slog.Info("producing") // loadtest/both/run.sh starts the page load on this
	if rep.Produced, err = produce(ctx, producer, opts, tracker.exited); err != nil {
		return rep, err
	}
	sent := time.Now()
	if err := tracker.drain(ctx, opts.Store, topic, rep.Produced.Events); err != nil {
		return rep, err
	}
	rep.DrainSeconds = time.Since(sent).Seconds()
	if err := tracker.stop(); err != nil {
		return rep, err
	}

	data, err := os.ReadFile(trackerReport)
	if err != nil {
		return rep, fmt.Errorf("read the tracker's report: %w", err)
	}
	if err := json.Unmarshal(data, &rep.Tracker); err != nil {
		return rep, fmt.Errorf("read the tracker's report: %w", err)
	}
	if err := os.Remove(trackerReport); err != nil {
		return rep, err
	}
	if rep.Tracker.Events != rep.Produced.Events {
		return rep, fmt.Errorf("the tracker committed %d events of %d sent", rep.Tracker.Events, rep.Produced.Events)
	}
	if data, err = json.MarshalIndent(rep, "", "  "); err != nil {
		return rep, err
	}
	return rep, os.WriteFile(out, append(data, '\n'), 0o644)
}

// unused refuses a topic with messages or stored offsets: the count of events
// applied would start above zero, and the tracker would not start at the start.
func unused(ctx context.Context, adm *kadm.Client, db *store.Store, topic string) error {
	offsets, err := db.StreamOffsets(ctx, topic)
	if err != nil {
		return err
	}
	ends, err := adm.ListEndOffsets(ctx, topic)
	if err == nil {
		err = ends.Error()
	}
	if err != nil {
		return fmt.Errorf("read topic %s: %w", topic, err)
	}
	for _, end := range ends[topic] {
		if end.Offset > 0 {
			return fmt.Errorf("topic %s already has messages; use one that is unused", topic)
		}
	}
	if len(offsets) > 0 {
		return fmt.Errorf("the database already has offsets for topic %s; use one that is unused", topic)
	}
	return nil
}

// due is when event i should be sent, after the start.
func due(i int64, rate float64) time.Duration {
	if rate <= 0 {
		return 0
	}
	return time.Duration(float64(i) / rate * float64(time.Second))
}

// produce sends the games at the asked rate. A producer that falls behind sends
// without pausing until it has caught up, so the load does not slacken when the
// system under it does.
func produce(ctx context.Context, p *stream.Producer, opts Options, trackerExited <-chan struct{}) (Produced, error) {
	var (
		mu     sync.Mutex
		acked  int64
		failed error
	)
	done := func(err error) {
		mu.Lock()
		defer mu.Unlock()
		if err == nil {
			acked++
		} else if failed == nil {
			failed = err
		}
	}
	var sent int64
	stopped := false // by the duration, not by the end of the data
	start := time.Now()
	err := readGames(ctx, opts.In, func(game *[2]features.Row, mine int) (bool, error) {
		at := due(sent, opts.Rate)
		if opts.Duration > 0 && (at >= opts.Duration || time.Since(start) >= opts.Duration) {
			stopped = true
			return false, nil
		}
		if wait := time.Until(start.Add(at)); wait > 0 {
			select {
			case <-ctx.Done():
				return false, ctx.Err()
			case <-time.After(wait):
			}
		}
		select {
		case <-trackerExited:
			return false, errors.New("the tracker ended early")
		default:
		}
		mu.Lock()
		err := failed
		mu.Unlock()
		if err != nil {
			return false, err
		}
		// Both rows go under the player's key, as the live producer sends them.
		id := game[mine].PlayerKey
		for i := range game {
			row := game[i]
			row.PlayerKey = features.PlayerKey(opts.Salt, row.PlayerKey)
			row.OpponentKey = features.PlayerKey(opts.Salt, row.OpponentKey)
			if err := p.Publish(ctx, id, history.SiteLichess, &row, done); err != nil {
				return false, err
			}
			sent++
		}
		return true, nil
	})
	if err != nil {
		return Produced{}, fmt.Errorf("produce: %w", err)
	}
	// Keep to the duration when the last event was due before its end.
	if stopped && opts.Rate > 0 {
		select {
		case <-ctx.Done():
		case <-time.After(time.Until(start.Add(opts.Duration))):
		}
	}
	if err := p.Flush(ctx); err != nil {
		return Produced{}, fmt.Errorf("produce: %w", err)
	}
	seconds := time.Since(start).Seconds()
	mu.Lock()
	defer mu.Unlock()
	if failed != nil {
		return Produced{}, fmt.Errorf("produce: %w", failed)
	}
	return Produced{Events: acked, Seconds: seconds, PerSecond: float64(acked) / seconds, Exhausted: !stopped}, nil
}

// child is the running tracker.
type child struct {
	cancel context.CancelFunc // sends SIGTERM
	exited chan struct{}      // closed once err is set
	err    error
	group  string
}

func start(ctx context.Context, command func(ctx context.Context, topic, group, report string) *exec.Cmd, topic, report string) (*child, error) {
	// Not ctx: the tracker is stopped when the replay is done with it.
	childCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	c := &child{cancel: cancel, exited: make(chan struct{}), group: topic}
	cmd := command(childCtx, topic, c.group, report)
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = stopTimeout // then it is killed
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("start the tracker: %w", err)
	}
	go func() {
		c.err = cmd.Wait()
		close(c.exited)
	}()
	return c, nil
}

// kill ends the tracker if it still runs, and waits for it.
func (c *child) kill() {
	c.cancel()
	<-c.exited
}

// stop ends the tracker cleanly; it writes its report on the way out.
func (c *child) stop() error {
	c.cancel()
	<-c.exited
	// Wait reports the cancel itself when the process ended well after it.
	if c.err != nil && !errors.Is(c.err, context.Canceled) {
		return fmt.Errorf("the tracker failed: %w", c.err)
	}
	return nil
}

func (c *child) wait(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.exited:
		return fmt.Errorf("the tracker ended early: %v", c.err)
	case <-time.After(pollEvery):
		return nil
	}
}

// joined waits until the tracker has its partitions, so that the first events
// do not wait for it to start.
func (c *child) joined(ctx context.Context, adm *kadm.Client, topic string) error {
	deadline := time.Now().Add(joinTimeout)
	for {
		groups, err := adm.DescribeGroups(ctx, c.group)
		if g := groups[c.group]; err == nil && g.State == "Stable" && len(g.Members) > 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the tracker did not join its group for %s within %s", topic, joinTimeout)
		}
		if err := c.wait(ctx); err != nil {
			return err
		}
	}
}

// drain waits until the stored offsets cover every event sent.
func (c *child) drain(ctx context.Context, db *store.Store, topic string, events int64) error {
	var applied int64
	moved := time.Now()
	for {
		offsets, err := db.StreamOffsets(ctx, topic)
		if err != nil {
			return err
		}
		var sum int64
		for _, next := range offsets {
			sum += next
		}
		if sum >= events {
			return nil
		}
		if sum > applied {
			applied, moved = sum, time.Now()
		}
		if time.Since(moved) > stallTimeout {
			return fmt.Errorf("the tracker stopped at %d of %d events", sum, events)
		}
		if err := c.wait(ctx); err != nil {
			return err
		}
	}
}

// Table prints the report's main numbers.
func (r Report) Table(w io.Writer) {
	asked := "as fast as possible"
	if r.RateAsked > 0 {
		asked = fmt.Sprintf("%.0f events/s asked", r.RateAsked)
	}
	t, lag := r.Tracker, r.Tracker.LagSeconds
	fmt.Fprintf(w, "%-20s %d in %.1f s = %.0f/s (%s)\n", "produced", r.Produced.Events, r.Produced.Seconds, r.Produced.PerSecond, asked)
	fmt.Fprintf(w, "%-20s %d in %.1f s = %.0f/s\n", "handled by tracker", t.Events, t.SpanSeconds, t.EventsPerSecond)
	fmt.Fprintf(w, "%-20s p50 %.3f  p95 %.3f  p99 %.3f  max %.3f\n", "end-to-end lag, s", lag.P50, lag.P95, lag.P99, lag.Max)
	fmt.Fprintf(w, "%-20s max %d messages in %d samples\n", "consumer lag", t.ConsumerLagMax, len(t.ConsumerLag))
	fmt.Fprintf(w, "%-20s %.1f s after the last event\n", "drained", r.DrainSeconds)
	n := t.Counts
	fmt.Fprintf(w, "%-20s scored %d  excluded %d  duplicate %d  late %d  unpaired %d  rejected %d  gone %d\n", "games",
		n.Scored, n.Excluded, n.Duplicate, n.Late, n.Unpaired, n.Rejected, n.Gone)
	if r.Produced.Exhausted && r.DurationSeconds > 0 {
		fmt.Fprintf(w, "the dataset ran out before the %.0f s did; make a larger one with loadgen -games\n", r.DurationSeconds)
	}
}
