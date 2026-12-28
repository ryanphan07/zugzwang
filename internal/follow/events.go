package follow

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"regexp"
	"time"
)

// gameID is the form of a Lichess game ID. It comes from the network and goes
// into a URL and into logs, so nothing else is accepted.
var gameID = regexp.MustCompile(`^[A-Za-z0-9]{8}$`)

// finished is a game the event stream says has ended.
type finished struct {
	id      string
	arrived time.Time // when the event was read; Lichess's event has no end time
}

// finishedGame returns the ID of the game a line of the event stream says has
// ended and is worth fetching. A game still in progress (gameStart, D10), an
// aborted one, a casual one and every other event give false.
func finishedGame(line []byte) (string, bool) {
	var event struct {
		Type string `json:"type"`
		Game struct {
			GameID string `json:"gameId"`
			Rated  *bool  `json:"rated"`
			Status struct {
				Name string `json:"name"`
			} `json:"status"`
		} `json:"game"`
	}
	if json.Unmarshal(line, &event) != nil || event.Type != "gameFinish" || !gameID.MatchString(event.Game.GameID) {
		return "", false
	}
	if s := event.Game.Status.Name; s == "aborted" || s == "noStart" {
		return "", false
	}
	if r := event.Game.Rated; r != nil && !*r {
		return "", false
	}
	return event.Game.GameID, true
}

// readEvents sends each finished game, with the time its event arrived, to out
// until the stream ends.
// Lichess sends an empty line every few seconds, so a silence of idle means the
// connection is dead: cancel, which must end the request body, is then called.
// Time spent waiting for out to have room does not count as silence.
func readEvents(ctx context.Context, cancel context.CancelFunc, body io.Reader, idle time.Duration, out chan<- finished) error {
	silence := time.AfterFunc(idle, cancel)
	defer silence.Stop()
	lines := bufio.NewScanner(body)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		silence.Stop()
		if id, ok := finishedGame(lines.Bytes()); ok {
			select {
			case out <- finished{id, time.Now()}:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		silence.Reset(idle)
	}
	if err := lines.Err(); err != nil {
		return err
	}
	return io.EOF
}
