# Pending documents: Z3-S3a, branch z3-s03a-serve-follows (2026-12-24)
For a later session to fold in; that session gives the decision its number.

## For docs/decisions.md

### D? — 2026-12-24 — The site follows games itself and reports its health
Decision:
- `zugzwang serve` runs the Lichess follower with the same sources.Client as sign-in and imports, so D2's one request at a time holds for the whole site. `zugzwang follow` is removed.
- Only the follower needs Kafka. When Kafka does not answer, it tries again after 1 s, doubling to 60 s, and the site stays up.
- Each followed player is Connecting, Connected or Full (past ZZ_FOLLOW_MAX), and /session says which. The state is in memory only.
- `GET /healthz` pings Postgres with a 2 s limit: 200 `ok` or 503 `database unavailable`. It reads no session and is not in the request log.
Alternative: keep `follow` as its own process with a lock or a slot shared through Postgres; store the state in Postgres; check Kafka and Lichess in /healthz too.
Why: one process gives one slot without coordination, and two followers close each other's streams. The state describes open connections, so it means nothing after a restart. A supervisor that restarted the site because Kafka or Lichess is away would drop working sign-ins and bring nothing back.
Tradeoff: a restart of the site also drops every event stream (the export after reconnecting recovers the games), and the follower's exports now compete with sign-in for the slot. /healthz says nothing about following.

## For CLAUDE.md
- Commands: remove the `zugzwang follow` line.
- Commands: `make serve` now also follows games (sends followed players' finished Lichess games to Kafka, D84) and starts compose Kafka as well as Postgres.

## For docs/STATUS.md

### Phase & state
Z3-S3a: the site runs the follower and has a health check [x, fake Lichess only].

### Done this session
- internal/follow: State, kept in follow.go, set in player.go `connect`; TestState.
- cmd/zugzwang: follow.go is the loop serve owns; serve.go starts and stops it; `follow` left main.go; follow_test.go became serve_test.go (serve follows and stops on SIGTERM; serve without Kafka).
- internal/web: the three state lines on /session, GET /healthz, health_test.go. internal/store/follow.go: Ping.
- Makefile (`serve` needs `stream-up`), .env.example, README.md (two sections).
- Resolved: "`serve` and `follow` each have their own request slot"; "Two `follow` processes close each other's streams" (unless two `serve` run).

### Deviations from brief
- internal/config/config.go: one comment that named `follow` was corrected.
- web_test.go's newWorld takes optional changes to web.Options, so a test can set FollowState.
- `make check` ran with `GOFLAGS=-p=2`, as in earlier sessions.

### Checks
- `GOFLAGS=-p=2 make check`: the first run failed on internal/follow TestLimitAndFlag (see Open issues); the second, with no code change, exit 0. Lint pass (holdout-test.sh's jq parts skipped here, CI runs them); Go tests pass with -race (some packages cached); ruff pass; pytest 110 passed, 8 skipped.
- Test functions (`git grep --untracked -h '^func Test'`, TestMain left out): 234 here, 229 on origin/main.
- Breaks made on purpose and undone: not resetting the state when a connection ends, and a 20 s health limit, each failed a test. Not waiting for the follower at shutdown failed none: no test covers that wait.

### Not verified
- Nothing has run against lichess.org or with a real sign-in.

### Open issues and questions
- internal/follow TestLimitAndFlag timed out once in `make check`: the player's stream had opened, and the export that follows did not reach the fake Lichess in 20 s. Cause unknown. It did not come back in 15 runs alone, or in 30 runs of the whole package beside the other suites; origin/main, run the same way 30 times, never showed it either. If it recurs, take a goroutine dump: a real hang there would leave a player "Connected" with no games.
- The Full text says "Games you finish before a place is free are not added". That holds for someone never followed before. A player who already has a mark in follow_marks gets everything since the mark once a place is free. Planning: change the text or move the mark?
- After "Follow my games" the page can say "Connecting" for up to 30 s (the follower's poll) before it says that every place is taken.
- internal/follow/player.go closeGap exports all missed games in one request and now holds the site's one slot meanwhile, so a player with months to catch up can make others' sign-ins fail (45 s). Imports read slices of 300; the follower does not.

### Suggested next session
Ryan's check with a real game; then the live host.

## For METRICS.md
none.

## For docs/resume_log.md
## 2026-12-24 — z3-s03a-serve-follows
**Built:** One server process signs players in, imports their history and follows their live Lichess games through one shared request slot, shows each player whether they are being followed, and answers a health check.
**How:** Go (goroutines with owned shutdown, atomic pointer, mutex-guarded state), Kafka (franz-go), PostgreSQL (pgx), server-rendered templates; tests that run the real binary against a fake Lichess and a stalling TCP proxy in front of Postgres.
**Measured:** none.
**Unverified:** not yet run against Lichess.
