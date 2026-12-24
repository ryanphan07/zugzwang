package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/ryanphan07/zugzwang/internal/auth"
	"github.com/ryanphan07/zugzwang/internal/config"
	"github.com/ryanphan07/zugzwang/internal/follow"
	"github.com/ryanphan07/zugzwang/internal/history"
	"github.com/ryanphan07/zugzwang/internal/importer"
	"github.com/ryanphan07/zugzwang/internal/sources"
	"github.com/ryanphan07/zugzwang/internal/store"
	"github.com/ryanphan07/zugzwang/internal/web"
)

// lichessBaseURL is a variable only so that the command's tests can point every
// Lichess request at a fake.
var lichessBaseURL = history.LichessBaseURL

// runServe wires the site together (D78-D80). One sources.Client is shared by
// sign-in, imports and the follower, so the whole process sends one request at
// a time (D2).
func runServe(ctx context.Context) (err error) {
	cfg, err := config.Load(".env")
	if err != nil {
		return err
	}
	key, keyErr := cfg.RequireTokenKey()
	limit, limitErr := cfg.MaxFollowed()
	cloudFront, cloudFrontErr := cfg.BehindCloudFront()
	if err := errors.Join(keyErr, limitErr, cloudFrontErr, cfg.RequireContactEmail(), cfg.RequirePlayerSalt(), cfg.RequireBaseURL()); err != nil {
		return err
	}
	sealer, err := auth.NewSealer(key)
	if err != nil {
		return err
	}
	db, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()
	applied, err := db.Migrate(ctx)
	if err != nil {
		return err
	}
	slog.Info("database ready", "migrations_applied", applied)

	client := sources.New(cfg.ContactEmail)
	opts := importer.Options{
		Store: db, Client: client, DataDir: cfg.DataDir, Salt: cfg.PlayerSalt, LichessURL: lichessBaseURL,
		Owner: cfg.LichessUser, OwnerChessCom: cfg.ChessComUser,
	}
	ctx, cancel := context.WithCancel(ctx)
	im := importer.New(ctx, opts)
	worker := make(chan error, 1)
	go func() {
		worker <- im.Run()
		cancel() // without its worker the site should stop, not queue imports forever
	}()
	follower := &siteFollower{
		brokers: strings.Split(cfg.KafkaBrokers, ","),
		opts: follow.Options{
			Store: db, Client: client, Sealer: sealer, Salt: cfg.PlayerSalt, Max: limit, BaseURL: lichessBaseURL,
		},
	}
	followed := make(chan struct{})
	go func() {
		defer close(followed)
		follower.run(ctx)
	}()
	defer func() { // runs before db.Close, so neither goroutine sees a closed pool
		cancel()
		<-followed
		err = errors.Join(err, <-worker)
	}()

	handler, err := web.New(web.Options{
		Store: db, Importer: im, Sealer: sealer, BaseURL: cfg.BaseURL,
		Lichess: auth.NewLichess(lichessBaseURL, cfg.BaseURL, client),
		Cookies: &auth.Cookies{Sealer: sealer, Secure: strings.HasPrefix(cfg.BaseURL, "https://"), Now: time.Now},
		IsOwner: opts.IsOwner, OwnerChessCom: cfg.ChessComUser,
		FollowState: follower.State, BehindCloudFront: cloudFront,
	})
	if err != nil {
		return err
	}
	if err := web.Serve(ctx, cfg.Listen, handler); err != nil {
		return fmt.Errorf("serve: %w", err)
	}
	return nil
}
