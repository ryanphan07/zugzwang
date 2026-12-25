# Pending notes: z4-s03-launch-ready

For a later session to fold into the docs named under each heading.

## docs/decisions.md

### Population curves, the spread run and the Chess.com delay test are dropped (2026-12-24)
Decision: Ryan dropped for good: population curves on profiles, the run of the player-spread job (D98) on real data, and the Chess.com delay test (D11's test, D78's condition). So the owner's Chess.com games get reports after a session, never a live session coach. docs/plan.md marks the three as dropped and Z3's gate no longer asks for them. The code (spark/zugzwang/spread.py, cmd/chessdelay, the cohort-curve code) and its tests stay, not used.
Alternative: build them; delete the code.
Why: they add work and nothing a reader or a player needs.
Tradeoff: a profile with few games is not shrunk toward any curve and stays "personal only"; how much players differ in tilt is never measured, so a small average may hide large differences; whether Chess.com games appear fast enough for a live coach is never known.

### The README may copy results from METRICS.md
Decision: README.md has a table of measured results. Its values come from existing METRICS.md rows, which the text under the table names; differences in score are rounded to four decimals, as in docs/findings.md, whose tables are now rounded too. This supersedes D82 where it keeps numbers out of every other document, for README.md only, and where it says findings.md copies values, now rounded.
Alternative: a table with words and links only.
Why: brief Z4-S3 asks for a table of measured results on the first screen.
Tradeoff: a corrected METRICS.md row now means editing the README too.

### The site shows docs/findings.md itself
Decision: /findings is docs/findings.md, embedded by the Go package in docs/ and converted once at start by internal/markdown, which knows only the Markdown the document uses and refuses the rest, so CI fails on anything new. Links to other files lead to the repository on GitHub. docs/embed.go and docs/findings.md are now inputs of the parser and engine images (Dockerfiles, .dockerignore, terraform.yml's path lists).
Alternative: a Markdown library (none is in go.mod); a second copy as an HTML template.
Why: one text, no new dependency.
Tradeoff: writing something new in findings.md may mean extending the converter, and an edit to it rebuilds both Go images.

## CLAUDE.md
- Under Numbers and decisions: README.md's results table may copy METRICS.md values (see above).
- The spread report command under Commands is for a job that is not used.

## docs/resume_log.md

## 2026-12-24 — z4-s03-launch-ready
**Built:** The site shows the findings at /findings without sign-in, from the same document as the repository; the README opens with the results.
**How:** Go (go:embed, a converter for a small subset of Markdown, html/template), a test that checks the README's links.
**Measured:** none
**Unverified:** The page on a real screen and phone; the README's diagram on GitHub.

## docs/STATUS.md
- Z4: findings page, README and plan are ready for launch; no screenshots or address yet.
- Not verified: how /findings and the README's table and diagram look in a browser; the engine image with the two new files was built by CI only.
- Open: README.md has a commented line for the address and two screenshots once the site is live.
- CI fix: `TestFinishedGame` could fail because the fake Lichess (internal/follow/fake_test.go) logged an export before reading its games, so a game added by the test could be in it. A test-only change; the follower is unchanged.
