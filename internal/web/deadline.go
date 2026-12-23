package web

import (
	"context"
	"net/http"
	"time"

	"github.com/ryanphan07/zugzwang/internal/auth"
)

// pageWait is how long a page may take. A normal one answers in milliseconds,
// so this only ends requests that are already broken, such as those waiting on
// a stalled database.
const pageWait = 5 * time.Second

// withDeadline gives each request's context a deadline of wait, so a store call
// that stalls returns an error and the handler shows the site's error page.
//
// The sign-in callback is left out: it waits for Lichess, whose one request slot
// an import may hold, and sets its own longer limit (signInWait).
func withDeadline(next http.Handler, wait time.Duration) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != auth.CallbackPath {
			ctx, cancel := context.WithTimeout(r.Context(), wait)
			defer cancel()
			r = r.WithContext(ctx)
		}
		next.ServeHTTP(w, r)
	})
}
