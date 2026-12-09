// Package enginerun runs the Stockfish labeler on AWS Lambda (D63-D66): the
// function's handler, the dispatcher that fans shards out to it from a GitHub
// runner, and the pre-registered rules that choose which losses to label.
// The dispatcher's only AWS dependencies are the Invoker and Store interfaces,
// so tests replace both.
package enginerun

import (
	"crypto/sha256"
	"encoding/binary"
	"math"

	"github.com/ryanphan07/zugzwang/internal/labels"
)

// RankSalt prefixes the rank hash (D65). Changing it draws a different sample,
// so it changes only through a new decision.
const RankSalt = "zz-engine-v1:"

// Rank is the first 8 bytes, big-endian, of SHA-256(RankSalt + game_id + ":"
// + color) (D65): a fixed pseudo-random number per loss.
func Rank(gameID, color string) uint64 {
	h := sha256.Sum256([]byte(RankSalt + gameID + ":" + color))
	return binary.BigEndian.Uint64(h[:8])
}

// Key orders losses for selection: the sample takes the smallest ranks, the
// probe the largest, so the probe's key is the rank's bitwise complement and
// both take the smallest keys.
func Key(gameID, color string, probe bool) uint64 {
	r := Rank(gameID, color)
	if probe {
		return ^r
	}
	return r
}

// Excluded reports D28's exclusions: these losses are never eligible.
func Excluded(termination string) (labels.SkipReason, bool) {
	switch termination {
	case "Rules infraction":
		return labels.SkipRulesInfraction, true
	case "Unterminated":
		return labels.SkipUnterminated, true
	}
	return "", false
}

// Eligible reports whether a row is a loss the sample may draw (D65): score 0
// and not excluded. Losses with no loser move or moves that do not replay stay
// eligible and are skipped and counted when labelled (D60).
func Eligible(score float64, termination string) bool {
	_, excluded := Excluded(termination)
	return score == 0 && !excluded
}

// Sample size rule (D66).
const (
	// SampleBudgetGBs is the billed GB-seconds one month's sample may plan
	// for: 37.5% of Lambda's 400,000 GB-s monthly free allowance, so the
	// discovery and holdout samples fit in one calendar month with the probe
	// and checks.
	SampleBudgetGBs = 150_000.0
	// SampleMargin covers variance and cold starts.
	SampleMargin = 1.25
	// ProbeSize is the number of losses the probe times (D65).
	ProbeSize = 200
)

// SampleSize is D66's rule: N = floor((150,000 - S) / (1.25 x g)), rounded
// down to a multiple of 100, where g is the probe's mean billed GB-s per
// labelled loss and S the probe's select-phase GB-s. 0 means no sample fits.
func SampleSize(selectGBs, perLossGBs float64) int {
	if perLossGBs <= 0 || selectGBs >= SampleBudgetGBs {
		return 0
	}
	n := math.Floor((SampleBudgetGBs - selectGBs) / (SampleMargin * perLossGBs))
	if n > math.MaxInt32 {
		n = math.MaxInt32
	}
	return int(n) / 100 * 100
}

// ShardSize is D64's rule for losses per label invocation in the sample:
// K = max(1, floor(0.5 x 900 / p99)), where p99 is the probe's p99 seconds per
// labelled loss, so a shard at the probe's p99 uses half the timeout. K is
// capped at MaxShardLosses to bound the response.
func ShardSize(p99Seconds float64) int {
	if p99Seconds <= 0 {
		return 1
	}
	k := math.Floor(0.5 * TimeoutSeconds / p99Seconds)
	return int(max(1, min(k, MaxShardLosses)))
}
