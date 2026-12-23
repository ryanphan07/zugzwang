# Pending documents: z4-s01b-site-load

A later session folds this into STATUS.md, decisions.md and resume_log.md.

## For docs/STATUS.md

### Done (Z4-S1b, 2026-12-23)
- internal/siteload: Seed fills a throwaway database with synthetic players; cmd/siteseed prints their session cookie values.
- loadtest/site/: run.sh, compose.yaml, Dockerfile, site.js. `bash loadtest/site/run.sh` load-tests GET /profile and saves a table under data/siteload/.
- This goes past the current phase (Z3), as the brief says: the tool only. The measured run belongs to Z4.

### Deviations from brief
- The run also does `VACUUM ANALYZE` after seeding, so planner statistics do not arrive in the middle of a rate.
- The compose network is internal (no internet access) and k6 runs with --no-usage-report.
- Removal runs under setsid: without it a second Ctrl+C stopped `docker compose down` and left images behind.

### Checks
- `make check`: exit 0 (2026-12-23); ruff pass; pytest 98 passed, 1 skipped; Go tests pass with the two new ones in internal/siteload on Postgres; holdout-test.sh skipped its gate and chain parts (no jq here).
- `bash -n` and shellcheck pass on loadtest/site/run.sh. By hand: a short run, a wrong page text (exit 1), a site that never answers (exit 1), and Ctrl+C once or repeatedly while building, seeding and running (no container, network, image or volume left).
- CI runs none of run.sh, compose.yaml or site.js; only the Go code is tested there.

### Not verified
- Numbers from this laptop are a smoke run: k6 and other projects share it. The real figures need the AWS host.

### Open issues
- Add `make site-load` once the open PRs that change the Makefile have merged.
- loadtest/site/site.js: each rate has as many virtual users as its requests per second (at most 1000), so once the site is saturated the latency levels off near one second and the dropped-iterations column carries the signal.
- README.md does not mention the tool (open PRs change that file).
- The targets for the Z4 load test are Ryan's to set; the tool gives no verdict.

## For docs/decisions.md

## D? — 2026-12-23 — Site load test: k6 in containers, fixed CPU limits, open arrival rate
Decision: k6 (grafana/k6:1.4.2) runs from its container against the site and Postgres in containers, in a compose project of its own with no host ports and no named volume. Site 1 CPU and 256 MB with GOMAXPROCS=1 and pool_max_conns=4, Postgres 1 CPU and 512 MB, k6 unlimited. One constant-arrival-rate scenario per rate, one after the other; every request is GET /profile as a random synthetic player. No targets and no verdict: a run fails only if it cannot measure.
Alternative: a Go load client; k6 on the host against `make serve`; a fixed number of virtual users.
Why: a Go client is more code to defend; a run against `make serve` measures the laptop; fixed users slow down with the site and hide growing latency.
Tradeoff: k6 shares the laptop with the site, so high rates are a lower bound, and the real numbers need the AWS host.

## For docs/resume_log.md

## 2026-12-23 — z4-s01b-site-load
**Built:** one command starts the site and a throwaway Postgres in containers, seeds synthetic players, raises the request rate with k6, prints latency and errors per rate and removes what it started.
**How:** Go, pgx, PostgreSQL, Docker Compose with CPU and memory limits, k6 constant-arrival-rate scenarios, Bash.
**Measured:** none
**Unverified:** a measured run on the AWS host; no targets are set.
