package main

import (
	"context"
	"flag"
	"os"

	"github.com/ryanphan07/zugzwang/internal/config"
	"github.com/ryanphan07/zugzwang/internal/store"
)

// runSignups prints the first sign-in counts (D108). The live host's image
// holds only this binary, so it is how they are read there.
func runSignups(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("signups", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		return errUsage
	}
	if _, err := config.Load(".env"); err != nil {
		return err
	}
	// Not Config.DatabaseURL, which falls back to the local database: nobody
	// reads the wrong one by accident (D108).
	return store.PrintSignups(ctx, os.Getenv("ZZ_DATABASE_URL"), os.Stdout)
}
