// Command signups prints how many players have signed in, per UTC day and in
// total. It reads the database and never changes or migrates it.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/ryanphan07/zugzwang/internal/store"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// The environment only, never .env, and no default: nobody reads the wrong
	// database by accident.
	if err := run(ctx, os.Getenv("ZZ_DATABASE_URL"), os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "signups:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, url string, out io.Writer) error {
	// pgx would read an empty URL as "the local server".
	if url == "" {
		return errors.New("ZZ_DATABASE_URL is not set")
	}
	s, err := store.Open(ctx, url)
	if err != nil {
		// The cause is dropped: it quotes parts of the URL.
		return errors.New("cannot open the database: check ZZ_DATABASE_URL and that Postgres is running")
	}
	defer s.Close()
	counts, err := s.Signups(ctx)
	if err != nil {
		return err
	}
	_, err = io.WriteString(out, report(counts))
	return err
}

func report(c store.Signups) string {
	var b strings.Builder
	total := 0
	for _, d := range c.Days {
		fmt.Fprintf(&b, "%s %d\n", d.Day.Format(time.DateOnly), d.Players)
		total += d.Players
	}
	fmt.Fprintf(&b, "first_signins_total %d\naccounts_now %d\nfollowing_now %d\n", total, c.AccountsNow, c.FollowingNow)
	b.WriteString("These are first sign-ins, not different people: a player who deleted their data and came back counts again.\n")
	return b.String()
}
