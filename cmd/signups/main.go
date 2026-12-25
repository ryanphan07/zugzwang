// Command signups prints how many players have signed in, per UTC day and in
// total. It reads the database and never changes or migrates it.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/ryanphan07/zugzwang/internal/store"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// The environment only, never .env, and no default: nobody reads the wrong
	// database by accident.
	if err := store.PrintSignups(ctx, os.Getenv("ZZ_DATABASE_URL"), os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "signups:", err)
		os.Exit(1)
	}
}
