// Package testflag registers the -update flag. Every test package under
// internal/ imports it, so `go test ./internal/... -update` works: Go rejects
// the flag in any test binary that does not define it.
package testflag

import "flag"

// Update asks golden tests to rewrite their expected files.
var Update = flag.Bool("update", false, "rewrite golden files under testdata/golden")
