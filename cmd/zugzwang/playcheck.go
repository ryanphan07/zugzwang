package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ryanphan07/zugzwang/internal/config"
	"github.com/ryanphan07/zugzwang/internal/playcheck"
	"github.com/ryanphan07/zugzwang/internal/store"
)

// runPlayCheck watches the site and the tracker that scripts/play-check.sh has
// started. With -mask it only prints the end of a log, masked.
func runPlayCheck(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("play-check", flag.ContinueOnError)
	mask := fs.String("mask", "", "print the last lines of this log, masked, and stop")
	serveLog := fs.String("serve-log", "", "the site's log file")
	trackerLog := fs.String("tracker-log", "", "the tracker's log file")
	servePID := fs.Int("serve-pid", 0, "the site's process ID")
	trackerPID := fs.Int("tracker-pid", 0, "the tracker's process ID")
	out := fs.String("out", "", "also save the printed lines to this file")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		return errUsage
	}
	cfg, err := config.Load(".env")
	if err != nil {
		return err
	}
	names := []string{cfg.LichessUser, cfg.ChessComUser}
	if *mask != "" {
		log, err := os.ReadFile(*mask)
		if err != nil {
			return err
		}
		fmt.Println(strings.Join(playcheck.Tail(log, names...), "\n"))
		return nil
	}
	if *serveLog == "" || *trackerLog == "" || *servePID <= 0 || *trackerPID <= 0 || *out == "" {
		return errUsage
	}
	if err := cfg.RequirePlayerSalt(); err != nil {
		return err
	}
	db, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := os.MkdirAll(filepath.Dir(*out), 0o755); err != nil {
		return err
	}
	f, err := os.Create(*out)
	if err != nil {
		return err
	}
	defer f.Close()
	read := func(path string) func() []byte {
		return func() []byte {
			data, _ := os.ReadFile(path) // no log yet reads as an empty one
			return data
		}
	}
	err = playcheck.Run(ctx, playcheck.Options{
		Store: db, Brokers: strings.Split(cfg.KafkaBrokers, ","), Topic: followTopic, PlayerKey: playerKeys(cfg),
		ServeLog: read(*serveLog), TrackerLog: read(*trackerLog),
		ServeAlive: alive(*servePID), TrackerAlive: alive(*trackerPID),
		Out: io.MultiWriter(os.Stdout, f), SiteURL: cfg.BaseURL, Names: names,
		// Two minutes of slack for a clock that differs from Lichess's.
		Since: time.Now().Add(-2 * time.Minute),
	})
	fmt.Println("saved to " + *out)
	if errors.Is(err, context.Canceled) {
		return errors.New("play-check: stopped")
	}
	return err
}

// alive reports whether the process runs. One that has ended but was not yet
// collected by its parent does not.
func alive(pid int) func() bool {
	return func() bool {
		stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		if err != nil {
			return false
		}
		i := strings.LastIndexByte(string(stat), ')') // the state follows the name
		return i >= 0 && i+2 < len(stat) && stat[i+2] != 'Z'
	}
}
