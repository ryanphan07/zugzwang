package web

import (
	"bytes"
	"html/template"
	"strings"
	"testing"
	"time"

	"github.com/ryanphan07/zugzwang/internal/tilt"
)

// The note about the losing-run numbers follows that table, once per speed with
// games. It is a plain paragraph outside the table's scrolling box, so it wraps
// with the page on a narrow screen.
func TestProfileSaysHowFarLosingRunsCanBeOff(t *testing.T) {
	const start = `<p class="quiet">These numbers can hide a real drop`
	templates := template.Must(template.New("profile").Funcs(template.FuncMap{"baseURL": func() string { return "" }}).ParseFS(files, "templates/layout.html", "templates/profile.html"))
	cell := func(speed string, games int) tilt.Cell {
		return tilt.Cell{SpeedClass: speed, Dimension: tilt.ByStreak, Band: "0", Games: games, Variance: 0.25}
	}
	for _, tc := range []struct {
		name  string
		cells []tilt.Cell
		want  int
	}{
		{"nothing imported", nil, 0},
		{"an import with no games", []tilt.Cell{cell(tilt.Bullet, 0), cell(tilt.Blitz, 0)}, 0},
		{"one speed", []tilt.Cell{cell(tilt.Blitz, 12)}, 1},
		{"both speeds", []tilt.Cell{cell(tilt.Bullet, 3), cell(tilt.Blitz, 12)}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sec := section{Site: "lichess", Title: "Lichess"}
			sec.fill(tc.cells, time.Unix(0, 0))
			var out bytes.Buffer
			if err := templates.ExecuteTemplate(&out, "layout", page{Data: profileView{Sections: []section{sec}}}); err != nil {
				t.Fatal(err)
			}
			html := out.String()
			if n := strings.Count(html, start); n != tc.want {
				t.Fatalf("the note appears %d times, want %d", n, tc.want)
			}
			// Cut at each losing-run table: the note is between its end and the next table.
			after := 0
			for _, part := range strings.Split(html, "Losses in a row before the game")[1:] {
				_, rest, _ := strings.Cut(part, "</table></div>\n")
				if strings.HasPrefix(rest, start) {
					after++
				}
			}
			if after != tc.want {
				t.Errorf("%d notes directly under a losing-run table, want %d", after, tc.want)
			}
		})
	}
}
