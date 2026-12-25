# Pending documents: Z3-S3j, branch z3-s03j-play-check (2026-12-24)
For a later session to fold in; that session gives the decision its number.

## For docs/decisions.md

### D? — 2026-12-24 — `make play-check` judges the first real games
Decision:
- `scripts/play-check.sh` handles `.env`, the compose services and the processes; `zugzwang play-check` (internal/playcheck) watches. It reads the database, the topic (no consumer group, no commits) and the two logs, and writes only its report under data/play-check/.
- It stops only what it started: its own serve and tracker, and the containers that were not running.
- A game passes with exactly one game_points row, its own side on the topic once (more only after "follow interrupted", because the follower then sends the last game again), and the session page's query and arithmetic equal to the table's sum.
- "Connected to Lichess" and the import's end come from the site's log, because neither is stored.
- Limits: 30 minutes for each step before the first game, 25 minutes for the next game, 1 minute to score a sent game.
Alternative: the watcher in bash; a new status route; the watcher signing itself in to read /session.
Why: Go is testable against the compose database and the fake Lichess. A route or a session row would change the site, or write to the database, for a check.
Tradeoff: the watcher matches log wording, so renaming those log messages breaks it (the test uses a text handler for the follower's line and a written sample for the import's). The page itself is compared only in the test.

## For CLAUDE.md (Commands)
make play-check   # starts serve and tracker, watches three real games go through and stops what it started (Ryan only: he signs in and plays)

## For docs/STATUS.md

### Phase & state
Z3-S3j, one command for the first real games [x, fake Lichess only]; no real game yet [ ].

### Done this session
- scripts/play-check.sh and `make play-check`; internal/playcheck (new); cmd/zugzwang/playcheck.go; internal/store/playcheck.go (read-only queries); internal/stream/sent.go.
- Tests: internal/follow/playcheck_test.go, cmd/zugzwang/playcheck_test.go.

### Deviations from brief
- "One message" per game: a game is two messages (one per side) and a reconnect re-sends the last game, so the check is on the player's own side and allows a resend after a reconnect.
- "The session sum on the page": /session needs a login the read-only watcher does not have. It uses the page's query and arithmetic; the acceptance test compares the real rendered page.
- The watcher test is in internal/follow, beside the fake Lichess, which is unexported.
- The logger does not mask anything itself, so internal/playcheck/mask.go masks tokens, game IDs, emails and names.

### Checks
- `GOFLAGS=-p=2 make check`: exit 0; lint pass (holdout-test.sh skipped its gate and chain tests, no jq here); Go tests pass with -race (some packages cached); ruff pass; pytest 110 passed, 8 skipped.
- Test functions (TestMain left out): 265 here, 257 on origin/main.

### Not verified
- Nothing against lichess.org, no real sign-in, no real game, and the browser was not opened (the script ran with a stub).
- The script ran end to end up to "waiting for you to sign in": Ctrl-C, a killed tracker, containers already running and not.

### Open issues and questions
- CI's shellcheck job does not list scripts/*.sh; scripts/play-check.sh passed ShellCheck by hand (.github/workflows/ci.yml).
- "seen about N s after it ended" uses the estimated end (D29) and this machine's clock, which WSL2 can step.

## For METRICS.md
None.

## For docs/resume_log.md
## 2026-12-24 — z3-s03j-play-check
**Built:** One command starts the site and the tracker, watches three games go through and reports pass or the failed check; run against a fake Lichess.
**How:** Bash (process groups, signal traps), Go, PostgreSQL read-only queries, Kafka consumption without a group (franz-go), log masking, tests on real Postgres and Kafka.
**Measured:** none.
**Unverified:** no real sign-in or game yet.
