// Command zugzwang is the project's CLI. Subcommands arrive with the sessions that build them.
package main

import (
	"fmt"
	"os"

	"github.com/ryanphan07/zugzwang/internal/version"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "version" {
		fmt.Println(version.String())
		return
	}
	fmt.Fprintln(os.Stderr, "usage: zugzwang version")
	os.Exit(2)
}
