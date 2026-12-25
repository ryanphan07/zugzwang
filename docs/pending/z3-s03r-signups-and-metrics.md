# Pending: z3-s03r-signups-and-metrics (2026-12-25)

## Decision entry (needs a number)
## D? — 2026-12-25 — The live host reads the sign-up counts with `zugzwang signups`
Decision: the main binary gets a `signups` command that prints what `go run ./cmd/signups` prints; both call store.PrintSignups. It loads .env like the other commands, but takes ZZ_DATABASE_URL as set and never falls back to the local database, and it never migrates. Adds to D108, which still holds for cmd/signups (environment only). The tracker also reports D109's `gone`: in its closing lines, and as zugzwang_tracker_departed_total.
Alternative: build a second binary into the image; use Config.DatabaseURL with its local default; a fourth-plus label on zugzwang_tracker_outcomes_total.
Why: the image holds one binary. A default address would let an unset variable read the wrong database without saying so. A player leaving is not an outcome of a game, and a separate series keeps it apart from rejected messages.
Tradeoff: on a laptop the new command reads .env, so it reads whatever database .env names.

## For CLAUDE.md (Commands)
zugzwang signups   # what go run ./cmd/signups prints; reads ZZ_DATABASE_URL (.env too), never migrates; the image's way on the live host

## For docs/STATUS.md
- Done: `zugzwang signups` (cmd/zugzwang/signups.go); the report and database reading moved to internal/store/signups.go, shared with cmd/signups; `gone=` in the tracker's closing lines; zugzwang_tracker_departed_total.
- Closed: "The Dockerfile builds only cmd/zugzwang, so the host has no `signups` command" and "The metrics page and the closing line do not show `gone`".
- Deviations: (1) the brief read the database address through config.Load, which defaults to the local database; the command loads .env that way and then requires ZZ_DATABASE_URL, so an unset value is an error. (2) The shared report is in internal/store, which the brief did not name. (3) A success test was added beside the error tests the brief asked for. (4) CI was not watched: the launch prompt leaves that to the Build board.
- Checks: `GOFLAGS=-p=2 make check` exit 0; lint pass (holdout-test.sh skipped its gate and chain parts, no jq here); Go tests pass with -race (some packages cached); ruff pass; pytest 110 passed, 8 skipped. 325 `func Test` lines in *_test.go, TestMain left out.
- Not verified: the command has not run in the built image or on the host (`docker exec <site container> /zugzwang signups` is expected to work with that container's variables). The closing `gone=` line has no test and was not seen from a running tracker. No Prometheus server has scraped the new counter.
- Open: docs/runbook.md does not say how to run `signups` on the host.

## For docs/resume_log.md
## 2026-12-25 — z3-s03r-signups-and-metrics
**Built:** The main binary prints the sign-up counts, and the tracker reports messages from players who deleted their data.
**How:** Go, pgx, PostgreSQL, a Prometheus counter.
**Measured:** none.
**Unverified:** Neither has run on the live host.

## For METRICS.md
Nothing measured.
