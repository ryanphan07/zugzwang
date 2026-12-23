package web

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"
)

// newServer is the server Serve runs: h behind the page deadline.
func newServer(h http.Handler) *http.Server {
	return &http.Server{
		Handler:           withDeadline(h, pageWait),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      signInWait + revokeWait + 15*time.Second, // sign-in may wait for Lichess
		IdleTimeout:       2 * time.Minute,
	}
}

// Serve answers requests on listen until ctx ends, then gives open requests ten
// seconds to finish.
func Serve(ctx context.Context, listen string, h http.Handler) error {
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	srv := newServer(h)
	slog.Info("listening", "address", listen)
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(ln) }()
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(stop); err != nil {
		srv.Close()
	}
	if err := <-failed; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
