package follow

import (
	"maps"
	"slices"
	"time"
)

// A place is one of the Max open streams. When all are taken and someone waits,
// a holder who has been idle gives theirs up and joins the end of the line. No
// game is lost: the next connection exports everything since the follow mark
// (D90). All of this is in memory, so a restart gives everyone a fresh hour.
const (
	defaultIdleAfter = time.Hour       // twice the gap that ends a session
	lookedRecently   = 2 * time.Minute // the session page reloads far more often
)

// playedNow records that the player finished a new game.
func (f *Follower) playedNow(user string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.played[user] = f.opts.Now()
}

// forget drops the times of everyone not in users, who are those who want
// following.
func (f *Follower) forget(users []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	gone := func(user string, _ time.Time) bool { return !slices.Contains(users, user) }
	maps.DeleteFunc(f.looked, gone)
	maps.DeleteFunc(f.played, gone)
}

// next is who in the line gets a free place: the first who has just looked at
// their page, or else the one who has waited longest. The line is not empty.
func (f *Follower) next(line []string, now time.Time) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return max(0, slices.IndexFunc(line, func(user string) bool {
		at, ok := f.looked[user]
		return ok && now.Sub(at) < lookedRecently
	}))
}

// idlest is the holder of a place who has been idle longest, if that is at least
// IdleAfter. Idle time counts from the latest of getting the place, the last new
// game and the last look. Of equals, the first in users wins.
func (f *Follower) idlest(users []string, players map[string]running, now time.Time) (idlest string, ok bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var oldest time.Time
	for _, user := range users {
		r, holds := players[user]
		if !holds {
			continue
		}
		active := r.placed
		for _, at := range []time.Time{f.played[user], f.looked[user]} {
			if at.After(active) {
				active = at
			}
		}
		if now.Sub(active) >= f.opts.IdleAfter && (!ok || active.Before(oldest)) {
			idlest, oldest, ok = user, active, true
		}
	}
	return idlest, ok
}
