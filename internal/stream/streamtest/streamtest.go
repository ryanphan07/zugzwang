// Package streamtest gives stream tests a topic of their own on a real broker,
// and synthetic games to send through it.
package streamtest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	mrand "math/rand/v2"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/ryanphan07/zugzwang/internal/features"
)

// Topic returns the test broker, an admin client, and a topic name no other
// test uses, deleted when the test ends. The code under test creates the topic.
// Without ZZ_TEST_KAFKA_BROKERS the test is skipped (make check sets it).
func Topic(t *testing.T) (brokers []string, adm *kadm.Client, topic string) {
	t.Helper()
	env := os.Getenv("ZZ_TEST_KAFKA_BROKERS")
	if env == "" {
		t.Skip("ZZ_TEST_KAFKA_BROKERS is unset; make check starts Kafka and sets it")
	}
	brokers = strings.Split(env, ",")
	cl, err := kgo.NewClient(kgo.SeedBrokers(brokers...))
	if err != nil {
		t.Fatal(err)
	}
	adm = kadm.NewClient(cl)
	suffix := make([]byte, 8)
	rand.Read(suffix)
	topic = "zz-test-" + hex.EncodeToString(suffix)
	t.Cleanup(func() {
		defer cl.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if _, err := adm.DeleteTopic(ctx, topic); err != nil {
			t.Logf("delete topic: %v", err)
		}
	})
	return brokers, adm, topic
}

// Games returns n games of one player in time order, both rows of each, the
// player's first in half of them. They cover what moves the session state:
// losing streaks, draws, session gaps, overlaps, losses on time and losses the
// analysis excludes. The same r gives the same games.
func Games(r *mrand.Rand, playerKey string, n int) []features.Row {
	at := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	rows := make([]features.Row, 0, 2*n)
	for i := range n {
		at = at.Add(time.Duration(60+r.IntN(600)) * time.Second)
		if r.IntN(8) == 0 {
			at = at.Add(time.Duration(r.IntN(7200)) * time.Second)
		}
		base := []int32{15, 60, 180, 300, 600}[r.IntN(5)]
		start, end, oppEnd := base, r.Int32N(base+1), r.Int32N(base+1)
		me := features.Row{
			GameID: fmt.Sprintf("g%05d", i), Color: []string{"white", "black"}[r.IntN(2)], PlayerKey: playerKey, OpponentKey: "opponent",
			UTCStart: at, Speed: "blitz", BaseSeconds: base, IncrementSeconds: r.Int32N(3), Rating: 1400 + r.Int32N(200), OpponentRating: 1400 + r.Int32N(200),
			Score: []float64{0, 0, 0, 1, 1, 0.5}[r.IntN(6)], Termination: "Normal", Plies: 2 + r.Int32N(80),
			ClockStartS: &start, ClockEndS: &end, MovesSAN: "e4 e5",
		}
		if me.Score == 0 {
			switch r.IntN(10) {
			case 0:
				me.Termination = "Rules infraction"
			case 1, 2:
				me.Termination, me.LostOnTime = "Time forfeit", true
			}
		}
		opp := me
		opp.PlayerKey, opp.OpponentKey, opp.Rating, opp.OpponentRating = me.OpponentKey, me.PlayerKey, me.OpponentRating, me.Rating
		opp.Score, opp.LostOnTime, opp.ClockEndS = 1-me.Score, false, &oppEnd
		opp.Color = map[string]string{"white": "black", "black": "white"}[me.Color]
		if r.IntN(2) == 0 {
			rows = append(rows, me, opp)
		} else {
			rows = append(rows, opp, me)
		}
	}
	return rows
}
