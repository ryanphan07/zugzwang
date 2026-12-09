package enginerun

import (
	"cmp"
	"regexp"

	"github.com/ryanphan07/zugzwang/internal/labels"
)

// Function settings fixed by D63. Terraform sets the same values; the
// dispatcher uses them for the breaker's worst case and the shard rule.
const (
	FunctionName   = "zz-engine"
	MemoryMB       = 1769 // one full vCPU
	TimeoutSeconds = 900
)

// Size limits. Lambda caps a synchronous request and response at 6 MB each;
// every message stays well under that.
const (
	MaxPayloadBytes  = 6_000_000 // the limit the bounds are checked against
	MaxRanks         = 250_000   // keys in one ranks response: 21 bytes each at most
	RowsBudgetBytes  = 4_000_000 // losses in one rows response, then More
	ShardBudgetBytes = 4_000_000 // losses in one label request
	MaxShardLosses   = 5_000     // losses in one label request
)

// MaxInvocationGBs is the most one invocation can bill: the timeout at the
// function's memory. The breaker reserves it for every invocation in flight.
const MaxInvocationGBs = TimeoutSeconds * MemoryMB / 1024.0

// Op names what one invocation does.
type Op string

const (
	OpRanks Op = "ranks" // select pass 1: the smallest keys of one part's eligible losses
	OpRows  Op = "rows"  // select pass 2: the eligible losses of one part with key <= Max
	OpLabel Op = "label" // label the losses in the payload
)

// Request is the function's event.
type Request struct {
	Op Op `json:"op"`
	// Part is a parsed part relative to s3://<bucket>/parquet/, for example
	// month=2026-10/part-00000.parquet (ranks, rows).
	Part  string  `json:"part,omitempty"`
	Probe bool    `json:"probe,omitempty"` // keys are complemented ranks (Key)
	Limit int     `json:"limit,omitempty"` // ranks: how many of the smallest keys
	Max   uint64  `json:"max,omitempty"`   // rows: keys <= Max
	After *Cursor `json:"after,omitempty"` // rows: only losses ordered after this one
	// Losses to label (label). TimingOnly drops the labels from the response:
	// the probe measures time and never sees blunder or humiliation results.
	Losses     []Loss `json:"losses,omitempty"`
	TimingOnly bool   `json:"timing_only,omitempty"`
}

// Cursor is a position in (key, game_id, color) order.
type Cursor struct {
	Key    uint64 `json:"key"`
	GameID string `json:"game_id"`
	Color  string `json:"color"`
}

// Loss is the part of a parser row the labeler reads, plus its selection key.
type Loss struct {
	Key         uint64 `json:"key"`
	GameID      string `json:"game_id"`
	Color       string `json:"color"`
	Termination string `json:"termination"`
	Plies       int32  `json:"plies"`
	MovesSAN    string `json:"moves_san"`
}

func (l Loss) cursor() Cursor { return Cursor{l.Key, l.GameID, l.Color} }

// compareCursor orders by key, then game_id, then color: a total order even
// if two ranks collide.
func compareCursor(a, b Cursor) int {
	return cmp.Or(cmp.Compare(a.Key, b.Key), cmp.Compare(a.GameID, b.GameID), cmp.Compare(a.Color, b.Color))
}

// PartCounts are one part's row counts (ranks).
type PartCounts struct {
	Rows     int                       `json:"rows"`
	Losses   int                       `json:"losses"`
	Eligible int                       `json:"eligible"`
	Excluded map[labels.SkipReason]int `json:"excluded"`
}

// Response is the function's result for any op.
type Response struct {
	Counts *PartCounts `json:"counts,omitempty"` // ranks
	Keys   []uint64    `json:"keys,omitempty"`   // ranks: ascending, at most Limit
	Losses []Loss      `json:"losses,omitempty"` // rows: in cursor order
	More   bool        `json:"more,omitempty"`   // rows: ask again after the last loss
	// label: one outcome per loss, in payload order, and the engine's name.
	Outcomes []Outcome `json:"outcomes,omitempty"`
	Engine   string    `json:"engine,omitempty"`
}

// Outcome is one loss's result. Label is nil when the loss was skipped, and in
// a timing-only request.
type Outcome struct {
	Label     *labels.Row       `json:"label,omitempty"`
	Labelled  bool              `json:"labelled"`
	Skip      labels.SkipReason `json:"skip,omitempty"`
	Positions int               `json:"positions"`
	Seconds   float64           `json:"seconds"` // engine time inside the function
}

var partName = regexp.MustCompile(`^month=\d{4}-\d{2}/part-\d{5}\.parquet$`)
