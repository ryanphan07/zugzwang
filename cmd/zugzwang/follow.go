package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"strings"

	"github.com/ryanphan07/zugzwang/internal/auth"
	"github.com/ryanphan07/zugzwang/internal/follow"
	"github.com/ryanphan07/zugzwang/internal/history"
	"github.com/ryanphan07/zugzwang/internal/sources"
	"github.com/ryanphan07/zugzwang/internal/stream"
)

// followBaseURL is a variable only so that the command's test can point it at a
// fake Lichess.
var followBaseURL = history.LichessBaseURL

// runFollow sends followed players' finished games to the topic until it is told
// to stop. SIGTERM ends it cleanly: the streams close, and what was not sent is
// exported at the next start.
func runFollow(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("follow", flag.ContinueOnError)
	topic := fs.String("topic", stream.Topic, "topic to write")
	if err := fs.Parse(args); err != nil || *topic == "" || fs.NArg() > 0 {
		return errUsage
	}
	cfg, db, err := openStream(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	key, keyErr := cfg.RequireTokenKey()
	limit, limitErr := cfg.MaxFollowed()
	if err := errors.Join(keyErr, limitErr, cfg.RequireContactEmail()); err != nil {
		return err
	}
	sealer, err := auth.NewSealer(key)
	if err != nil {
		return err
	}
	producer, err := stream.NewProducer(ctx, strings.Split(cfg.KafkaBrokers, ","), *topic)
	if err != nil {
		return fmt.Errorf("follow: %w", err)
	}
	defer producer.Close()
	slog.Info("follow started", "topic", *topic, "limit", limit)
	err = follow.New(follow.Options{
		Store: db, Client: sources.New(cfg.ContactEmail), Producer: producer, Sealer: sealer,
		Salt: cfg.PlayerSalt, Max: limit, BaseURL: followBaseURL,
	}).Run(ctx)
	if err != nil {
		return fmt.Errorf("follow: %w", err)
	}
	slog.Info("follow stopped")
	return nil
}
