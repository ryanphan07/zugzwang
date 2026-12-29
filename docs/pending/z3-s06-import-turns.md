# Pending: z3-s06-import-turns (2026-12-28)

## Decision entry (needs a number)
## D? — 2026-12-28 — Imports take turns, one slice each
Decision:
- The one worker gives the first import in line one turn and puts it at the back until it is finished. A turn is one slice of a Lichess history (D100) or a whole Chess.com import; the owner's two sites take separate turns. The turn that finds no more games also computes and saves the profile. A slice whose token Lichess refuses is asked for again in the same turn.
- What a started import needs for its next turn is kept in its job: the site, where the next slice starts, the token, the counters and the errors. There is no goroutine per player. The line is a slice guarded by the importer's mutex, with a wake-up channel of capacity 1.
- A new import is refused when 100 are in line, as before. A started one always goes back in line.
- The 2-hour limit counts a player's own turns only. "import finished" and "import failed" give that time as `duration`, and the time between turns as `waited`.
- Between turns a started import stays Running, and its step ends in "taking turns with other players". `zugzwang_site_imports_running` counts every started import, so it can be more than 1.
- Changes D79's "one player at a time". Requests stay one at a time (D2).
Alternative: finish one player before the next (before this change); a second worker, which D2 rules out; the shortest history first, which needs a request to learn the size; a channel as the line, whose only reader would deadlock putting a job back into a full one.
Why: a short history no longer waits for a long one.
Tradeoff: a long import takes longer while others wait, and two equally long ones both finish late. More imports are started but unfinished at any moment, so a restart counts an attempt for more of them (D105 gives up after 3). An opened token stays in memory until its import ends, which is now later.

## For docs/resume_log.md
## 2026-12-28 — z3-s06-import-turns
**Built:** history imports of several players take turns, one slice each, so a short history is ready without waiting for a long one.
**How:** Go, one worker over a mutex-guarded line of resumable jobs, PostgreSQL, race-detector tests against a fake Lichess that records the request order.
**Measured:** none
**Unverified:** nothing ran against lichess.org or AWS.

## For docs/STATUS.md
- Done: internal/importer/importer.go (enqueue, next, putBack, turn, begin, siteTurn, finish; Status.Ahead, Stats.Running, Cancel; `waited` in the log); internal/importer/turns_test.go (new); internal/importer/resume_test.go (TestImportsResumeAfterARestart, see Deviations).
- Counts from a test with invented games, not times (TestShortImportDoesNotWaitForALongOne: 200 games against 15, slices of 10): before this change 24 of the long import's 24 requests were served before the short profile was ready, after it 3 of 24. The short import made 3 requests.
- Deviations: CI not watched (launch prompt). The status documents are written here, not edited (brief). TestImportsResumeAfterARestart changed, because it assumed that the first player's second request is the second request overall: it now puts all three players in line before the worker starts, holds the first player's second turn, and expects one attempt for each player and the exact order of two rounds. The step text mentions turns only when someone else is in line; alone, the next turn starts at once.
- Checks: `go test -race -count=5 ./internal/importer` with compose Postgres: pass. `GOFLAGS=-p=2 make check` exit 0: lint pass (holdout-test.sh skipped its gate and chain tests, no jq here); Go tests pass with -race (some packages cached); ruff pass; pytest 111 passed, 8 skipped.
- Not verified: turns with real histories on lichess.org (`grep 'import finished'` in the site's log gives `duration` and `waited`).
- Open issues: the metric's help text in internal/web/metrics.go still says "Players whose import is running", which now means started (internal/web was out of scope).
