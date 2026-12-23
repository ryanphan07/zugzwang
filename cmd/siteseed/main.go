// Command siteseed fills the load test's throwaway database with synthetic
// players and prints their session cookie values as a JSON array.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/ryanphan07/zugzwang/internal/siteload"
)

func main() {
	players := flag.Int("players", 500, "synthetic players to create")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// The environment only, never .env: this must not pick up a developer's database.
	cookies, err := siteload.Seed(ctx, os.Getenv("ZZ_DATABASE_URL"), *players)
	if err == nil {
		err = json.NewEncoder(os.Stdout).Encode(cookies)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "siteseed:", err)
		os.Exit(1)
	}
}
