package pgn

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/ryanphan07/zugzwang/internal/testflag"
)

func TestParseMoves(t *testing.T) {
	mv := func(san string, clock int) Move { return Move{SAN: san, ClockS: clock, HasClock: true} }
	tests := []struct {
		name     string
		movetext string
		want     []Move
	}{
		{"clocks", "1. e4 { [%clk 1:02:03] } 1... e5 { [%eval 0.1] [%clk 0:00:09] } 1-0",
			[]Move{mv("e4", 3723), mv("e5", 9)}},
		{"fractional clock", "1. e4 { [%clk 0:00:09.7] } 1-0", []Move{mv("e4", 9)}},
		{"attached number and marks", "1.e4!? 1...e5?? 1-0", []Move{{SAN: "e4"}, {SAN: "e5"}}},
		{"castling, capture, promotion", "1. O-O-O+ exd8=N# 1-0", []Move{{SAN: "O-O-O+"}, {SAN: "exd8=N#"}}},
		{"NAG and nested variation", "1. e4 $14 (1. d4 (1. c4) 1... d5) e5$2 1-0", []Move{{SAN: "e4"}, {SAN: "e5"}}},
		{"comment before any move", "{ [%clk 0:01:00] } 1. e4 1-0", []Move{{SAN: "e4"}}},
		{"result only", " 1-0", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g, err := Parse([]byte("[Result \"1-0\"]\n\n" + tt.movetext + "\n"))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(g.Moves, tt.want) {
				t.Errorf("moves = %+v, want %+v", g.Moves, tt.want)
			}
		})
	}
}

func TestParseHeaders(t *testing.T) {
	raw := "[Event \"a \\\"quoted\\\" name\"]\n[Site \"https://lichess.org/AbC123xy\"]\n[Result \"*\"]\n\n*\n"
	g, err := Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if g.ID != "AbC123xy" || g.Headers["Event"] != `a "quoted" name` {
		t.Errorf("ID = %q, Event = %q", g.ID, g.Headers["Event"])
	}
	if got := Header([]byte(raw), "Site"); got != "https://lichess.org/AbC123xy" {
		t.Errorf("Header(Site) = %q", got)
	}
	if got := Header([]byte(raw), "UTCDate"); got != "" {
		t.Errorf("Header of an absent tag = %q", got)
	}
}

func TestGameID(t *testing.T) {
	tests := map[string]string{
		"https://lichess.org/AbC123xy":      "AbC123xy",
		"https://lichess.org/":              "",
		"https://lichess.org/game/AbC123xy": "AbC123xy",
		"https://lichess.org/game/":         "",
		"https://lichess.org/game/zzfx_a":   "",
		"https://lichess.org/game/@/zzfx_a": "",
		"https://lichess.org/@/zzfx_a":      "",
		"https://lichess.org/zzfx_a":        "",
		"https://lichess.org/abcdefghijklm": "",
		"https://example.com/AbC123xy":      "",
		"zzfx_a":                            "",
	}
	for site, want := range tests {
		if got := gameID(site); got != want {
			t.Errorf("gameID(%q) = %q, want %q", site, got, want)
		}
	}
}

// Errors are logged, so they must never repeat input text (it holds usernames).
func TestParseErrors(t *testing.T) {
	const head = "[Site \"https://lichess.org/aaaaaaaa\"]\n[White \"zzfx_a\"]\n[Result \"1-0\"]\n"
	tests := []struct {
		name      string
		input     string
		truncated bool
		id        string
	}{
		{"empty", "", false, ""},
		{"not PGN", "zzfx_a\n", false, ""},
		{"header cut off", head + "[Black \"zzfx_b", true, "aaaaaaaa"},
		{"malformed header", head + "[Black zzfx_b]\n\n1-0\n", false, "aaaaaaaa"},
		{"no movetext", head, true, "aaaaaaaa"},
		{"no result", head + "\n1. e4 e5\n", true, "aaaaaaaa"},
		{"open comment", head + "\n1. e4 { zzfx_a", true, "aaaaaaaa"},
		{"open variation", head + "\n1. e4 ( 1. d4 1-0", true, "aaaaaaaa"},
		{"stray close paren", head + "\n1. e4 ) 1-0", false, "aaaaaaaa"},
		{"stray close brace", head + "\n1. e4 } 1-0", false, "aaaaaaaa"},
		{"bad move", head + "\n1. zzfx_a 1-0", false, "aaaaaaaa"},
		{"bad clock", head + "\n1. e4 { [%clk zzfx_a] } 1-0", false, "aaaaaaaa"},
		{"clock too short", head + "\n1. e4 { [%clk 1:00] } 1-0", false, "aaaaaaaa"},
		{"result mismatch", head + "\n1. e4 0-1", false, "aaaaaaaa"},
		{"moves after result", head + "\n1. e4 1-0 e5", false, "aaaaaaaa"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g, err := Parse([]byte(tt.input))
			if err == nil {
				t.Fatal("no error")
			}
			if errors.Is(err, ErrTruncated) != tt.truncated {
				t.Errorf("error = %v, truncated want %v", err, tt.truncated)
			}
			if g == nil || g.ID != tt.id {
				t.Errorf("game ID = %v, want %q", g, tt.id)
			}
			if strings.Contains(err.Error(), "zzfx") {
				t.Errorf("error quotes the input")
			}
		})
	}
}

func FuzzParse(f *testing.F) {
	for _, path := range testflag.Fixtures(f) {
		data, err := os.ReadFile(path)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		g, err := Parse(data)
		if g == nil {
			t.Fatal("nil game")
		}
		for _, m := range g.Moves {
			if err == nil && !isSAN(m.SAN) {
				t.Fatalf("accepted move %q", m.SAN)
			}
		}
	})
}
