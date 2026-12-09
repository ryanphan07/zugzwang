package enginerun

import (
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/ryanphan07/zugzwang/internal/labels"
)

func TestRankMatchesHandComputedSHA256(t *testing.T) {
	// printf 'zz-engine-v1:abcdEFGH:white' | sha256sum | cut -c1-16
	if got, want := Rank("abcdEFGH", "white"), uint64(0x29f7a3fff6811edb); got != want {
		t.Errorf("Rank = %#x, want %#x", got, want)
	}
	if got, want := Rank("abcdEFGH", "black"), uint64(0xfda439a8126ba19d); got != want {
		t.Errorf("Rank = %#x, want %#x", got, want)
	}
	if Key("abcdEFGH", "white", true) != ^Rank("abcdEFGH", "white") {
		t.Error("the probe key is not the complemented rank")
	}
}

func TestEligible(t *testing.T) {
	tests := []struct {
		score float64
		term  string
		want  bool
	}{
		{0, "Normal", true},
		{0, "Time forfeit", true},
		{0, "Abandoned", true},
		{0, "Rules infraction", false},
		{0, "Unterminated", false},
		{0.5, "Normal", false},
		{1, "Normal", false},
	}
	for _, tt := range tests {
		if got := Eligible(tt.score, tt.term); got != tt.want {
			t.Errorf("Eligible(%v, %q) = %v, want %v", tt.score, tt.term, got, tt.want)
		}
	}
}

func TestSampleSize(t *testing.T) {
	tests := []struct {
		name string
		s, g float64
		want int
	}{
		{"exact multiple", 25_000, 1, 100_000},           // 125,000 / 1.25
		{"floors then rounds down to 100", 0, 7, 17_100}, // 17,142.857...
		{"just under 100", 149_900, 1, 0},                // 80
		{"exactly 100", 149_875, 1, 100},                 // 125 / 1.25
		{"S at the budget", 150_000, 1, 0},
		{"S over the budget", 200_000, 1, 0},
		{"no per-loss cost", 0, 0, 0},
		{"typical", 2_000, 5.2, 22_700}, // 148,000 / 6.5 = 22,769.2
	}
	for _, tt := range tests {
		if got := SampleSize(tt.s, tt.g); got != tt.want {
			t.Errorf("%s: SampleSize(%v, %v) = %d, want %d", tt.name, tt.s, tt.g, got, tt.want)
		}
	}
}

func TestShardSize(t *testing.T) {
	tests := []struct {
		p99  float64
		want int
	}{
		{3, 150},
		{4.5, 100},
		{4.4, 102}, // 102.27
		{450, 1},
		{900, 1}, // 0.5 floors to 0, then max(1, .)
		{0.01, MaxShardLosses},
		{0, 1},
	}
	for _, tt := range tests {
		if got := ShardSize(tt.p99); got != tt.want {
			t.Errorf("ShardSize(%v) = %d, want %d", tt.p99, got, tt.want)
		}
	}
}

const (
	coldReport = "START RequestId: 1f0c Version: $LATEST\nEND RequestId: 1f0c\n" +
		"REPORT RequestId: 1f0c\tDuration: 2503.46 ms\tBilled Duration: 3105 ms\tMemory Size: 1769 MB\tMax Memory Used: 121 MB\tInit Duration: 601.12 ms\t\n"
	warmReport = "START RequestId: 2a1d Version: $LATEST\nEND RequestId: 2a1d\n" +
		"REPORT RequestId: 2a1d\tDuration: 1999.01 ms\tBilled Duration: 2000 ms\tMemory Size: 1769 MB\tMax Memory Used: 98 MB\t\n"
)

func TestParseReport(t *testing.T) {
	b, err := ParseReport(coldReport)
	if err != nil {
		t.Fatal(err)
	}
	if want := (Billing{BilledMs: 3105, MemoryMB: 1769, MaxMemUsedMB: 121, InitMs: 601.12, Cold: true}); b != want {
		t.Errorf("cold = %+v, want %+v", b, want)
	}
	if got, want := b.GBSeconds(), 3.105*1769/1024; math.Abs(got-want) > 1e-12 {
		t.Errorf("GBSeconds = %v, want %v", got, want)
	}
	b, err = ParseReport(warmReport)
	if err != nil {
		t.Fatal(err)
	}
	if want := (Billing{BilledMs: 2000, MemoryMB: 1769, MaxMemUsedMB: 98}); b != want {
		t.Errorf("warm = %+v, want %+v", b, want)
	}
	if _, err := ParseReport("START RequestId: x\nEND RequestId: x\n"); !errors.Is(err, ErrNoReport) {
		t.Errorf("missing REPORT: err = %v, want ErrNoReport", err)
	}
	if _, err := ParseReport("REPORT RequestId: x\tDuration: 1 ms\tMemory Size: 1769 MB\tMax Memory Used: 9 MB\n"); err == nil {
		t.Error("a REPORT line without Billed Duration parsed")
	}
}

// The largest responses the handler can build stay under Lambda's 6 MB limit.
func TestResponseSizeBounds(t *testing.T) {
	keys := make([]uint64, MaxRanks)
	for i := range keys {
		keys[i] = math.MaxUint64
	}
	counts := PartCounts{Rows: 1_000_000, Losses: 1_000_000, Eligible: 1_000_000,
		Excluded: map[labels.SkipReason]int{labels.SkipRulesInfraction: 1_000_000, labels.SkipUnterminated: 1_000_000}}
	assertUnder(t, "ranks", Response{Counts: &counts, Keys: keys})

	long := strings.Repeat("x", 64)
	row := labels.Row{GameID: long, Color: "white", Blunder: true, Humiliation: true, MaxDrop: -1.2345678901234567e+300,
		MateMoves: math.MaxInt32, ExtraPromotion: true, Positions: math.MaxInt32, Engine: "Stockfish 19 (long build name)", Depth: 18}
	outcomes := make([]Outcome, MaxShardLosses)
	for i := range outcomes {
		outcomes[i] = Outcome{Label: &row, Labelled: true, Skip: labels.SkipIllegalMoves, Positions: math.MaxInt32, Seconds: 1.2345678901234567e+300}
	}
	assertUnder(t, "label", Response{Outcomes: outcomes, Engine: row.Engine})

	// Rows: pageLosses stops at the budget whatever the losses' size.
	losses := make([]Loss, 20_000)
	for i := range losses {
		losses[i] = Loss{Key: math.MaxUint64, GameID: long, Color: "white", Termination: "Time forfeit", Plies: 600, MovesSAN: strings.Repeat("Qxh8+ ", 300)}
	}
	page, err := pageLosses(losses, RowsBudgetBytes)
	if err != nil {
		t.Fatal(err)
	}
	if !page.More || len(page.Losses) == 0 {
		t.Fatalf("page of %d losses, more=%v", len(page.Losses), page.More)
	}
	assertUnder(t, "rows", page)

	// Label requests: planShards keeps every shard under its byte budget.
	for _, shard := range planShards(losses, MaxShardLosses) {
		b, _ := json.Marshal(Request{Op: OpLabel, Losses: shard, TimingOnly: true})
		if len(b) > MaxPayloadBytes {
			t.Fatalf("label request of %d bytes", len(b))
		}
	}
}

func assertUnder(t *testing.T, name string, v any) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) > MaxPayloadBytes {
		t.Errorf("%s response is %d bytes, over %d", name, len(b), MaxPayloadBytes)
	}
}

func TestPlanShards(t *testing.T) {
	losses := make([]Loss, 10)
	for i := range losses {
		losses[i] = Loss{GameID: string(rune('a' + i)), Color: "white"}
	}
	shards := planShards(losses, 3)
	sizes := []int{}
	for _, s := range shards {
		sizes = append(sizes, len(s))
	}
	if want := []int{3, 3, 3, 1}; !slices.Equal(sizes, want) {
		t.Errorf("shard sizes %v, want %v", sizes, want)
	}
	if len(planShards(nil, 3)) != 0 {
		t.Error("no losses gave shards")
	}
}
