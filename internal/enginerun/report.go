package enginerun

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Billing is what Lambda's REPORT log line says about one invocation. The
// dispatcher invokes with LogType=Tail, which returns the last 4 KB of the
// invocation's log; the REPORT line is its last line.
type Billing struct {
	BilledMs     int64   `json:"billed_ms"`
	MemoryMB     int     `json:"memory_mb"`
	MaxMemUsedMB int     `json:"max_memory_used_mb"`
	InitMs       float64 `json:"init_ms,omitempty"` // only on a cold start
	Cold         bool    `json:"cold"`
}

// GBSeconds is the billed GB-seconds: billed ms / 1000 x memory MB / 1024.
func (b Billing) GBSeconds() float64 {
	return float64(b.BilledMs) / 1000 * float64(b.MemoryMB) / 1024
}

// Seconds is the billed duration in seconds.
func (b Billing) Seconds() float64 { return float64(b.BilledMs) / 1000 }

var (
	reBilled  = regexp.MustCompile(`\bBilled Duration: (\d+) ms`)
	reMemory  = regexp.MustCompile(`\bMemory Size: (\d+) MB`)
	reMaxUsed = regexp.MustCompile(`\bMax Memory Used: (\d+) MB`)
	reInit    = regexp.MustCompile(`\bInit Duration: ([0-9.]+) ms`)
)

// ErrNoReport means the log tail had no REPORT line, so the invocation's cost
// is unknown; the dispatcher stops rather than guess.
var ErrNoReport = errors.New("no REPORT line in the invocation's log tail")

// ParseReport reads the last REPORT line of a decoded log tail (text log
// format). Billed Duration, Memory Size and Max Memory Used are required;
// Init Duration marks a cold start.
func ParseReport(tail string) (Billing, error) {
	var line string
	for l := range strings.SplitSeq(tail, "\n") {
		if strings.HasPrefix(l, "REPORT RequestId:") {
			line = l
		}
	}
	if line == "" {
		return Billing{}, ErrNoReport
	}
	var b Billing
	var err error
	if b.BilledMs, err = intField(reBilled, line, "Billed Duration"); err != nil {
		return Billing{}, err
	}
	mem, err := intField(reMemory, line, "Memory Size")
	if err != nil {
		return Billing{}, err
	}
	used, err := intField(reMaxUsed, line, "Max Memory Used")
	if err != nil {
		return Billing{}, err
	}
	b.MemoryMB, b.MaxMemUsedMB = int(mem), int(used)
	if m := reInit.FindStringSubmatch(line); m != nil {
		if b.InitMs, err = strconv.ParseFloat(m[1], 64); err != nil {
			return Billing{}, fmt.Errorf("REPORT Init Duration: %w", err)
		}
		b.Cold = true
	}
	return b, nil
}

func intField(re *regexp.Regexp, line, name string) (int64, error) {
	m := re.FindStringSubmatch(line)
	if m == nil {
		return 0, fmt.Errorf("REPORT line has no %s", name)
	}
	v, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("REPORT %s: %w", name, err)
	}
	return v, nil
}
