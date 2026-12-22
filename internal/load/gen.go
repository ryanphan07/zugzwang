// Package load makes synthetic games and replays them through Kafka into the
// session tracker, measuring how fast it keeps up. Nothing in it is real: no
// games, no players and no names (D10).
package load

import (
	"container/heap"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"time"

	"github.com/ryanphan07/zugzwang/internal/features"
	"github.com/ryanphan07/zugzwang/internal/parquetout"
	"github.com/ryanphan07/zugzwang/internal/tilt"
)

// The IDs of synthetic players and their opponents. A Lichess username cannot
// hold a dot, so neither can ever be a real account.
const (
	Prefix         = "load."
	opponentPrefix = "opp."
)

// The shape of a synthetic player's life. The numbers are plausible, not
// measured: they are there to make the tracker do its usual work (sessions that
// start and end, streaks, losses it excludes), not to model anyone.
const (
	moreGames    = 5.0 / 6 // chance a session goes on: 6 games on average
	minRequeue   = 5 * time.Second
	meanRequeue  = 45 * time.Second
	maxRequeue   = 10 * time.Minute // below tilt.SessionGapS, so the session holds
	minBreak     = tilt.SessionGapS * time.Second
	meanBreak    = 18 * time.Hour // on top of minBreak
	firstWindow  = 24 * time.Hour // everyone's first game starts within it
	drawShare    = 0.04
	timeoutShare = 0.3   // of losses
	cheatShare   = 0.001 // of losses: "Rules infraction", which the analysis excludes (D28)
	mateShare    = 0.3   // of losses not on time
)

var firstStart = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// timeControls, by how often a synthetic game is played at each.
var timeControls = []struct {
	base, inc int32
	share     float64
}{
	{60, 0, 0.30}, {120, 1, 0.10}, {180, 0, 0.25}, {180, 2, 0.15}, {300, 0, 0.10}, {600, 0, 0.10},
}

// GenOptions says what to generate. The same options give the same rows.
type GenOptions struct {
	Out     string
	Players int
	Games   int // in all, shared between the players
	Seed    uint64
}

type synthetic struct {
	n      int // the player's number, which breaks ties
	next   time.Time
	rating int32
}

// queue is the players by when their next game starts.
type queue []*synthetic

func (q queue) Len() int      { return len(q) }
func (q queue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q queue) Less(i, j int) bool {
	if !q[i].next.Equal(q[j].next) {
		return q[i].next.Before(q[j].next)
	}
	return q[i].n < q[j].n
}
func (q *queue) Push(x any) { *q = append(*q, x.(*synthetic)) }
func (q *queue) Pop() any {
	old := *q
	last := old[len(old)-1]
	*q = old[:len(old)-1]
	return last
}

// Generate writes opts.Games games as Parquet in the parser's schema, two rows
// each, in the order they start. Every game is between a synthetic player and an
// opponent who is not one. It returns the number of rows written. Only the
// players are held in memory, never the games.
func Generate(ctx context.Context, opts GenOptions) (rows int, err error) {
	if opts.Players < 1 || opts.Games < 1 {
		return 0, errors.New("generate: there must be at least one player and one game")
	}
	r := rand.New(rand.NewPCG(opts.Seed, opts.Seed))
	players := make(queue, opts.Players)
	for i := range players {
		players[i] = &synthetic{
			n:      i + 1,
			next:   firstStart.Add(time.Duration(r.Int64N(int64(firstWindow))).Truncate(time.Second)),
			rating: 800 + r.Int32N(1400),
		}
	}
	heap.Init(&players)

	w, err := parquetout.New[features.Row](opts.Out, 0)
	if err != nil {
		return 0, err
	}
	defer w.Abort()
	for n := range opts.Games {
		if n%1000 == 0 && ctx.Err() != nil {
			return 0, ctx.Err()
		}
		p := players[0] // the earliest next game, so the files are in time order
		pair, took := game(r, p, n, 10*opts.Players)
		if err := w.Write(pair[:]); err != nil {
			return 0, err
		}
		rest := minRequeue + time.Duration(r.ExpFloat64()*float64(meanRequeue))
		rest = min(rest, maxRequeue)
		if r.Float64() >= moreGames {
			rest = minBreak + time.Duration(r.ExpFloat64()*float64(meanBreak))
		}
		p.next = p.next.Add(took + rest.Truncate(time.Second))
		heap.Fix(&players, 0)
	}
	if err := w.Commit(); err != nil {
		return 0, err
	}
	return 2 * opts.Games, nil
}

// game is p's next game, the player's row and then the opponent's, and how long
// it took.
func game(r *rand.Rand, p *synthetic, n, opponents int) ([2]features.Row, time.Duration) {
	control, at := timeControls[0], r.Float64()
	for _, c := range timeControls {
		control = c
		if at -= c.share; at < 0 {
			break
		}
	}
	rating, against := p.rating, p.rating-100+r.Int32N(201)
	score := 0.0
	switch at := r.Float64(); {
	case at < drawShare:
		score = 0.5
	case r.Float64() < tilt.ExpectedScore(rating, against):
		score = 1
	}
	plies := 20 + r.Int32N(81)
	me := features.Row{
		GameID: fmt.Sprintf("lg%09d", n), UTCStart: p.next, Speed: tilt.SpeedClass(control.base, control.inc),
		BaseSeconds: control.base, IncrementSeconds: control.inc,
		PlayerKey: fmt.Sprintf("%s%06d", Prefix, p.n), OpponentKey: fmt.Sprintf("%s%06d", opponentPrefix, 1+r.IntN(opponents)),
		Color: "white", Rating: rating, OpponentRating: against, Score: score, Termination: "Normal",
		ECO: "A04", Opening: "Zukertort Opening", Plies: plies, MovesSAN: moves(plies),
	}
	opp := me
	opp.PlayerKey, opp.OpponentKey, opp.Color = me.OpponentKey, me.PlayerKey, "black"
	opp.Rating, opp.OpponentRating, opp.Score = against, rating, 1-score
	if r.IntN(2) == 0 {
		me.Color, opp.Color = "black", "white"
	}

	for _, side := range []*features.Row{&me, &opp} {
		if side.Score != 0 {
			continue
		}
		switch at := r.Float64(); {
		case at < cheatShare:
			side.Termination = "Rules infraction"
		case at < cheatShare+timeoutShare:
			side.Termination, side.LostOnTime = "Time forfeit", true
		default:
			side.Mated = r.Float64() < mateShare
		}
		me.Termination, opp.Termination = side.Termination, side.Termination
	}

	// The clocks give the time used, and so when the game ended (D29).
	var took time.Duration
	for _, side := range []*features.Row{&me, &opp} {
		start, end := control.base, int32(0)
		if !side.LostOnTime {
			end = r.Int32N(control.base)
		}
		side.ClockStartS, side.ClockEndS = &start, &end
		fraction := float64(end) / float64(start)
		side.MinClockFraction = &fraction
		took += time.Duration(start-end+control.inc*(plies/2)) * time.Second
	}
	return [2]features.Row{me, opp}, took
}

// moves fills MovesSAN to about the size a real game's has, so that a message is
// about as large. Knights out and back is legal for ever.
func moves(plies int32) string {
	cycle := [4]string{"Nf3", "Nf6", "Ng1", "Ng8"}
	var b strings.Builder
	for i := range int(plies) {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(cycle[i%len(cycle)])
	}
	return b.String()
}
