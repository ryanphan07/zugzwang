package features

import (
	"strings"
	"testing"

	"github.com/ryanphan07/zugzwang/internal/pgn"
	_ "github.com/ryanphan07/zugzwang/internal/testflag" // defines -update
)

// testGame returns a game that yields two rows; edit it to make the case.
func testGame() *pgn.Game {
	return &pgn.Game{
		ID: "abcd1234",
		Headers: map[string]string{
			"White": "zzfx_a", "Black": "zzfx_b", "Result": "1-0",
			"UTCDate": "2026.10.01", "UTCTime": "23:59:59", "WhiteElo": "1500", "BlackElo": "1600",
			"TimeControl": "60+0", "Termination": "Normal", "ECO": "C20", "Opening": "King's Pawn Game",
		},
		Moves: []pgn.Move{{SAN: "e4", ClockS: 60, HasClock: true}, {SAN: "e5", ClockS: 60, HasClock: true}},
	}
}

func TestDrop(t *testing.T) {
	tests := []struct {
		name string
		edit func(*pgn.Game)
		want DropReason
	}{
		{"kept", func(*pgn.Game) {}, ""},
		{"standard variant tag kept", func(g *pgn.Game) { g.Headers["Variant"] = "Standard" }, ""},
		{"variant", func(g *pgn.Game) { g.Headers["Variant"] = "Atomic" }, DropVariant},
		{"set-up position", func(g *pgn.Game) { g.Headers["FEN"] = "8/8/8/8/8/8/8/8 w - - 0 1" }, DropVariant},
		{"white bot", func(g *pgn.Game) { g.Headers["WhiteTitle"] = "BOT" }, DropBot},
		{"black bot", func(g *pgn.Game) { g.Headers["BlackTitle"] = "BOT" }, DropBot},
		{"titled human kept", func(g *pgn.Game) { g.Headers["WhiteTitle"] = "GM" }, ""},
		{"unfinished", func(g *pgn.Game) { g.Headers["Result"] = "*" }, DropNoResult},
		{"result missing", func(g *pgn.Game) { delete(g.Headers, "Result") }, DropNoResult},
		{"no moves", func(g *pgn.Game) { g.Moves = nil }, DropNoClock},
		{"one move without clock", func(g *pgn.Game) { g.Moves[1].HasClock = false }, DropNoClock},
		{"variant wins over bot", func(g *pgn.Game) {
			g.Headers["Variant"], g.Headers["WhiteTitle"], g.Moves = "Atomic", "BOT", nil
		}, DropVariant},
		{"bot wins over no clock", func(g *pgn.Game) { g.Headers["WhiteTitle"], g.Moves = "BOT", nil }, DropBot},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := testGame()
			tt.edit(g)
			rows, reason, err := Rows(g, "salt")
			if err != nil {
				t.Fatal(err)
			}
			wantRows := 2
			if tt.want != "" {
				wantRows = 0
			}
			if reason != tt.want || len(rows) != wantRows {
				t.Errorf("reason = %q with %d rows, want %q with %d", reason, len(rows), tt.want, wantRows)
			}
		})
	}
}

func TestBadHeaders(t *testing.T) {
	for _, tag := range []string{"White", "Black", "UTCDate", "UTCTime", "WhiteElo", "BlackElo", "TimeControl", "WhiteRatingDiff"} {
		t.Run(tag, func(t *testing.T) {
			g := testGame()
			g.Headers[tag] = "?"
			_, _, err := Rows(g, "salt")
			if err == nil || !strings.Contains(err.Error(), "header") {
				t.Fatalf("error = %v, want a header error", err)
			}
			if strings.Contains(err.Error(), "zzfx") {
				t.Error("error quotes a username")
			}
		})
	}
	g := testGame()
	g.ID = ""
	if _, _, err := Rows(g, "salt"); err == nil {
		t.Error("a game without an ID produced rows")
	}
}

func TestSpeed(t *testing.T) {
	tests := []struct {
		base, inc int32
		want      string
	}{
		{15, 0, "bullet"}, {60, 0, "bullet"}, {179, 0, "bullet"}, {120, 1, "bullet"},
		{180, 0, "blitz"}, {300, 3, "blitz"}, {479, 0, "blitz"},
		{480, 0, "rapid"}, {600, 5, "rapid"}, {1499, 0, "rapid"},
		{1500, 0, "classical"}, {900, 15, "classical"},
	}
	for _, tt := range tests {
		if got := speed(tt.base, tt.inc); got != tt.want {
			t.Errorf("speed(%d, %d) = %q, want %q", tt.base, tt.inc, got, tt.want)
		}
	}
}

func TestClocks(t *testing.T) {
	tests := []struct {
		name         string
		white        []int // white's readings; black's are interleaved zeros
		start, end   int32
		fraction     float64
		hasFraction  bool
		movesUnder10 int32
	}{
		{"exactly 10% is not under", []int{100, 10}, 100, 10, 0.1, true, 0},
		{"under 10%, then increments", []int{100, 9, 3, 40}, 100, 40, 0.03, true, 2},
		{"berserk start is the first reading", []int{30, 15}, 30, 15, 0.5, true, 0},
		{"increment above the start", []int{60, 90}, 60, 90, 1, true, 0},
		{"zero start has no fraction", []int{0, 1}, 0, 1, 0, false, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var moves []pgn.Move
			for _, c := range tt.white {
				moves = append(moves, pgn.Move{ClockS: c, HasClock: true}, pgn.Move{HasClock: true})
			}
			var r Row
			r.setClocks(moves, 0)
			if *r.ClockStartS != tt.start || *r.ClockEndS != tt.end || r.MovesUnder10Pct != tt.movesUnder10 {
				t.Errorf("start, end, under = %d, %d, %d", *r.ClockStartS, *r.ClockEndS, r.MovesUnder10Pct)
			}
			if (r.MinClockFraction != nil) != tt.hasFraction || (tt.hasFraction && *r.MinClockFraction != tt.fraction) {
				t.Errorf("min fraction = %v, want %v (present %v)", r.MinClockFraction, tt.fraction, tt.hasFraction)
			}
		})
	}
}

func TestPlayerKey(t *testing.T) {
	// sha256("salt" + "zzfx_alder"), computed with coreutils sha256sum.
	const want = "73e53afc0ca444052dbaf3845d6ffb8ea8d3c58f557d1966010fe00579ac4876"
	if got := PlayerKey("salt", "ZzFx_Alder"); got != want {
		t.Errorf("PlayerKey = %s, want %s", got, want)
	}
	if PlayerKey("salt", "ZZFX_ALDER") != want {
		t.Error("key depends on the username's case")
	}
	if PlayerKey("other", "zzfx_alder") == want {
		t.Error("key ignores the salt")
	}
}
