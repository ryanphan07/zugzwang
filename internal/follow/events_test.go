package follow

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestReadEvents(t *testing.T) {
	tests := []struct {
		name, line, want string
	}{
		{"finished", `{"type":"gameFinish","game":{"gameId":"iCy8DD3K","rated":true,"status":{"name":"resign"}}}`, "iCy8DD3K"},
		{"no rated field", `{"type":"gameFinish","game":{"gameId":"iCy8DD3K"}}`, "iCy8DD3K"},
		{"in progress", `{"type":"gameStart","game":{"gameId":"iCy8DD3K","rated":true}}`, ""},
		{"casual", `{"type":"gameFinish","game":{"gameId":"iCy8DD3K","rated":false}}`, ""},
		{"aborted", `{"type":"gameFinish","game":{"gameId":"iCy8DD3K","status":{"name":"aborted"}}}`, ""},
		{"never started", `{"type":"gameFinish","game":{"gameId":"iCy8DD3K","status":{"name":"noStart"}}}`, ""},
		{"challenge", `{"type":"challenge","challenge":{"id":"iCy8DD3K"}}`, ""},
		{"an ID that is not one", `{"type":"gameFinish","game":{"gameId":"../../api"}}`, ""},
		{"not JSON", `<html>`, ""},
		{"keep-alive", ``, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := make(chan finished, 1)
			before := time.Now()
			err := readEvents(context.Background(), func() {}, strings.NewReader(tt.line+"\n"), time.Minute, out)
			if !errors.Is(err, io.EOF) {
				t.Fatalf("err = %v", err)
			}
			close(out)
			var got, want []string
			for g := range out {
				if g.arrived.Before(before) || g.arrived.After(time.Now()) {
					t.Errorf("arrived = %v, not while the stream was read", g.arrived)
				}
				got = append(got, g.id)
			}
			if tt.want != "" {
				want = []string{tt.want}
			}
			if !slices.Equal(got, want) {
				t.Errorf("games = %v, want %v", got, want)
			}
		})
	}
}

// A reader with nobody taking its games ends when it is cancelled.
func TestReadEventsStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	line := `{"type":"gameFinish","game":{"gameId":"iCy8DD3K"}}` + "\n"
	if err := readEvents(ctx, cancel, strings.NewReader(line), time.Minute, make(chan finished)); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}
