package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/ryanphan07/zugzwang/internal/config"
	"github.com/ryanphan07/zugzwang/internal/features"
	"github.com/ryanphan07/zugzwang/internal/history"
	"github.com/ryanphan07/zugzwang/internal/importer"
	"github.com/ryanphan07/zugzwang/internal/store"
	"github.com/ryanphan07/zugzwang/internal/stream"
)

// openStream is what tracker and replay-games share: the settings and a
// migrated database.
func openStream(ctx context.Context) (config.Config, *store.Store, error) {
	cfg, err := config.Load(".env")
	if err != nil {
		return cfg, nil, err
	}
	if err := cfg.RequirePlayerSalt(); err != nil {
		return cfg, nil, err
	}
	db, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return cfg, nil, err
	}
	if _, err := db.Migrate(ctx); err != nil {
		db.Close()
		return cfg, nil, err
	}
	return cfg, db, nil
}

// playerKeys finds a user's own salted key on a site. A Lichess user ID is the
// account name; the one Chess.com account belongs to the owner (D78).
func playerKeys(cfg config.Config) func(userID, site string) (string, bool) {
	owner := importer.Options{Owner: cfg.LichessUser, OwnerChessCom: cfg.ChessComUser}
	return func(userID, site string) (string, bool) {
		switch {
		case site == history.SiteLichess:
			return features.PlayerKey(cfg.PlayerSalt, userID), true
		case site == history.SiteChessCom && owner.IsOwner(userID):
			return features.PlayerKey(cfg.PlayerSalt, cfg.ChessComUser), true
		}
		return "", false
	}
}

// runTracker scores games until it is told to stop. SIGTERM ends it cleanly:
// the batch in progress commits and the group hears that it left. It prints
// counts only. It waits out a database or broker outage and stops on any other
// error. With -report or -metrics-port it also measures lag and throughput.
func runTracker(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("tracker", flag.ContinueOnError)
	group := fs.String("group", "zz-tracker", "Kafka consumer group; trackers in one group share the partitions")
	topic := fs.String("topic", stream.Topic, "topic to read")
	batch := fs.Int("batch", 0, "most messages per transaction; 0 means the default")
	sessionTimeout := fs.Duration("session-timeout", 0, "how long the group waits for a tracker that died; 0 means the default")
	port := fs.Int("metrics-port", 0, "serve /metrics and /debug/pprof on 127.0.0.1 at this port; 0 means off")
	report := fs.String("report", "", "write what was measured to this JSON file when told to stop")
	warmup := fs.Duration("warmup", 0, "leave messages produced in this time, from the first one, out of the lag figures")
	if err := fs.Parse(args); err != nil || *group == "" || *topic == "" || *batch < 0 || *sessionTimeout < 0 || *warmup < 0 || !validPort(*port) || fs.NArg() > 0 {
		return errUsage
	}
	cfg, db, err := openStream(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	start := time.Now()
	brokers := strings.Split(cfg.KafkaBrokers, ",")
	var metrics *stream.Metrics
	if *port != 0 || *report != "" {
		metrics = stream.NewMetrics()
		metrics.SkipWarmup(*warmup)
	}
	if *report != "" {
		metrics.KeepSeries()
	}
	t := stream.NewSupervisor(stream.Options{
		Brokers: brokers, Topic: *topic, Group: *group, Store: db,
		PlayerKey: playerKeys(cfg), Batch: *batch, SessionTimeout: *sessionTimeout, Metrics: metrics,
	})
	if *port != 0 {
		_, stop, err := metricsServer(*port, metrics, t.Counts)
		if err != nil {
			return err
		}
		defer stop()
	}
	sampled := make(chan struct{})
	sampleCtx, stopSampling := context.WithCancel(ctx)
	defer stopSampling()
	go func() {
		defer close(sampled)
		if metrics != nil {
			metrics.SampleBacklog(sampleCtx, brokers, *topic, db, time.Second)
		}
	}()
	slog.Info("tracker started", "topic", *topic, "group", *group)
	err = t.Run(ctx)
	stopSampling()
	<-sampled
	n := t.Counts()
	fmt.Printf("scored=%d\nexcluded=%d\nduplicate=%d\nlate=%d\nunpaired=%d\nrejected=%d\ngone=%d\nwall_time=%s\n",
		n.Scored, n.Excluded, n.Duplicate, n.Late, n.Unpaired, n.Rejected, n.Gone, time.Since(start).Round(time.Millisecond))
	if err != nil {
		return fmt.Errorf("tracker: %w", err)
	}
	if *report != "" {
		return writeReport(*report, metrics.Report(n))
	}
	return nil
}

func writeReport(path string, r stream.Report) error {
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return fmt.Errorf("tracker report: %w", err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
		return fmt.Errorf("tracker report: %w", err)
	}
	return nil
}

// runReplayGames sends a player's rows from local Parquet to the topic in time
// order. Only a player who has signed in can be replayed (D10). Running it
// again changes nothing: the tracker ignores games it already has.
func runReplayGames(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("replay-games", flag.ContinueOnError)
	in := fs.String("in", "", "a parser or history output directory of Parquet files")
	user := fs.String("user", "", "the signed-in player's Lichess ID")
	site := fs.String("site", history.SiteLichess, "the site the games are from, lichess or chesscom (the owner only)")
	topic := fs.String("topic", stream.Topic, "topic to write")
	if err := fs.Parse(args); err != nil || *in == "" || *user == "" || *topic == "" || fs.NArg() > 0 {
		return errUsage
	}
	cfg, db, err := openStream(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	id := strings.ToLower(*user) // as users.lichess_id
	key, ok := playerKeys(cfg)(id, *site)
	if !ok {
		return errors.New("replay-games: this user has no account on that site")
	}
	if ok, err := db.HasUser(ctx, id); err != nil {
		return err
	} else if !ok {
		return errors.New("replay-games: this user has not signed in, so their games cannot be tracked")
	}

	start := time.Now()
	rows, err := stream.PlayerRows(ctx, *in, key)
	if err != nil {
		return fmt.Errorf("replay-games: %w", err)
	}
	p, err := stream.NewProducer(ctx, strings.Split(cfg.KafkaBrokers, ","), *topic)
	if err != nil {
		return fmt.Errorf("replay-games: %w", err)
	}
	defer p.Close()
	if err := p.Send(ctx, id, *site, rows); err != nil {
		return fmt.Errorf("replay-games: %w", err)
	}
	fmt.Printf("messages=%d\nwall_time=%s\n", len(rows), time.Since(start).Round(time.Millisecond))
	return nil
}
