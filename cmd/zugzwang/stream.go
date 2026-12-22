package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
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
// counts only.
func runTracker(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("tracker", flag.ContinueOnError)
	group := fs.String("group", "zz-tracker", "Kafka consumer group; trackers in one group share the partitions")
	topic := fs.String("topic", stream.Topic, "topic to read")
	batch := fs.Int("batch", 0, "most messages per transaction; 0 means the default")
	sessionTimeout := fs.Duration("session-timeout", 0, "how long the group waits for a tracker that died; 0 means the default")
	if err := fs.Parse(args); err != nil || *group == "" || *topic == "" || *batch < 0 || *sessionTimeout < 0 || fs.NArg() > 0 {
		return errUsage
	}
	cfg, db, err := openStream(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	start := time.Now()
	t := stream.NewTracker(stream.Options{
		Brokers: strings.Split(cfg.KafkaBrokers, ","), Topic: *topic, Group: *group, Store: db,
		PlayerKey: playerKeys(cfg), Batch: *batch, SessionTimeout: *sessionTimeout,
	})
	slog.Info("tracker started", "topic", *topic, "group", *group)
	err = t.Run(ctx)
	n := t.Counts()
	fmt.Printf("scored=%d\nexcluded=%d\nduplicate=%d\nlate=%d\nunpaired=%d\nrejected=%d\nwall_time=%s\n",
		n.Scored, n.Excluded, n.Duplicate, n.Late, n.Unpaired, n.Rejected, time.Since(start).Round(time.Millisecond))
	if err != nil {
		return fmt.Errorf("tracker: %w", err)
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
