# Pending: z3-s01b-page-deadline
A later session folds this into docs/STATUS.md, docs/decisions.md, METRICS.md and docs/resume_log.md.

## Decision (no number yet)
### 2026-12-23 — Every page except the sign-in callback has 5 seconds
Decision: the server wraps the site in one middleware (internal/web/deadline.go) that gives each request's context a 5-second deadline. auth.CallbackPath gets none: it waits for Lichess and sets its own limit (signInWait).
Alternative: statement_timeout in Postgres; http.TimeoutHandler.
Why: a stalled database otherwise holds every request open. statement_timeout would also hit imports, which run long statements, and does nothing when the server itself is frozen; http.TimeoutHandler replaces the site's error page with plain text and leaves the handler running.
Tradeoff: a page that would have answered after 5 seconds now fails, and the player has to reload.

## STATUS
- Done: internal/web/deadline.go (withDeadline, pageWait); internal/web/serve.go (newServer); internal/web/deadline_test.go.
- Deviations from brief: none.
- Checks: `make check` exit 0; pytest 98 passed, 1 skipped; Go tests pass; holdout-test.sh skipped its gate and chain parts (no jq here). `go test -race -count=5 -run Deadline ./internal/web` passes.
- Not verified: no run of `make serve` with a paused Postgres on this branch; the stall is a table lock in a test.
- Open issue: internal/web/web.go:268, after deleteAccount detaches with context.WithoutCancel, its database calls (Token, DeleteUser) have no deadline.

## METRICS rows
| metric | value | date | how measured | commit |
|---|---|---|---|---|
| Stalled-database test, GET /profile without the page deadline, lock released after 3 s: time to answer (status 200), s | 3.015678681 | 2026-12-23 | go test on this laptop, temporary test (not committed) running the stall against the unwrapped handler; a test, not production | 1d8fdc2 (PR #36) |
| Stalled-database test, GET /profile with a 200 ms test deadline: time to answer (status 500), ms | 211.325386 | 2026-12-23 | go test -race -run Deadline -v ./internal/web (TestDeadlineStalledDatabase); a test, not production | 1d8fdc2 (PR #36) |

## Resume log entry
## 2026-12-23 — z3-s01b-page-deadline
**Built:** When a database lookup stalls, pages answer with the site's error page after a fixed deadline instead of waiting for the stall to end; the sign-in callback keeps its own limit.
**How:** Go net/http middleware with context.WithTimeout; tests on a real Postgres that stall it with a table lock.
**Measured:** the METRICS rows dated 2026-12-23 named "Stalled-database test".
**Unverified:** not run against a paused Postgres under load on this branch.
