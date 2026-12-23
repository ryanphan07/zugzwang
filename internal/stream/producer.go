package stream

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/parquet-go/parquet-go"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/ryanphan07/zugzwang/internal/features"
)

// sendBatch is how many messages wait for the broker at a time.
const sendBatch = 500

// Producer writes games to the topic. The client's default is an idempotent
// producer that waits for every in-sync replica: a retry inside one Send never
// writes a message twice or out of order.
type Producer struct {
	cl    *kgo.Client
	topic string
}

// NewProducer creates the topic if needed.
func NewProducer(ctx context.Context, brokers []string, topic string) (*Producer, error) {
	if err := EnsureTopic(ctx, brokers, topic); err != nil {
		return nil, err
	}
	cl, err := kgo.NewClient(
		kgo.SeedBrokers(brokers...),
		kgo.DefaultProduceTopic(topic),
		kgo.UnknownTopicRetries(20),               // a topic created a moment ago may not have its leaders yet
		kgo.RecordDeliveryTimeout(30*time.Second), // a dead broker is an error, not a hang
	)
	if err != nil {
		return nil, fmt.Errorf("kafka client: %w", err)
	}
	return &Producer{cl, topic}, nil
}

// Close closes the connection. Send has already waited for its messages.
func (p *Producer) Close() { p.cl.Close() }

// Send writes one player's rows in the order given, which must be time order
// with both rows of a game together. After an error, sending the same rows again
// is safe: the tracker ignores the games it already has.
func (p *Producer) Send(ctx context.Context, userID, site string, rows []features.Row) error {
	key := recordKey(userID, site)
	for batch := range slices.Chunk(rows, sendBatch) {
		records := make([]*kgo.Record, len(batch))
		for i := range batch {
			value, err := json.Marshal(message{version, userID, site, &batch[i]})
			if err != nil {
				return fmt.Errorf("encode game: %w", err)
			}
			records[i] = &kgo.Record{Key: key, Value: value}
		}
		if err := p.cl.ProduceSync(ctx, records...).FirstErr(); err != nil {
			return fmt.Errorf("send games: %w", err)
		}
	}
	return nil
}

// PlayerRows reads both rows of every game the player took part in from the
// Parquet files in dir, in the order Send needs. Other games are read past and
// dropped.
func PlayerRows(ctx context.Context, dir, playerKey string) ([]features.Row, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "part-*.parquet"))
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("no part-*.parquet in %s", dir)
	}
	var out []features.Row
	for _, path := range paths {
		if err := playerRows(ctx, path, playerKey, &out); err != nil {
			return nil, fmt.Errorf("read %s: %w", filepath.Base(path), err)
		}
	}
	slices.SortStableFunc(out, func(a, b features.Row) int {
		return cmp.Or(a.UTCStart.Compare(b.UTCStart), cmp.Compare(a.GameID, b.GameID))
	})
	return out, nil
}

func playerRows(ctx context.Context, path, playerKey string, out *[]features.Row) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	r := parquet.NewGenericReader[features.Row](f)
	defer r.Close()
	for ctx.Err() == nil {
		rows := make([]features.Row, 5000)
		n, err := r.Read(rows)
		for _, row := range rows[:n] {
			if row.PlayerKey == playerKey || row.OpponentKey == playerKey {
				*out = append(*out, row)
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
	return ctx.Err()
}
