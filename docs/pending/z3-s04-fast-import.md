# Pending: z3-s04-fast-import (2026-12-27)

## Decision entry (needs a number)
## D? — 2026-12-27 — The site's Lichess imports use the player's own token
Decision:
- `sources.Client.GetAuthorized` is `GetAccept` plus `Authorization: Bearer`, with the same slot, User-Agent and 429 pause. The importer reads and opens the player's token once per Lichess import and sends it with the export requests only, never to Chess.com. No new scope (D79).
- A token that is missing or cannot be read or opened leaves the import anonymous. A 401 or 403 drops it for the rest of that import and asks for the same slice again anonymously, with one warning. The importer never turns following off (D91).
- A waiting import's status counts the running import and those queued earlier, and the profile page says how many.
- "import finished" ends with `authorized=true|false`: whether the token was still in use at the end.
- The slice stays at 300 games (D100). Adds to D79 and D100. D90's follower exports stay anonymous.
Alternative: a second request slot or importing two players in turns, which D2 or a larger change rules out; a bigger slice.
Why: Lichess's documentation for `GET /api/games/user/{username}` (read 2026-12-27) gives 25 games a second anonymous, 30 with a token and 60 to a player downloading their own games; the effective rate may be lower. One player at a time, so a faster download shortens everyone's wait.
Tradeoff: the token now leaves with more requests. A second sign-in revokes the token a running import holds, so that import finishes at the anonymous rate. The owner's Chess.com import is no faster.

## For docs/resume_log.md
## 2026-12-27 — z3-s04-fast-import
**Built:** Lichess imports download with the player's own token, falling back to anonymous; a waiting player sees how many are ahead.
**How:** Go, net/http bearer requests through the one-request client, AES-GCM sealed tokens in PostgreSQL, tests against a fake Lichess.
**Measured:** none
**Unverified:** nothing ran against lichess.org or AWS; the real download speed.

## For docs/STATUS.md
- Done: internal/sources/sources.go (GetAuthorized); internal/importer/importer.go (Client, Sealer, token and fallback, Status.Ahead, `authorized` log field); cmd/zugzwang/serve.go; internal/web/profile.go (players ahead); internal/web/templates/about.html (one sentence); tests: internal/sources/authorized_test.go, internal/importer/token_test.go, internal/web/progress_test.go.
- Deviations: CI not watched (launch prompt). The status documents are written here, not edited (brief).
- Checks: `go test -race -count=1` of sources, importer, web, follow and cmd/zugzwang with compose Postgres and Kafka: pass. `GOFLAGS=-p=2 make check` exit 0: holdout-test.sh skipped its gate and chain tests (no jq here); pytest 111 passed, 8 skipped.
- Not verified: the real rate (`aws logs tail /zz/live --since 1h --log-stream-name-prefix live/site | grep 'import finished'`, look for `authorized=true`, `rows` and `duration`); that Lichess accepts this token on the export.
- Open issues: "Anonymous export rate (D79)" is resolved for imports; the follower's exports and `make my-history` are still anonymous.
