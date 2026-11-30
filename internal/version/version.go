// Package version reports the build version of the zugzwang binaries.
package version

// Version is set at build time with -ldflags "-X github.com/ryanphan07/zugzwang/internal/version.Version=<v>".
var Version = "dev"

// String returns the version shown by the CLI.
func String() string {
	return "zugzwang " + Version
}
