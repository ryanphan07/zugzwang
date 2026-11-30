package pgn

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
)

// Game is one parsed game. Header values include usernames: never log them.
type Game struct {
	ID      string // suffix of a lichess.org Site header; empty if absent or odd
	Headers map[string]string
	Moves   []Move
}

// Move is one half-move.
type Move struct {
	SAN      string // without move numbers or annotation marks
	ClockS   int    // the mover's clock after the move, from [%clk]
	HasClock bool
}

// ErrTruncated means the game stops before its result token.
var ErrTruncated = errors.New("pgn: game is truncated")

const sitePrefix = "https://lichess.org/"

// Parse reads one game as returned by Splitter. The returned Game is never nil,
// so a caller can report the ID of a game that failed to parse. Moves are not
// checked for legality.
func Parse(raw []byte) (*Game, error) {
	g := &Game{Headers: make(map[string]string, 20)}
	rest := bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))

	for n := 1; ; n++ {
		rest = bytes.TrimLeft(rest, " \t\r\n")
		if len(rest) == 0 || rest[0] != '[' {
			break
		}
		line, after, _ := bytes.Cut(rest, []byte("\n"))
		tag, value, ok := parseHeader(bytes.TrimSpace(line))
		if !ok {
			if len(after) == 0 {
				return g, ErrTruncated
			}
			return g, fmt.Errorf("pgn: malformed header line %d", n)
		}
		g.Headers[tag] = value
		if tag == "Site" {
			g.ID = gameID(value)
		}
		rest = after
	}
	if len(g.Headers) == 0 {
		return g, errors.New("pgn: no headers")
	}
	return g, g.parseMoves(rest)
}

// Header returns one tag's value from a raw game without parsing the rest.
func Header(raw []byte, tag string) string {
	_, after, ok := bytes.Cut(raw, []byte("["+tag+` "`))
	if !ok {
		return ""
	}
	value, _, ok := bytes.Cut(after, []byte(`"]`))
	if !ok {
		return ""
	}
	return string(value)
}

// parseHeader reads a [Tag "value"] line.
func parseHeader(line []byte) (tag, value string, ok bool) {
	if len(line) < 2 || line[0] != '[' || line[len(line)-1] != ']' {
		return "", "", false
	}
	name, quoted, found := strings.Cut(string(line[1:len(line)-1]), " ")
	quoted = strings.TrimSpace(quoted)
	if !found || name == "" || len(quoted) < 2 || quoted[0] != '"' || quoted[len(quoted)-1] != '"' {
		return "", "", false
	}
	value = quoted[1 : len(quoted)-1]
	if strings.Contains(value, `\`) {
		value = strings.NewReplacer(`\\`, `\`, `\"`, `"`).Replace(value)
	}
	return name, value, true
}

// gameID reads the ID from .../<id> or .../game/<id> (the form in current monthly
// files). It accepts only a short alphanumeric ID, so a log line that quotes it
// cannot carry other header text.
func gameID(site string) string {
	id, ok := strings.CutPrefix(site, sitePrefix)
	id = strings.TrimPrefix(id, "game/")
	if !ok || id == "" || len(id) > 12 {
		return ""
	}
	for _, c := range []byte(id) {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return ""
		}
	}
	return id
}

// parseMoves reads the movetext: moves, {comments}, ; comments, (variations),
// $ NAGs and the closing result token.
func (g *Game) parseMoves(text []byte) error {
	var depth int // inside this many variations
	var done bool // the result token has been read

	for i := 0; i < len(text); {
		switch c := text[i]; c {
		case ' ', '\t', '\r', '\n':
			i++
		case '{':
			end := bytes.IndexByte(text[i:], '}')
			if end < 0 {
				return ErrTruncated
			}
			if depth == 0 && len(g.Moves) > 0 {
				if err := g.Moves[len(g.Moves)-1].readClock(text[i+1 : i+end]); err != nil {
					return err
				}
			}
			i += end + 1
		case ';':
			end := bytes.IndexByte(text[i:], '\n')
			if end < 0 {
				end = len(text) - i
			}
			i += end
		case '(':
			depth++
			i++
		case ')':
			if depth == 0 {
				return errors.New("pgn: unmatched ) in movetext")
			}
			depth--
			i++
		case '}':
			return errors.New("pgn: unmatched } in movetext")
		default:
			end := i + 1
			for end < len(text) && !strings.ContainsRune(" \t\r\n{}();$", rune(text[end])) {
				end++
			}
			token := string(text[i:end])
			i = end
			if c == '$' || depth > 0 {
				continue
			}
			if done {
				return errors.New("pgn: text after the result")
			}
			if isResult(token) {
				done = true
				if token != g.Headers["Result"] {
					return errors.New("pgn: movetext result differs from the Result header")
				}
				continue
			}
			san := strings.TrimRight(trimMoveNumber(token), "!?")
			if san == "" {
				continue
			}
			if !isSAN(san) {
				return fmt.Errorf("pgn: unreadable move after ply %d", len(g.Moves))
			}
			g.Moves = append(g.Moves, Move{SAN: san})
		}
	}
	if !done || depth > 0 {
		return ErrTruncated
	}
	return nil
}

func isResult(s string) bool {
	return s == "1-0" || s == "0-1" || s == "1/2-1/2" || s == "*"
}

// trimMoveNumber drops a leading "12." or "12...", with or without a move attached.
func trimMoveNumber(s string) string {
	rest := strings.TrimLeft(s, "0123456789")
	if rest == "" || rest[0] == '.' {
		return strings.TrimLeft(rest, ".")
	}
	return s
}

// isSAN is a shape check, enough to keep stray text out of the moves.
func isSAN(s string) bool {
	if len(s) < 2 || len(s) > 8 || !strings.ContainsRune("abcdefghKQRBNO", rune(s[0])) {
		return false
	}
	for _, c := range s {
		if !strings.ContainsRune("abcdefgh12345678KQRBNOx=+#-", c) {
			return false
		}
	}
	return true
}

// readClock takes the time from a "[%clk h:mm:ss]" command, if the comment has one.
func (m *Move) readClock(comment []byte) error {
	_, after, ok := bytes.Cut(comment, []byte("[%clk "))
	if !ok {
		return nil
	}
	value, _, closed := bytes.Cut(after, []byte("]"))
	// Fractions of a second are dropped.
	whole, _, _ := bytes.Cut(bytes.TrimSpace(value), []byte("."))
	parts := bytes.Split(whole, []byte(":"))
	if !closed || len(parts) != 3 {
		return errors.New("pgn: malformed %clk")
	}
	seconds := 0
	for _, p := range parts {
		n := 0
		if len(p) == 0 || len(p) > 4 {
			return errors.New("pgn: malformed %clk")
		}
		for _, d := range p {
			if d < '0' || d > '9' {
				return errors.New("pgn: malformed %clk")
			}
			n = n*10 + int(d-'0')
		}
		seconds = seconds*60 + n
	}
	m.ClockS, m.HasClock = seconds, true
	return nil
}
