package web

import (
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// The sign-in limit. /auth/login itself never calls Lichess, but the callback
// does, with whatever code the request carries, and one login cookie can be
// replayed there. Without a limit one visitor could keep the only request slot
// (D2) busy and nobody else could sign in.
const (
	signInWindow   = 10 * time.Minute
	signInMax      = 20     // requests per visitor and window; one sign-in is two
	signInVisitors = 10_000 // remembered per window, so a flood cannot fill the memory
)

// limiter counts requests per visitor in fixed windows. It lives in memory: a
// restart forgets it, which is fine for a limit of minutes.
type limiter struct {
	mu    sync.Mutex
	start time.Time
	seen  map[netip.Prefix]int
}

func (l *limiter) allow(visitor netip.Prefix, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.seen == nil || now.Sub(l.start) >= signInWindow {
		l.start, l.seen = now, map[netip.Prefix]int{}
	}
	n, known := l.seen[visitor]
	if n >= signInMax || !known && len(l.seen) >= signInVisitors {
		return false
	}
	l.seen[visitor] = n + 1
	return true
}

// limited puts next behind the sign-in limit.
func (s *site) limited(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.signIns.allow(s.visitor(r), s.Now()) {
			s.message(w, http.StatusTooManyRequests, "Too many sign-ins", "Too many sign-in attempts came from your network. Please try again in ten minutes.")
			return
		}
		next(w, r)
	}
}

// visitor is the network a request came from: one IPv4 address, or the /64 that
// a single IPv6 customer gets. CloudFront's header counts only when the site is
// behind CloudFront, because anyone can send it otherwise. Requests with no
// readable address share one count.
func (s *site) visitor(r *http.Request) netip.Prefix {
	from := r.RemoteAddr
	if s.BehindCloudFront {
		from = r.Header.Get("CloudFront-Viewer-Address")
	}
	// Both are address:port. Cut at the last colon: AWS does not say whether an
	// IPv6 address comes in brackets.
	ip, err := netip.ParseAddr(strings.Trim(from[:max(0, strings.LastIndexByte(from, ':'))], "[]"))
	if err != nil {
		return netip.Prefix{}
	}
	ip = ip.Unmap().WithZone("")
	bits := 64
	if ip.Is4() {
		bits = 32
	}
	return netip.PrefixFrom(ip, bits).Masked()
}
