# Status
Last session: 2026-12-19, Lichess sign-in, history import and personal profiles (z3-s01-signin-profiles)
## Phase & state
Z3 started (S1, local only) while Z2's last runs finish. `make serve` runs sign-in, import and profiles; no real sign-in has happened yet.
Z1: done (PRs #1, #3, #5). Z2: S1 [x] S2 [x] S3 [Glue blocked, D57] S3b [x] S3c [x] S4a [x] S4b [x] S4c engine-label join [ ] S5 holdout [ ]
Z3: S1 sign-in and profiles [PR open; Ryan's sign-in pending]  S2 stream, tracker, nudges, Chess.com delay test [ ]  S3 deploy, cohort curves [ ]

## Done this session
- internal/tilt: session rules ported from sessions.py, profile cells, shrinkage; parity golden from Spark (spark/tests/test_tilt_golden.py, `make tilt-golden`).
- internal/auth, internal/store, internal/importer, internal/web, cmd/zugzwang/serve.go: PKCE sign-in, sealed tokens, sessions, Postgres with embedded migrations, import worker, home/profile/about pages, delete my data.
- internal/sources: Client is also an http.RoundTripper; the 60 s pause after a 429 now survives a cancelled request. internal/parse: ErrNoGames exported. internal/config, .env.example: four variables.
- compose.yaml, Makefile (postgres, serve, tilt-golden; check sets ZZ_TEST_DATABASE_URL), ci.yml (Postgres service in the go job).
- Docs: D78-D80, plan.md, README, CLAUDE.md, testdata/README.md. Resolved: the Chess.com sign-in fallback (D78).
## Deviations from brief
- The brief calls the game key D17; it is D20's (game_id, color), used here inside (user_id, site).
- Read "streak and gap bands" as two separate cuts, not crossed; gap bands take every game, not only games after a loss. s^2 is per player and speed, not per cell (D80).
- The history fixtures have no second game for any player, so the parity golden also has a synthetic input with the edge cases.
- pgx is v5.8.0, not the newest: fixes for three advisories need Go 1.25. This code does not use the affected parts (D79).
- A second sign-in revokes the token it replaces (not in the brief). CLAUDE.md's project description line also changed, to match D78.
- Lichess's docs were read from their GitHub source. Variable names (no values) in .env were listed once with grep. PR #21 merged mid-session; main was merged in and its STATUS items carried over.

## Checks
- `make check`: exit 0; lint pass; go test pass with the database tests run (`go test -race -count=1 -v ./...`: 130 top-level tests passed, 1 skipped, TestEngineGolden, which needs the engine image); spark-check: ruff pass, pytest 60 passed, 1 skipped.
- `zugzwang serve` started against compose Postgres with made-up data: pages answered, no key refused, Ctrl+C exit 0. No call to Chess.com or Lichess.

## Not verified
- A real Lichess sign-in, import, revoke and profile rebuild (Your steps in the PR). Import time for a real history.
- That /api/stream/event accepts challenge:read alone (D79); Z3-S2 finds out.
- Ryan confirms the ryan-admin access key is inactive (`aws iam list-access-keys --user-name ryan-admin`; from PR #21).

## Open issues and questions
- For planning: should gap cells count only games after a loss, as H2 does? Should cohort_curves have a rating band (D80)? Both before Z3-S3 fills it.
- One request slot: a long import blocks other sign-ins (45 s, then "try again"); exports run at the anonymous rate (D79). Decide before launch.
- Go 1.25 bump: pgx advisories (D79) and internal/labels/replay.go replayMu (D61, also needs a corentings/chess fix).
- Merging changes the parser and engine image tags (terraform.yml PARSER_PATHS, ENGINE_PATHS cover internal/ and go.mod), so an aws-apply run will wait for approval.
- Cancelling run-month, run-glue or run-spark never stops the AWS task (D68); run-month.sh does not refuse while zz-spark runs.
- Engine: month_billed_gb_s_recorded misses an earlier check's billing (dispatch.go recordedGBs); invokeOnce does not store a failed invocation's billing (D64); no test covers TLS in the image. AWS denies Glue CreateJob (case 179661965000557); Graviton waits for the provider (D52).
- Month parse: no resume (D50), bottleneck unmeasured (D49). Budget misses a slow burn (D38); /aws-glue/* logs have no retention. parquetout.go Commit swap window; parse.go writeStats; duplicate games in one input not removed; history/normalize.go fails on an unlisted Termination; CI spark jobs have no layer cache; test_task.py end-to-end takes about a minute; Pyright cannot resolve pyspark or pytest.
## Suggested next session
Z2-S4c (join engine labels, run the loss-type family; D54, D67) or Z3-S2 (event stream, Kafka, tracker on internal/tilt, Chess.com delay test), after Ryan's sign-in is recorded working.
