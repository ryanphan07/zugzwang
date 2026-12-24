# Pending: z3-s03o-switch-on (2026-12-24)

Stacked on z3-s03n-runbook (#60), which holds #53, #57, #58 and #59.

## Decision entry (needs a number)
## D? — 2026-12-24 — The live host is on, and every apply ends by checking the site from outside
Decision: `live_host_enabled` defaults to true in infra/main/host.tf. After `terraform apply`, the apply job runs scripts/live-after-apply.sh: with no `live_site_url` output it does nothing; otherwise it waits up to 15 minutes for /healthz, runs scripts/live-check.sh, writes the address to the job summary and fails the job, naming a runbook section, if either fails.
Alternative: a repository variable or a tfvars file for the switch; a check run by hand only; a separate scheduled workflow.
Why: the default is the one place the project keeps such switches, so CI's plan and apply see the same value. A green run then means the site answers, not only that AWS accepted the resources. The check runs on every apply while the host is on, so a deploy that breaks the site turns its run red.
Tradeoff: a red run here leaves the resources in place and billed. The check signs nobody in, so it cannot see a broken sign-in past the redirect. Host costs start at the merge's approved apply.

## For CLAUDE.md
- "Current phase": the live host is switched on by default once this is merged.

## For docs/STATUS.md
- Done: infra/main/host.tf (default true); infra/main/tests (the off runs set the switch false, live_host's "on" run tests the default); scripts/live-rebuild-check.sh (cuts the test file at its first run, not at a comment that is gone); scripts/live-after-apply.sh and internal/livescripts/after_test.go (new); terraform.yml's apply job; docs/budget.md (live host rows); docs/runbook.md.
- Deviations: (1) branched from z3-s03n-runbook, not main. (2) The PR's resource list comes from two mocked `terraform test` plans (switch on minus switch off), not from CI's plan, which the launch prompt leaves to the Build board. (3) live-prepare.sh already takes this branch's draft out of draft, with a test, so it is unchanged.
- Checks: `make check` exit 0 (Spark: 110 passed, 8 skipped); `terraform test` 13 passed, 0 failed; `terraform fmt -check` and actionlint clean.
- Not verified: CI's real plan on the PR; the check step on a real apply.
- Open issue: infra/bootstrap/README.md:51 still says `live_host_enabled` is off; left, because the brief changes nothing else in infra.

## For METRICS.md
Nothing measured.

## For docs/resume_log.md
No entry: nothing runs on AWS until Ryan merges and approves.
