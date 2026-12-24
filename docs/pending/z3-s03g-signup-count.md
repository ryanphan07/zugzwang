# Pending documents: Z3-S3g, branch z3-s03g-signup-count (2026-12-24)
For a later session to fold in; that session gives the decision its number.

## For docs/decisions.md

### D? — 2026-12-24 — First sign-ins are counted per day, with nothing about who
Decision: table signup_days(day, players). SignIn adds 1 to today's UTC row in the transaction that creates the user, only when the user row is new. Migration 0005 fills it once from the accounts that exist. `go run ./cmd/signups` prints the days, first_signins_total, accounts_now and following_now; it reads ZZ_DATABASE_URL from the environment only and never migrates. "Delete my data" does not change the counts. The total is "first sign-ins", never "different people": a player who deletes their data and signs in again is counted twice.
Alternative: count the users table; keep a salted hash of each Lichess name; a public counter on a page.
Why: deletion removes the users row, so counting it would shrink. A salted hash of a name is still personal data. Nobody has decided on a public counter. The count cannot be rebuilt later, so it starts before the first real sign-in.
Tradeoff: repeat sign-ups after deletion are counted again. Every new player's sign-in updates the same row, so they commit one after another. A day with a count of 1 says that one person first signed in that day, though not who.

## For docs/STATUS.md

### Phase & state
Z3-S3g, first sign-ins are counted [x], local only.

### Done this session
- internal/store/migrations/0005_signup_days.sql: the table and its one-time fill.
- internal/store/store.go SignIn: counts a new user. internal/store/signups.go: Signups.
- cmd/signups: the command and tests of its output and errors.
- internal/web/templates/about.html: "Your data" mentions the count.
- internal/store/signups_test.go: 5 tests on real Postgres.

### Deviations from brief
- None. `make check` ran with `GOFLAGS=-p=2`; no test or deadline changed. One test beyond the brief: a missing table gives ErrNoSignupDays. No METRICS.md row: nothing measured.

### Checks
- `GOFLAGS=-p=2 make check`: exit 0; lint pass; Go tests pass with -race (some packages cached); ruff pass; pytest 110 passed, 8 skipped.
- Test functions (`git grep -h '^func Test'`, TestMain left out): 236 here, 229 on origin/main.
- `go run ./cmd/signups` against a throwaway database in the compose Postgres: the clear error before migration 0005, the expected lines after it, the error for an unset variable. The database was dropped.

### Not verified
- Nothing on AWS or with a real sign-in.

### Open issues and questions
- Dockerfile builds only cmd/zugzwang, so the image for the live host has no `signups` command. The deploy needs a way to run it against the host's Postgres.
- Accounts deleted before migration 0005 runs are not counted. So is a new sign-in served by an older binary after the migration ran.

### Suggested next session
Unchanged by this branch.

## For CLAUDE.md (Commands)
ZZ_DATABASE_URL=... go run ./cmd/signups   # first sign-ins per UTC day and in total, accounts and following now; environment only, never migrates

## For METRICS.md
None.

## For docs/resume_log.md

## 2026-12-24 — z3-s03g-signup-count
**Built:** One command prints first sign-ins per day and in total, and the count stays when a player deletes their data.
**How:** Go, PostgreSQL upsert in the sign-in transaction, SQL migration with a one-time fill, repeatable-read snapshot, tests on real Postgres including 20 concurrent sign-ins.
**Measured:** none.
**Unverified:** local and CI only, with synthetic players.
