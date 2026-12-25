package web

import (
	"errors"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/ryanphan07/zugzwang/internal/coach"
	"github.com/ryanphan07/zugzwang/internal/follow"
	"github.com/ryanphan07/zugzwang/internal/history"
	"github.com/ryanphan07/zugzwang/internal/store"
	"github.com/ryanphan07/zugzwang/internal/tilt"
)

const sessionRefresh = 15 // seconds, while following is on

// sessionView is templates/session.html's numbers; the texts are in the template.
type sessionView struct {
	Following                 bool
	Connected, Connecting     bool // at most one of these and Full, and only while following
	Full                      bool
	SignInAgain               bool // only while not following
	Games                     int
	GameWord                  string
	Actual, Predicted         string
	RunOver                   bool
	LosingRun                 int // shown from 2
	OneIn                     int // the run happens at most about 1 time in OneIn
	LongGames                 int
	LongTooFew                bool
	LongActual, LongPredicted string
	LongRange                 string
	Excluded                  int
}

// session shows the player's current Lichess session and, from 10 games on,
// every game scored since they turned following on.
func (s *site) session(w http.ResponseWriter, r *http.Request) {
	user, err := s.user(r)
	if err != nil {
		s.broken(w, "read session", err)
		return
	}
	if user == "" {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	following, err := s.Store.Following(r.Context(), user)
	if err != nil {
		s.broken(w, "read following", err)
		return
	}
	current, err := s.Store.CurrentSession(r.Context(), user, history.SiteLichess)
	if err != nil {
		s.broken(w, "read current session", err)
		return
	}
	totals, err := s.Store.SinceFollowing(r.Context(), user, history.SiteLichess)
	if err != nil {
		s.broken(w, "read totals", err)
		return
	}

	now := coach.Summarize(current.Points)
	long := coach.Compare(totals.Games, totals.Score, totals.Expected, totals.Variance)
	view := sessionView{
		Following: following,
		Games:     now.Games, GameWord: gameWord(now.Games),
		Actual: score(now.Actual), Predicted: predicted(now.Predicted),
		RunOver: now.RunOver, LosingRun: now.LosingRun, OneIn: int(math.Round(1 / now.Chance)),
		LongGames: long.Games, LongTooFew: long.TooFew,
		LongActual: score(long.Actual), LongPredicted: predicted(long.Predicted),
		LongRange: strconv.FormatFloat(long.Range, 'f', 1, 64),
		Excluded:  current.Excluded,
	}
	if following && s.FollowState != nil {
		state := s.FollowState(user)
		view.Connected, view.Connecting, view.Full = state == follow.Connected, state == follow.Connecting, state == follow.Full
	}
	if !following && s.TokenRefused != nil {
		sealed, err := s.Store.Token(r.Context(), user)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			s.broken(w, "read token", err)
			return
		}
		view.SignInAgain = s.TokenRefused(user, sealed)
	}
	title := "This session"
	if now.Games > 0 && s.Now().Sub(current.End) >= tilt.SessionGapS*time.Second {
		title = "Your last session"
	}
	p := page{Title: title, SignedIn: true, Data: view}
	if following {
		p.Refresh = sessionRefresh
	}
	s.render(w, http.StatusOK, "session", p)
}

// follow turns following on or off for the signed-in player.
func (s *site) follow(w http.ResponseWriter, r *http.Request) {
	user, ok := s.postUser(w, r)
	if !ok {
		return
	}
	on := r.PostFormValue("on")
	if on != "true" && on != "false" {
		s.message(w, http.StatusBadRequest, "Unknown choice", "Following can only be turned on or off.")
		return
	}
	if err := s.Store.SetFollowing(r.Context(), user, on == "true"); err != nil {
		s.broken(w, "set following", err)
		return
	}
	http.Redirect(w, r, "/session", http.StatusSeeOther)
}

func gameWord(n int) string {
	if n == 1 {
		return "game"
	}
	return "games"
}

// score prints a total of wins and halves: 0, 1.5, 12.
func score(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func predicted(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }
