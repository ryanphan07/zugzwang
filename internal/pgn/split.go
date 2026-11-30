// Package pgn splits a PGN stream into games and parses them. It does no I/O
// beyond the reader it is given and never puts header values in error messages,
// because headers hold usernames.
package pgn

import (
	"bufio"
	"bytes"
	"errors"
	"io"
)

// maxGameBytes bounds memory when the input is not PGN; real games are a few KB.
const maxGameBytes = 1 << 20

// ErrGameTooLarge means no game boundary was found within maxGameBytes.
var ErrGameTooLarge = errors.New("pgn: game larger than 1 MiB; is the input PGN?")

// Splitter cuts a PGN stream into one byte slice per game.
type Splitter struct {
	r       *bufio.Reader
	pending []byte // first line of the next game, read while finishing this one
	err     error  // sticky read error
}

// NewSplitter reads games from r.
func NewSplitter(r io.Reader) *Splitter {
	return &Splitter{r: bufio.NewReaderSize(r, 64<<10)}
}

// Next returns the next game as a new slice the caller owns. A game cut off at
// the end of the stream is returned as it is (Parse rejects it). The error is
// io.EOF after the last game, or the reader's error, in which case the partial
// game is discarded.
func (s *Splitter) Next() ([]byte, error) {
	game := s.pending
	s.pending = nil
	var inComment, sawMoves, headersEnded bool

	for s.err == nil {
		start := len(game)
		var err error
		game, err = s.appendLine(game)
		if err != nil {
			s.err = err
			if err != io.EOF {
				return nil, err
			}
		}
		line := bytes.TrimSpace(bytes.TrimPrefix(game[start:], []byte("\xef\xbb\xbf")))
		switch {
		case len(line) == 0:
			if start == 0 {
				game = game[:0] // skip blank lines between games
			} else if !sawMoves {
				headersEnded = true
			}
		case line[0] == '[' && !inComment:
			// A header after moves, or after the blank that ends a header block,
			// starts the next game.
			if sawMoves || headersEnded {
				s.pending = append([]byte(nil), game[start:]...)
				return game[:start], nil
			}
		default:
			sawMoves = true
			inComment = commentOpen(line, inComment)
		}
	}
	if len(bytes.TrimSpace(game)) > 0 {
		return game, nil
	}
	return nil, s.err
}

// appendLine appends one line, newline included, to buf.
func (s *Splitter) appendLine(buf []byte) ([]byte, error) {
	for {
		chunk, err := s.r.ReadSlice('\n')
		buf = append(buf, chunk...)
		if len(buf) > maxGameBytes {
			return buf, ErrGameTooLarge
		}
		if err != bufio.ErrBufferFull {
			return buf, err
		}
	}
}

// commentOpen reports whether a {comment} is still open after this movetext line.
func commentOpen(line []byte, open bool) bool {
	for _, b := range line {
		switch {
		case open:
			open = b != '}'
		case b == '{':
			open = true
		case b == ';':
			return false // the rest of the line is a comment
		}
	}
	return open
}
