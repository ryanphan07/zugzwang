# Pending documents: Z3-S3c, branch z3-s03c-import-resume (2026-12-24)
For a later session to fold in; that session gives the decision its number.

## For docs/decisions.md

### D? — 2026-12-24 — Waiting and running imports are stored in Postgres and resume after a restart
Decision:
- import_jobs holds one row per player and site (migration 0004). `Start` writes it before queueing; a job that ends, well or badly, removes it; a shutdown or crash leaves it. Deleting the user cascades.
- `Run` restores the rows, oldest first, before its first job. attempts counts starts; a row with 3 is dropped, as is a Chess.com row whose player is no longer the owner (D78). A new sign-in resets the count.
- A failure to write, read or remove a row is logged and never refuses an import. Each such query has 2 s of its own.
- A `Start` that arrives before the restore keeps one job per player: the restore adds the stored sites to it.
- Adds to D79's import worker and D? (Z3-S2d), which makes running an import again cheap.
Alternative: the queue in Kafka; guess from missing profile rows; repeat failed imports.
Why: a missing profile cannot show that a later import was interrupted; the counter stops an import that takes the process down from doing so at every start.
Tradeoff: a clean deploy counts as an attempt like a crash does, so an import interrupted by 3 deploys is given up (its saved slices stay, and a retry or sign-in continues).

## For docs/STATUS.md

### Phase & state
Z3: waiting and running imports continue after a restart of the site (Z3-S3c, fake sites only).

### Done this session
- internal/store: migrations/0004_import_jobs.sql, import_jobs.go; store_test.go's delete test covers the new table.
- internal/importer: Start stores the job, run counts and removes it, Run restores; Options.MaxRunTime (0 means 2 hours, for the time-limit test); resume_test.go.

### Deviations from brief
- internal/store/store_test.go changed, which the brief did not name: its test of every table with a user_id column listed 7 tables and now lists 8, with a row in the new one.
- Options.MaxRunTime is new, so a test can pass the time limit without waiting 2 hours.

### Checks
- `GOFLAGS=-p=2 make check`: exit 0; lint pass (holdout-test.sh skipped its gate and chain parts, no jq here); Go tests pass with -race (some packages cached); ruff pass; pytest 110 passed, 8 skipped.
- `go test -race -count=5 -p=2 ./internal/importer` with compose Postgres: pass.
- `func Test` lines in *_test.go, TestMain left out: 236, 229 on origin/main.

### Not verified
- No restart of a running `make serve` during a real import. To check: sign in, stop the server while the profile page says it is downloading, start it again and reload the page.

### Open issues and questions
- The queue holds 100 and one more import can be running, so a restart can restore only 100 of 101; the last stays stored until the following restart or that player's next sign-in.
- internal/web/web.go deleteAccount cancels before it deletes: if the delete then fails, the row stays and the import runs again after a restart.
- Sign-in and retry can wait up to 2 s longer when the database stalls.

## For docs/resume_log.md

## 2026-12-24 — z3-s03c-import-resume
**Built:** Waiting and running history imports continue by themselves after the site restarts; run end to end against fake sites and a real Postgres.
**How:** Go, a PostgreSQL job table with cascading delete and an attempt counter against crash loops, context-based shutdown handling, race detector.
**Measured:** none.
**Unverified:** no restart during a real import from Lichess or Chess.com.
