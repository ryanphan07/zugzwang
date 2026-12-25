// Package findingschart draws docs/img/findings.svg: the four main results as
// dots with intervals, next to the smallest drop set in advance as mattering.
// Every number in the picture is read from METRICS.md and docs/findings.md.
package findingschart

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

const (
	width, height = 400, 336
	left, right   = 20, 380 // the ends of the axis
	axisY         = 258
)

// The colours differ in lightness too, so the months stay apart without colour.
var months = []struct{ row, month, colour string }{
	{"Discovery", "2026-10", "#14466b"},
	{"Holdout", "2026-11", "#b35c00"},
}

var tests = []struct {
	name, heading string
	y             int // of the heading
}{
	{"H1", "After a losing run", 104},
	{"H2", "After a fast new game", 190},
}

// floorPattern finds the floor in the findings' "What counts" line.
var floorPattern = regexp.MustCompile(`at least (0\.[0-9]+) of a game's score`)

// result is one measured difference in score per game, with its 95% interval.
type result struct{ estimate, lo, hi float64 }

// read takes one result from its METRICS.md row. The file is append-only, so a
// second row of the same name is a correction this code cannot judge: it fails.
func read(metrics, name string) (result, error) {
	row := regexp.MustCompile(`(?m)^\| ` + regexp.QuoteMeta(name) +
		` \| estimate ([-0-9.E]+); 95% CI \[([-0-9.E]+), ([-0-9.E]+)\];`)
	found := row.FindAllStringSubmatch(metrics, -1)
	if len(found) != 1 {
		return result{}, fmt.Errorf("METRICS.md has %d rows %q with an estimate and interval, want 1", len(found), name)
	}
	var v [3]float64
	for i := range v {
		var err error
		if v[i], err = strconv.ParseFloat(found[0][i+1], 64); err != nil {
			return result{}, fmt.Errorf("row %q: %w", name, err)
		}
	}
	return result{v[0], v[1], v[2]}, nil
}

// Render returns the SVG for the text of METRICS.md and docs/findings.md.
func Render(metrics, findings string) (string, error) {
	m := floorPattern.FindStringSubmatch(findings)
	if m == nil {
		return "", fmt.Errorf("findings.md does not state the floor")
	}
	floor, err := strconv.ParseFloat(m[1], 64)
	if err != nil || floor <= 0 {
		return "", fmt.Errorf("floor %q: not a positive number", m[1])
	}
	// The axis is in points per 100 games and runs a little past both lines.
	drop := 100 * floor
	from, to := -1.2*drop, 0.2*drop
	x := func(points float64) float64 { return left + (points-from)/(to-from)*(right-left) }

	var b strings.Builder
	line := func(x1, y1, x2, y2 float64, colour string, stroke float64, extra string) {
		fmt.Fprintf(&b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-width="%g"%s/>`+"\n",
			x1, y1, x2, y2, colour, stroke, extra)
	}
	text := func(tx float64, y int, extra, s string) {
		fmt.Fprintf(&b, `<text x="%.1f" y="%d"%s>%s</text>`+"\n", tx, y, extra, s)
	}

	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" width="480" height="%d" role="img" aria-labelledby="findings-chart-title findings-chart-desc" font-family="system-ui, -apple-system, Segoe UI, Roboto, sans-serif" font-size="14" fill="#1d2421">`+"\n",
		width, height, height*480/width)
	b.WriteString(`<title id="findings-chart-title">The measured drop after losses against the smallest drop set in advance as mattering</title>` + "\n")
	// These words are only true while every interval lies between the two
	// lines, which is checked below.
	b.WriteString(`<desc id="findings-chart-desc">In 2026-10 and again in 2026-11, players scored slightly below their own usual after a losing run and after a fast new game. Each drop was much smaller than the smallest drop set in advance as mattering. The intervals cover sampling only, not the method's own error.</desc>` + "\n")
	fmt.Fprintf(&b, `<rect width="%d" height="%d" fill="#fbfbf8"/>`+"\n", width, height)
	text(left, 24, ` font-size="16" font-weight="700"`, "Score after losses, against own usual")
	text(left, 45, "", "points per 100 games; below 0 is worse")

	floorX, zeroX := x(-drop), x(0)
	line(floorX, 62, floorX, axisY, "#1d2421", 2, ` stroke-dasharray="6 4"`)
	text(floorX+6, 74, "", "smallest drop set in advance as mattering")
	line(zeroX, 86, zeroX, axisY, "#5b6660", 1, "")

	for _, t := range tests {
		text(floorX+10, t.y, ` font-weight="700"`, t.heading)
		for i, month := range months {
			name := fmt.Sprintf("%s %s: %s", month.row, month.month, t.name)
			r, err := read(metrics, name)
			if err != nil {
				return "", err
			}
			est, lo, hi := 100*r.estimate, 100*r.lo, 100*r.hi
			if !(-drop < lo && lo <= est && est <= hi && hi < 0) {
				return "", fmt.Errorf("row %q is not a drop smaller than the floor: the chart's words would be wrong", name)
			}
			y := float64(t.y + 24 + 24*i)
			fmt.Fprintf(&b, "<g>\n<title>%s, %s</title>\n", t.heading, month.month)
			line(x(lo), y, x(hi), y, month.colour, 2.5, "")
			line(x(lo), y-6, x(lo), y+6, month.colour, 2, "")
			line(x(hi), y-6, x(hi), y+6, month.colour, 2, "")
			fmt.Fprintf(&b, `<circle cx="%.1f" cy="%.1f" r="4" fill="%s"/>`+"\n", x(est), y, month.colour)
			text(x(lo)-8, int(y)+5, fmt.Sprintf(` text-anchor="end" fill="%s"`, month.colour), month.month)
			b.WriteString("</g>\n")
		}
	}

	line(left, axisY, right, axisY, "#5b6660", 1, "")
	for _, tick := range []float64{-drop, -drop / 2, 0} {
		line(x(tick), axisY, x(tick), axisY+5, "#5b6660", 1, "")
		text(x(tick), axisY+20, ` text-anchor="middle"`, strconv.FormatFloat(tick, 'g', -1, 64))
	}
	text(left, 306, "", "Bars are 95% intervals for sampling only.")
	text(left, 325, "", "They do not include the method's own error.")
	b.WriteString("</svg>\n")
	return b.String(), nil
}
