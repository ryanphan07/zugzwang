# Pending notes: z4-s04-result-chart

Stacked on z4-s03-launch-ready (PR #63). For a later session to fold into the docs named under each heading.

## docs/decisions.md

### The results chart is generated from METRICS.md and put inline in /findings
Decision: `go run ./cmd/findingschart` (logic in internal/findingschart, standard library) writes docs/img/findings.svg from the four H1/H2 rows of METRICS.md and the floor stated in docs/findings.md; a test fails when the committed file differs. It refuses a missing or repeated row and any interval not wholly between minus the floor and zero, because the picture's words would then be wrong. README.md and docs/findings.md show the file; /findings puts the same SVG inline where the document names it. docs/img/findings.svg is now an input of the parser and engine images.
Alternative: rounded values from findings.md; a plotting library; a new /static route with `img-src 'self'`.
Why: exact values, no new dependency, no new route or policy change.
Tradeoff: a corrected result needs a new METRICS.md row name or a change to this code; the SVG may use no style, or the page's policy would block it.

## CLAUDE.md
- Under Commands: `go run ./cmd/findingschart   # rewrites docs/img/findings.svg from METRICS.md and docs/findings.md`

## docs/resume_log.md

## 2026-12-24 — z4-s04-result-chart
**Built:** One chart of the four main results against the floor set in advance, in the README and on /findings.
**How:** Go (standard library), SVG generated from METRICS.md rows, a golden test against the committed file.
**Measured:** none
**Unverified:** The chart on GitHub and on a real phone.

## docs/STATUS.md
- Z4: the results chart is in the README and on /findings.
- Checked in headless Chromium: the SVG at 720 and 360 px, and the chart block of /findings at 360 px in dark mode. Not seen on GitHub or a real phone; on a 360 px phone the site's padding shrinks the chart's text to about 11 px.
- Deviations from brief: the line under the chart is wrapped onto two lines so it stays readable on a phone; the chart has one light background in both colour modes; .dockerignore, both Dockerfiles and terraform.yml's path lists changed so the images include the SVG.
