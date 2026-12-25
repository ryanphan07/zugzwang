package main

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestSignupsArguments(t *testing.T) {
	for _, args := range [][]string{{"-h"}, {"extra"}, {"-nope"}} {
		if err := run(context.Background(), append([]string{"signups"}, args...)); !errors.Is(err, errUsage) {
			t.Errorf("%v: error = %v, want usage", args, err)
		}
	}
}

func TestSignupsDatabaseErrors(t *testing.T) {
	for _, tc := range []struct{ name, url, want string }{
		// Set but empty: neither .env nor the local default fills it in.
		{"unset", "", "ZZ_DATABASE_URL is not set"},
		{"not a URL", "postgres://someone:hunter2@[bad", "cannot open the database"},
		{"nothing listening", "postgres://someone:hunter2@127.0.0.1:1/secretdb?connect_timeout=2", "cannot open the database"},
	} {
		t.Setenv("ZZ_DATABASE_URL", tc.url)
		err := runSignups(context.Background(), nil)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error = %v, want %q", tc.name, err, tc.want)
			continue
		}
		if strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%s: error shows the password: %v", tc.name, err)
		}
	}
}
