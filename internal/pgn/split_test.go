package pgn

import (
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	_ "github.com/ryanphan07/zugzwang/internal/testflag" // defines -update
)

const (
	gameA = "[Event \"Rated\"]\n[Site \"https://lichess.org/aaaaaaaa\"]\n[Result \"1-0\"]\n\n1. e4 { [%clk 0:01:00] } 1-0\n\n"
	gameB = "[Event \"Rated\"]\n[Site \"https://lichess.org/bbbbbbbb\"]\n[Result \"0-1\"]\n\n1. d4 { [%clk 0:01:00] } 0-1\n"
)

func splitAll(t *testing.T, r io.Reader) ([]string, error) {
	t.Helper()
	s := NewSplitter(r)
	var games []string
	for {
		raw, err := s.Next()
		if errors.Is(err, io.EOF) {
			return games, nil
		}
		if err != nil {
			return games, err
		}
		games = append(games, string(raw))
	}
}

func TestSplit(t *testing.T) {
	crlf := strings.ReplaceAll(gameA+gameB, "\n", "\r\n")
	longLine := "[Result \"1-0\"]\n\n" + strings.Repeat("1. e4 ", 30_000) + "1-0\n"
	tests := []struct {
		name  string
		input string
		ids   []string
	}{
		{"empty", "", nil},
		{"only blank lines", "\n\n\n", nil},
		{"two games", gameA + gameB, []string{"aaaaaaaa", "bbbbbbbb"}},
		{"extra blank lines", "\n\n" + gameA + "\n\n\n" + gameB + "\n\n", []string{"aaaaaaaa", "bbbbbbbb"}},
		{"no blank line between games", strings.TrimRight(gameA, "\n") + "\n" + gameB, []string{"aaaaaaaa", "bbbbbbbb"}},
		{"CRLF", crlf, []string{"aaaaaaaa", "bbbbbbbb"}},
		{"byte order mark", "\xef\xbb\xbf" + gameA + gameB, []string{"aaaaaaaa", "bbbbbbbb"}},
		{"headers without movetext", "[Site \"https://lichess.org/cccccccc\"]\n\n" + gameB, []string{"cccccccc", "bbbbbbbb"}},
		{"bracket inside a comment", "[Site \"https://lichess.org/dddddddd\"]\n\n1. e4 {\n[%clk 0:01:00] } 1-0\n\n" + gameB, []string{"dddddddd", "bbbbbbbb"}},
		{"brace after ; is not a comment", "[Site \"https://lichess.org/eeeeeeee\"]\n\n1. e4 ; {\n1-0\n\n" + gameB, []string{"eeeeeeee", "bbbbbbbb"}},
		{"line longer than the read buffer", longLine, []string{""}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			games, err := splitAll(t, iotest.HalfReader(strings.NewReader(tt.input)))
			if err != nil {
				t.Fatal(err)
			}
			if len(games) != len(tt.ids) {
				t.Fatalf("got %d games, want %d: %q", len(games), len(tt.ids), games)
			}
			for i, game := range games {
				g, _ := Parse([]byte(game))
				if g.ID != tt.ids[i] {
					t.Errorf("game %d has ID %q, want %q", i, g.ID, tt.ids[i])
				}
			}
		})
	}
}

// A stream cut anywhere in the second game still yields the first one whole, and
// the cut game fails to parse instead of producing a shortened result.
func TestSplitCutOffAtEnd(t *testing.T) {
	full := gameA + gameB
	complete := len(gameA) + len(strings.TrimRight(gameB, "\n"))
	for cut := len(gameA) + 1; cut < complete; cut++ {
		games, err := splitAll(t, strings.NewReader(full[:cut]))
		if err != nil {
			t.Fatalf("cut at %d: %v", cut, err)
		}
		if len(games) != 2 || games[0] != gameA {
			t.Fatalf("cut at %d: games = %q", cut, games)
		}
		if _, err := Parse([]byte(games[1])); err == nil {
			t.Errorf("cut at %d: the truncated game parsed: %q", cut, games[1])
		}
	}
}

func TestSplitReadError(t *testing.T) {
	broken := errors.New("connection reset")
	r := io.MultiReader(strings.NewReader(gameA+gameB[:20]), iotest.ErrReader(broken))
	games, err := splitAll(t, r)
	if !errors.Is(err, broken) {
		t.Fatalf("error = %v, want the reader's", err)
	}
	if len(games) != 1 {
		t.Errorf("got %d games, want only the complete one", len(games))
	}
}

func TestSplitTooLarge(t *testing.T) {
	_, err := splitAll(t, strings.NewReader(strings.Repeat("x", maxGameBytes+1)))
	if !errors.Is(err, ErrGameTooLarge) {
		t.Errorf("error = %v, want ErrGameTooLarge", err)
	}
}
