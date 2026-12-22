package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// PlayerSite is one player's history on one site.
type PlayerSite struct{ UserID, Site string }

// GameKey is one game in one player's history.
type GameKey struct {
	PlayerSite
	GameID string
}

// GamePoint is a row of game_points. StreakBefore and SessionNo are nil exactly
// when InAnalysis is false.
type GamePoint struct {
	GameKey
	Color                     string
	Start                     time.Time
	SpeedClass                string
	Expected, Score, Residual float64
	StreakBefore, SessionNo   *int
	InAnalysis                bool
}

// Reject is a message the tracker could not use, by offset, with a fixed reason.
type Reject struct {
	Offset int64
	Reason string
}

// StreamBatch is what one Kafka batch changes.
type StreamBatch struct {
	Next    int64 // the next offset to read
	Points  []GamePoint
	States  map[PlayerSite]json.RawMessage
	Rejects []Reject
}

// StreamOffsets returns the next offset to read of every partition of the topic
// that has one.
func (s *Store) StreamOffsets(ctx context.Context, topic string) (map[int32]int64, error) {
	rows, err := s.pool.Query(ctx, `SELECT partition, next_offset FROM stream_offsets WHERE topic = $1`, topic)
	if err != nil {
		return nil, fmt.Errorf("read stream offsets: %w", err)
	}
	offsets := map[int32]int64{}
	var partition int32
	var next int64
	if _, err := pgx.ForEachRow(rows, []any{&partition, &next}, func() error {
		offsets[partition] = next
		return nil
	}); err != nil {
		return nil, fmt.Errorf("read stream offsets: %w", err)
	}
	return offsets, nil
}

// StreamTx reads what a batch depends on, inside the transaction that commits it.
type StreamTx struct{ tx pgx.Tx }

// ApplyStream runs fn in one transaction and commits what it returns, all or
// nothing. The partition's stream_offsets row is locked first, so two trackers
// that both believe they own the partition go one after the other, and fn sees
// the offset the last one committed. A nil batch changes nothing.
func (s *Store) ApplyStream(ctx context.Context, topic string, partition int32, fn func(tx StreamTx, next int64) (*StreamBatch, error)) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO stream_offsets VALUES ($1, $2, 0) ON CONFLICT DO NOTHING`, topic, partition); err != nil {
			return err
		}
		var next int64
		if err := tx.QueryRow(ctx, `SELECT next_offset FROM stream_offsets WHERE topic = $1 AND partition = $2 FOR UPDATE`,
			topic, partition).Scan(&next); err != nil {
			return err
		}
		b, err := fn(StreamTx{tx}, next)
		if err != nil || b == nil {
			return err
		}
		if b.Next <= next {
			return errors.New("the offset must move forward")
		}
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"game_points"}, []string{
			"user_id", "site", "game_id", "color", "utc_start", "speed_class", "expected", "score", "residual", "streak_before", "session_no", "in_analysis",
		}, pgx.CopyFromSlice(len(b.Points), func(i int) ([]any, error) {
			p := &b.Points[i]
			return []any{p.UserID, p.Site, p.GameID, p.Color, p.Start, p.SpeedClass, p.Expected, p.Score, p.Residual, p.StreakBefore, p.SessionNo, p.InAnalysis}, nil
		})); err != nil {
			return err
		}
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"stream_rejects"}, []string{"topic", "partition", "offset", "reason"},
			pgx.CopyFromSlice(len(b.Rejects), func(i int) ([]any, error) {
				return []any{topic, partition, b.Rejects[i].Offset, b.Rejects[i].Reason}, nil
			})); err != nil {
			return err
		}
		q := &pgx.Batch{}
		for k, state := range b.States {
			q.Queue(`INSERT INTO player_state (user_id, site, state) VALUES ($1, $2, $3)
				ON CONFLICT (user_id, site) DO UPDATE SET state = excluded.state, updated_at = now()`, k.UserID, k.Site, state)
		}
		q.Queue(`UPDATE stream_offsets SET next_offset = $3 WHERE topic = $1 AND partition = $2`, topic, partition, b.Next)
		return tx.SendBatch(ctx, q).Close()
	})
	if err != nil {
		return fmt.Errorf("apply stream batch: %w", err)
	}
	return nil
}

// Users returns when each of the users that exist was created. It locks their
// rows against deletion until the batch commits, so "delete my data" waits for
// the batch and then removes what it wrote, instead of failing it.
func (t StreamTx) Users(ctx context.Context, ids []string) (map[string]time.Time, error) {
	rows, err := t.tx.Query(ctx, `SELECT lichess_id, created_at FROM users WHERE lichess_id = ANY($1) ORDER BY lichess_id FOR KEY SHARE`, ids)
	if err != nil {
		return nil, err
	}
	users := map[string]time.Time{}
	var id string
	var created time.Time
	_, err = pgx.ForEachRow(rows, []any{&id, &created}, func() error {
		users[id] = created
		return nil
	})
	return users, err
}

// States returns the stored state of the players that have one.
func (t StreamTx) States(ctx context.Context, players []PlayerSite) (map[PlayerSite]json.RawMessage, error) {
	users, sites := make([]string, len(players)), make([]string, len(players))
	for i, p := range players {
		users[i], sites[i] = p.UserID, p.Site
	}
	rows, err := t.tx.Query(ctx, `SELECT user_id, site, state FROM player_state
		JOIN unnest($1::text[], $2::text[]) AS want (user_id, site) USING (user_id, site)`, users, sites)
	if err != nil {
		return nil, err
	}
	states := map[PlayerSite]json.RawMessage{}
	var k PlayerSite
	var state []byte
	_, err = pgx.ForEachRow(rows, []any{&k.UserID, &k.Site, &state}, func() error {
		states[k] = append(json.RawMessage(nil), state...)
		return nil
	})
	return states, err
}

// Scored returns which of the games already have a point.
func (t StreamTx) Scored(ctx context.Context, games []GameKey) (map[GameKey]bool, error) {
	users, sites, ids := make([]string, len(games)), make([]string, len(games)), make([]string, len(games))
	for i, g := range games {
		users[i], sites[i], ids[i] = g.UserID, g.Site, g.GameID
	}
	rows, err := t.tx.Query(ctx, `SELECT DISTINCT user_id, site, game_id FROM game_points
		JOIN unnest($1::text[], $2::text[], $3::text[]) AS want (user_id, site, game_id) USING (user_id, site, game_id)`, users, sites, ids)
	if err != nil {
		return nil, err
	}
	scored := map[GameKey]bool{}
	var g GameKey
	_, err = pgx.ForEachRow(rows, []any{&g.UserID, &g.Site, &g.GameID}, func() error {
		scored[g] = true
		return nil
	})
	return scored, err
}

// HasUser reports whether the user has signed in (D10: no one else has a profile).
func (s *Store) HasUser(ctx context.Context, userID string) (bool, error) {
	var ok bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT FROM users WHERE lichess_id = $1)`, userID).Scan(&ok); err != nil {
		return false, fmt.Errorf("read user: %w", err)
	}
	return ok, nil
}
