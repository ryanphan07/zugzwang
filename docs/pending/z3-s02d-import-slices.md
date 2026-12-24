# Pending documents: Z3-S2d, branch z3-s02d-import-slices (2026-12-23)
For a later session to fold in; that session gives the decision its number.

## For docs/decisions.md

### D? — 2026-12-23 — The site's imports read history oldest first, in saved slices
Decision:
- A Lichess import asks for at most 300 games a request (`sort=dateAsc`, `max`, `ongoing=false`), and saves each slice in its own transaction before asking for the next. 300 games take about 12 s at Lichess's documented 25 a second, so sign-in's two calls fit its 45 s even if each waits for a slice.
- With games stored, an import starts 24 hours before the newest one, on both sites: a game can start earlier and finish later, and the games key drops the repeats. Chess.com skips the months before that one.
- The next slice starts at the latest start among the games the last one parsed, dropped ones included. A game whose headers cannot be read does not count, so it cannot become a slice of its own. The import ends on an empty slice or a start that did not move, not on a short slice, which Lichess does not promise against.
- The profile is computed once, after the last slice. A failed slice keeps the earlier ones and the old profile.
- Replaces D33's single export for the site's imports only (`make my-history` is unchanged). Narrows D79's "a long import makes sign-ins wait". Adds to D27: a slice also passes with up to 3 parse errors if at least one game parsed.
Alternative: a second request slot, which breaks D2; exporting newest first, where a failure leaves a hole in the middle; ending on a slice of fewer than 300 games.
Why: each request is short, so D2's one slot is free between them, and what is stored is always the complete history up to some moment.
Tradeoff: one extra request per import. Stored games are never read again, so a later parser fix reaches old games only after "delete my data" and a new sign-in.

## For docs/STATUS.md

### Phase & state
Z3: history imports are incremental and resumable (Z3-S2d, fake Lichess only).

### Done this session
- internal/importer: the slice loop (site, slice), Options.SliceGames, slice count in the import's log line; slice_test.go.
- internal/history: Options.Since and Max, Result.LastStart, the slice URL, Chess.com month skip; slice_test.go.
- internal/parse: Options.AllowErrors. internal/store: LastStart, AddGames's comment; last_start_test.go.
- Resolved: "One request slot: a long import blocks other sign-ins" (D79). The anonymous export rate is unchanged.

### Deviations from brief
- The slice cursor skips games that fail to parse. The Normalize hook runs before a game's headers are read, so the hook builds the rows once more and ignores a game that errors. Without this, an unreadable newest game made a slice of its own and failed every later import.

### Checks
- `make check` (GOFLAGS=-p=2): exit 0; lint pass (holdout-test.sh skipped its gate and chain parts, no jq here); ruff pass; pytest 110 passed, 8 skipped.
- `go test -race -count=5 -p=2 ./internal/importer ./internal/history` with compose Postgres: pass.
- `func Test` lines in *_test.go, TestMain left out: 212, 201 on origin/main.
- Three deliberate breaks, each undone, failed the new tests: counting unreadable games in the cursor; ending on a slice that added no rows; one unsliced request.

### Not verified
- Nothing has run against lichess.org or chess.com. How Lichess treats `since` and whether its slices come back full are read from its documentation or not stated there. At the next real sign-in, sign in twice and check that the second import is quick.

### Open issues and questions
- Planning: a later Chess.com import reads only the months since the newest stored game, so D27's 1% share is much stricter than on a full history: one unreadable game among fewer than 100 fails that import, and every later one until the window holds 100 games (internal/parse/parse.go:249, internal/history/chesscom.go:59; read, not tested). The 3-error allowance covers Lichess slices only. Extend it to Chess.com? A new Termination wording (D33) would then be skipped, not reported.
- A player whose games after the newest stored one are all dropped (variants, bots) has them read again by every import, 300 a request, until a kept game follows.
- More than 300 games starting in the same second would end an import early. Not realistic.

## For METRICS.md
| metric | value | date | how measured | commit |
|---|---|---|---|---|
| Second import with nothing new, before slices: Lichess requests; games downloaded | 1; 1000 | 2026-12-23 | go test -run TestSecondImportReadsOnlyNewGames -v ./internal/importer: history.Run with no Since or Max against a fake Lichess, synthetic history of 1000 games, 10 a day; not Lichess | a187889 (PR #41) |
| Second import with nothing new, with slices: Lichess requests; games downloaded | 2; 12 | 2026-12-23 | the same test, the importer's second import; not Lichess | a187889 (PR #41) |

## For docs/resume_log.md

## 2026-12-23 — z3-s02d-import-slices
**Built:** A player's history import reads only games not yet stored, saves as it goes so a failure resumes, and frees the shared request slot between batches; run end to end against a fake Lichess and a real Postgres.
**How:** Go, incremental sync with a time cursor and an overlap window, per-batch PostgreSQL transactions with idempotent inserts, a rate-limited single-slot HTTP client, httptest fake of the export API, race detector.
**Measured:** the METRICS rows dated 2026-12-23 named "Second import with nothing new".
**Unverified:** not yet run against Lichess or Chess.com.
