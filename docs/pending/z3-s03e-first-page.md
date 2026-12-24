# Pending: z3-s03e-first-page (2026-12-24)

## Decision entry
None.

## For docs/STATUS.md
- Done: the home page says what a visitor gets, shows a fixed example, explains the Lichess permission and how to leave; signed in it has buttons to the profile and the session page; the profile links to the session page. Buttons are at least 44 px high. New internal/web/home_test.go.
- Deviations: none from the brief's texts or files. `make check` ran with `GOFLAGS=-p=2`. No METRICS.md row: nothing measured.
- Checks: `GOFLAGS=-p=2 make check` exit 0; pytest 110 passed, 8 skipped. Test functions (TestMain left out): 232, 229 on origin/main.
- Screenshots: headless Edge (already installed on Windows), saved pages in 320 px and 390 px frames, light and dark.
- Not verified: the page on a real phone; Lichess's real consent screen against the home page's description of it (D79).
- Open: the home page says one button deletes your data, but followed games stay in the message queue for up to about 8 days (about.html says so). Ryan or planning to decide the wording.

## For docs/resume_log.md
## 2026-12-24 — z3-s03e-first-page
**Built:** a first page that explains the site, shows an example and names the permission asked for; links from the home and profile pages to the session page.
**How:** Go html/template, CSS without scripts, web tests against a fake Lichess and real Postgres.
**Measured:** none.
**Unverified:** a real phone; Lichess's real consent screen.
