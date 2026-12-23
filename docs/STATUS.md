# Status
Last session: 2026-12-23, PR #34 review fixes, branch z2-s06b-findings-wording
## Phase & state
Z2 is done and its findings are reworded (D83): nothing is confirmed, and the page no longer says that tilt is absent. Z3 has started, local only (sign-in works with Lichess; a real Chess.com import is pending).
Z1: done (PRs #1, #3, #5). Chess.com OAuth: denied 2026-12-05, D78 is the fallback
Z2: S1 [x] S2 [x] S3 [Glue blocked, D57] S3b [x] S3c [x] S4a [x] S4b [x] S4c [x] S5 [x] S6 [x] S6b [x]
Z3: S1 sign-in and profiles [x] (Chess.com import pending)  S2 stream, tracker, nudges, Chess.com delay test [ ]  S3 deploy, cohort curves [ ]
## Done this session
- METRICS.md: 28 rows "Simulation, not data:", copied by script from a rerun of the full report; docs/findings.md names them.
- docs/decisions.md D83; docs/resume_log.md entry; CLAUDE.md simulation command; this file. docs/pending/z2-s06b-findings-wording.md removed.
- Resolved: the question about the headline "most tilt is variance" (D83).
## Deviations from brief
- Review item 1: the simulation numbers stay on the page, now backed by METRICS.md rows, instead of being removed.
- Review item 2 not done: brief Z2-S6b asks for thousands separators; the digits equal the METRICS.md values.
- Review item 4: the new headline stays (brief Z2-S6b); D83 records it. docs/analysis-plan.md is unchanged.
## Checks
- `make check`: exit 0; ruff pass; pytest 99 passed, 2 skipped (6m44s); Go tests pass; holdout-test.sh skipped its gate and chain parts (no jq here).
- Full simulation report: 1 passed (8m23s); its values equal the previous session's.
- Script check: every number in docs/findings.md is in METRICS.md once thousands separators are ignored.
## Not verified
- Ryan reads docs/findings.md and decides on the exploratory section; merging approves D83.
- A real Chess.com import and per-site retry; an HTTP/2 INTERNAL_ERROR reset; /api/stream/event with challenge:read alone (D79).
- Ryan confirms the ryan-admin access key is inactive (`aws iam list-access-keys --user-name ryan-admin`).
## Open issues and questions
- Planning: should the live tool become a session coach (docs/analysis-plan.md, "If H1 and H2 fail")? docs/plan.md's Z3 text is unchanged; the live nudge threshold entry is unwritten.
- Planning: internal/tilt/profile.go:38 shows mean residuals with no baseline, so rating lag likely flatters games after losses (read, not simulated). The nudge threshold and cohort curves use the same residuals. Decide before Z3-S3.
- The number of evaluated games after a plain loss is not recorded (D75), so the page gives sampled plain losses only.
- Planning: gap cells only after a loss? A rating band on cohort_curves (D80)? Both before Z3-S3. loss_type_family.json has no games and players per group (D75).
- One request slot: a long import blocks other sign-ins; anonymous export rate (D79). Go 1.25 bump: pgx advisories (D79); internal/labels/replay.go replayMu (D61).
- internal/enginerun/dispatch.go recordedGBs misses an earlier check's billing; invokeOnce stores no failed invocation's billing (D64); no TLS test in the engine image. AWS denies Glue CreateJob (case 179661965000557); Graviton waits for the provider (D52).
- Cancelling a run workflow never stops the AWS task (D68); run-month.sh run does not refuse while zz-spark runs. Month parse: no resume (D50), bottleneck unmeasured (D49). Budget misses a slow burn (D38); /aws-glue/* logs have no retention.
- parquetout.go Commit swap window; parse.go writeStats; duplicate games in one input kept; history/normalize.go fails on an unlisted Termination; CI spark jobs have no layer cache; Pyright cannot resolve pyspark or pytest.
## Suggested next session
Planning decides how the live tool handles the bias; then Z3-S3.
