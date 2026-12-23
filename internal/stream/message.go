// Package stream carries finished games through Kafka to a session tracker that
// scores each one with internal/tilt. Its results are exact after a crash
// because a batch's points, player states and next offset commit in one Postgres
// transaction (internal/store.ApplyStream); Kafka's committed offsets are unused.
package stream

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/ryanphan07/zugzwang/internal/features"
	"github.com/ryanphan07/zugzwang/internal/history"
)

// Topic holds one message per player-game row, keyed by player, so one
// partition has all of a player's games in order. The partition count is fixed:
// changing it would move players to partitions their offsets know nothing about.
const (
	Topic      = "game-results"
	partitions = 6
	version    = 1
)

// message is the value of a record. A game is two messages under one key, the
// player's row and the opponent's, because its estimated end needs both clocks
// (D29). The opponent is only a salted key, as in the games table (D34).
type message struct {
	V      int           `json:"v"`
	UserID string        `json:"user_id"`
	Site   string        `json:"site"`
	Row    *features.Row `json:"row"`
}

func recordKey(userID, site string) []byte { return []byte(site + ":" + userID) }

// The fixed reasons in stream_rejects.
const (
	rejectUndecodable = "undecodable"     // not JSON of the expected shape
	rejectVersion     = "unknown_version" // a version this tracker does not know
	rejectInvalid     = "invalid_message" // decoded, but not a usable game row for its key
	rejectPlayer      = "unknown_player"  // the site has no account for this user, or it is not their game
	rejectNoUser      = "no_user"         // not signed in, or left and deleted their data
)

// decode returns the message, or the reason it is rejected.
func decode(r *kgo.Record) (m message, reason string) {
	// Once for a good message: decoding is most of the tracker's CPU time.
	if json.Unmarshal(r.Value, &m) != nil {
		// Not this shape. A later version may have changed it, so the version
		// alone decides which reason this is.
		var head struct {
			V int `json:"v"`
		}
		if json.Unmarshal(r.Value, &head) != nil || head.V == version {
			return m, rejectUndecodable
		}
		return m, rejectVersion
	}
	if m.V != version {
		return m, rejectVersion
	}
	row := m.Row
	switch {
	case row == nil, m.UserID == "", row.GameID == "", row.UTCStart.IsZero(),
		m.Site != history.SiteLichess && m.Site != history.SiteChessCom,
		row.Color != "white" && row.Color != "black",
		row.Score != 0 && row.Score != 0.5 && row.Score != 1,
		!bytes.Equal(r.Key, recordKey(m.UserID, m.Site)),
		// Postgres text cannot hold a NUL, and JSON can only write one this way.
		bytes.Contains(r.Value, []byte(`\u0000`)):
		return m, rejectInvalid
	}
	return m, ""
}

// EnsureTopic creates the topic if it is missing and waits until the broker
// knows it. A topic with another
// partition count is an error, not something to work with.
func EnsureTopic(ctx context.Context, brokers []string, topic string) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cl, err := kgo.NewClient(kgo.SeedBrokers(brokers...))
	if err != nil {
		return fmt.Errorf("kafka client: %w", err)
	}
	defer cl.Close()
	adm := kadm.NewClient(cl)
	// One broker, so one replica (D4). Messages outlive a deleted user until
	// they expire, so they expire: a week, in segments of a day.
	_, err = adm.CreateTopic(ctx, partitions, 1, map[string]*string{
		"retention.ms": kadm.StringPtr(fmt.Sprint((7 * 24 * time.Hour).Milliseconds())),
		"segment.ms":   kadm.StringPtr(fmt.Sprint((24 * time.Hour).Milliseconds())),
	}, topic)
	if err != nil && !errors.Is(err, kerr.TopicAlreadyExists) {
		return fmt.Errorf("create topic %s: %w", topic, err)
	}
	// The broker answers before the new topic is in its metadata, and refuses
	// messages until it is.
	topics, err := adm.ListTopics(ctx, topic)
	for err == nil && errors.Is(topics.Error(), kerr.UnknownTopicOrPartition) {
		select {
		case <-ctx.Done():
			return fmt.Errorf("read topic %s: %w", topic, ctx.Err())
		case <-time.After(50 * time.Millisecond):
			topics, err = adm.ListTopics(ctx, topic)
		}
	}
	if err = cmp.Or(err, topics.Error()); err != nil {
		return fmt.Errorf("read topic %s: %w", topic, err)
	}
	if n := len(topics[topic].Partitions); n != partitions {
		return fmt.Errorf("topic %s has %d partitions, want %d", topic, n, partitions)
	}
	return nil
}
