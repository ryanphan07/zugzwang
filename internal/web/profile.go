package web

import (
	"fmt"
	"strings"
	"time"

	"github.com/ryanphan07/zugzwang/internal/importer"
	"github.com/ryanphan07/zugzwang/internal/store"
	"github.com/ryanphan07/zugzwang/internal/tilt"
)

type profileView struct {
	Player   string
	Active   bool
	Progress string
	Sections []section
}

// section is one site's part of a profile.
type section struct {
	Site     string
	Title    string
	Account  string
	Error    string
	Computed string // empty until an import has finished
	Speeds   []speedView
}

type speedView struct {
	Name    string
	Games   int
	Overlap int // left out of the gap table
	Tables  []tableView
}

type tableView struct {
	Heading string
	Rows    []rowView
	Note    *simNote // under the losing-run table of a speed with games
}

// simNote is how far the losing-run numbers were off in the simulation.
type simNote struct{ Drop, ShownDrop, ShownNoDrop string }

type rowView struct {
	Label    string
	Games    int
	Value    string
	Interval string
}

var (
	speedNames = map[string]string{tilt.Bullet: "Bullet", tilt.Blitz: "Blitz"}
	gapNames   = map[string]string{
		tilt.GapFast:    "Under 10 seconds",
		tilt.GapSession: "10 seconds to 30 minutes",
		tilt.GapNew:     "30 minutes or more, or first game",
	}
	streakNames = map[string]string{"0": "None", "1": "1 loss", "2": "2 losses", "3+": "3 or more losses"}
)

// fill turns stored cells into tables of the player's own numbers; nothing is
// shrunk toward a population curve (D120).
func (s *section) fill(cells []tilt.Cell, computed time.Time) {
	if len(cells) == 0 {
		return
	}
	s.Computed = computed.UTC().Format("2 January 2006, 15:04 UTC")
	byKey := map[store.CellKey]tilt.Cell{}
	for _, c := range cells {
		byKey[store.CellKey{SpeedClass: c.SpeedClass, Dimension: c.Dimension, Band: c.Band}] = c
	}
	for _, speed := range tilt.Speeds {
		v := speedView{Name: speedNames[speed], Overlap: byKey[store.CellKey{SpeedClass: speed, Dimension: tilt.ByGap, Band: tilt.GapOverlap}].Games}
		table := func(heading, dimension string, bands []string, names map[string]string) {
			t := tableView{Heading: heading}
			for _, band := range bands {
				key := store.CellKey{SpeedClass: speed, Dimension: dimension, Band: band}
				c := byKey[key]
				e := tilt.Shrink(c, nil)
				row := rowView{Label: names[band], Games: c.Games, Value: "–", Interval: "–"}
				if e.Known {
					row.Value, row.Interval = signed(e.Value), signed(e.Low)+" to "+signed(e.High)
				}
				if dimension == tilt.ByStreak {
					v.Games += c.Games
				}
				t.Rows = append(t.Rows, row)
			}
			if dimension == tilt.ByStreak && v.Games > 0 {
				t.Note = &simNote{tilt.SimDrop, tilt.SimShownDrop, tilt.SimShownNoDrop}
			}
			v.Tables = append(v.Tables, t)
		}
		table("Losses in a row before the game", tilt.ByStreak, tilt.StreakBands, streakNames)
		table("Time since the previous game", tilt.ByGap, tilt.GapBands, gapNames)
		s.Speeds = append(s.Speeds, v)
	}
}

// signed prints three decimals with an explicit sign and a true minus.
func signed(v float64) string {
	return strings.Replace(fmt.Sprintf("%+.3f", v), "-", "\u2212", 1)
}

func progress(s importer.Status) string {
	switch s.State {
	case importer.Queued:
		const waiting = "Your import is waiting for its turn."
		switch s.Ahead {
		case 0:
			return waiting
		case 1:
			return waiting + " 1 player is ahead of you."
		}
		return fmt.Sprintf("%s %d players are ahead of you.", waiting, s.Ahead)
	case importer.Running:
		if s.Bytes > 0 {
			return fmt.Sprintf("%s (%.1f MB downloaded so far).", s.Step, float64(s.Bytes)/1e6)
		}
		return s.Step + "."
	}
	return ""
}
