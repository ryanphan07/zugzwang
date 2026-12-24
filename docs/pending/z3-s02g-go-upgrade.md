# Pending: z3-s02g-go-upgrade (2026-12-23)

## Decision entry (needs a number)
## D? — 2026-12-23 — Go 1.27.5, patched modules and a weekly vulnerability scan
Decision: go.mod and the three images use Go 1.27.5. pgx v5.13.0, klauspost/compress v1.21.0, x/crypto v0.62.0, x/text v0.45.0, brotli v1.3.0, and what `go mod tidy` selects. parquet-go, franz-go, kadm, corentings/chess, x/oauth2, the AWS SDK and lz4 stay. .github/workflows/vuln.yml runs govulncheck v1.11.0 weekly, by hand, and on PRs that change go.mod, go.sum or the workflow. Supersedes the Go 1.24 parts of D61 and D79; the replay lock stays. parquetout sets `created_by` from a constant, so fixtures do not depend on the Go release. The tracker's supervisor treats `pgconn.ErrConnClosed` as temporary.
Alternative: Go 1.26, which loses support sooner; staying on 1.24, which gets no fixes; scanning in ci.yml, which lets a new advisory block an unrelated PR.
Why: the Go team fixes only the two newest releases, and 1.26 leaves support when 1.28 ships. A new attempt of the tracker starts at the offsets in Postgres, so retrying after a connection died mid-statement is safe even if the statement reached the server.
Tradeoff: Go needs a bump about twice a year, and an advisory with no fix yet turns the weekly run red.

## For CLAUDE.md
- Stack line: "Go 1.24" should read "Go 1.27".

## For docs/STATUS.md
- Done: Go and module upgrade, weekly scan, created_by and toolchain tests, supervisor fix.
- Resolved: "Go 1.25 bump: pgx advisories (D79)". Still open: newer franz-go; replayMu (D61).
- Deviation: the brief's versions broke two tracker outage tests, which its trial did not run (Kafka tests skipped). pgx 5.13 marks a connection closed mid-statement as not safe to retry, so the supervisor exited on an outage; fixed in internal/stream/supervise.go with a test case. pgx 5.11 reads URLs as libpq does, so the test's `application_name` lost its space.
- Note: since pgx 5.11, `+` in a ZZ_DATABASE_URL query value is a literal plus, not a space; a `#` or bare IPv6 address is read differently too. The repo's own URLs are unaffected.
- Note: on a laptop with Go 1.24 first on PATH, `go run …govulncheck@v1.11.0` builds the scanner with Go 1.26 and fails to load the tree. Put `$(go env GOROOT)/bin` first on PATH (run inside the repo).
- Not verified: the weekly and by-hand triggers of vuln.yml (they need main); the AWS images and runs on Go 1.27.5; load and runtime numbers in METRICS.md were taken on Go 1.24 and were not measured again (Go 1.25 and 1.26 changed GOMAXPROCS defaults and the garbage collector).
- Checks: `GOFLAGS=-p=2 make check` exit 0, pytest 110 passed and 8 skipped; `make engine-check` exit 0; the three images built. Test functions: 218, 215 on origin/main.

## For METRICS.md (commit 139bc6f)
| metric | value | date | how measured | commit |
|---|---|---|---|---|
| Reachable Go vulnerabilities before the upgrade (origin/main c62dc8c, Go 1.24.7) | 56 | 2026-12-23 | `govulncheck` v1.11.0 `./...`, the tree's own Go first on PATH | c62dc8c |
| Reachable Go vulnerabilities after the upgrade (Go 1.27.5) | 0 | 2026-12-23 | the same command | 139bc6f |

## For docs/resume_log.md
## 2026-12-23 — z3-s02g-go-upgrade
**Built:** the site and tools build with Go 1.27.5 and patched modules, and CI scans for reachable vulnerabilities every week.
**How:** Go modules, Docker, GitHub Actions, govulncheck; a fix to the tracker supervisor's error classification for a pgx behavior change.
**Measured:** METRICS.md rows of 2026-12-23, reachable Go vulnerabilities before and after.
**Unverified:** the scheduled run and the AWS images on the new Go.
