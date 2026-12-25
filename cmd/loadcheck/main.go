// Command loadcheck judges the combined load test's runs (loadtest/both).
//
//	loadcheck held RUN_DIR     prints held or missed
//	loadcheck median OUT_DIR   the same for the median of the target runs
//	loadcheck summary OUT_DIR  prints the result tables as Markdown
package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/ryanphan07/zugzwang/internal/loadcheck"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "loadcheck:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) != 2 {
		return errors.New("usage: loadcheck held RUN_DIR | median OUT_DIR | summary OUT_DIR")
	}
	if args[0] == "held" {
		r, err := loadcheck.Read(args[1])
		if err != nil {
			return err
		}
		return say(r.Numbers())
	}
	target, steps, err := loadcheck.ReadAll(args[1])
	if err != nil {
		return err
	}
	switch args[0] {
	case "median":
		if len(target) == 0 {
			return errors.New("no target runs")
		}
		return say(loadcheck.Median(target))
	case "summary":
		return loadcheck.Summary(os.Stdout, target, steps)
	}
	return fmt.Errorf("unknown command %q", args[0])
}

func say(n loadcheck.Numbers) error {
	word := "missed"
	if n.Held() {
		word = "held"
	}
	_, err := fmt.Println(word)
	return err
}
