# Pending: z3-s03n-runbook (2026-12-24)

Stacked on z3-s03m-monitoring (#59), which holds #53, #57 and #58.

## Decision entry (needs a number)
## D? — 2026-12-24 — Going live: a script Ryan runs, which accepts only the expected bootstrap plan
Decision: scripts/live-prepare.sh (make live-prepare PROFILE=name), for Ryan's terminal only, checks main, applies infra/bootstrap only if every planned change is in infra/bootstrap/expected-live-changes.txt and Ryan types yes, writes the token key and database password over Terraform's placeholders through stdin, and runs `gh pr ready` on the open pull request from z3-s03o-switch-on. Done steps are skipped. scripts/live-check.sh looks at the site from outside. scripts/live-rebuild-check.sh starts the live containers from the definitions in Terraform's mocked test plan. docs/runbook.md covers what comes after.
Alternative: commands to copy from the pending notes; a GitHub workflow that writes the secrets; comparing the plan's text; definitions retyped into a compose file.
Why: the commands were spread over several files and their order matters. A workflow would need a role that can write secrets. The JSON plan names every address and action exactly. A second copy of the container settings would drift.
Tradeoff: the plan check compares addresses and actions, not the contents of the two policies; those are whatever is on main. A subset of the expected changes is accepted, so a partly applied bootstrap can finish. live-rebuild-check depends on the shape of `terraform test -verbose -json`.

## For CLAUDE.md (Commands)
make live-prepare PROFILE=<name> [DRY_RUN=1]   # Ryan's terminal only, never a session's
make live-check URL=https://<address>   # looks at the live site; signs nobody in
make live-rebuild-check   # the live containers and a restore from a copy of the repo, no AWS; about 5 minutes on the laptop

## For the switch-on session (branch z3-s03o-switch-on, opened as a draft)
- live-prepare.sh looks for exactly that branch name.
- It sets the default of live_host_enabled to true, gives the off runs in infra/main/tests `live_host_enabled = false`, and puts the live host's budget rows from docs/pending/ into docs/budget.md.

## For docs/STATUS.md
- Done: scripts/live-prepare.sh, live-check.sh, live-rebuild-check.sh, live_rebuild.py, infra/bootstrap/expected-live-changes.txt, internal/livescripts (tests), docs/runbook.md, three make targets.
- Deviations: (1) branched from z3-s03m-monitoring, not main. (2) The sign-in route is /auth/login, not /login. (3) live-check.sh takes --no-certificate for the localhost run. (4) live-prepare also stops when the salt or contact email is still the placeholder, when a secret's parameter does not exist yet (creating it would make Terraform's apply fail), and when the bootstrap state file is not in the clone. (5) live-rebuild-check builds only the image the live host runs (not engine or Spark), leaves out the daily backup task (it uploads to S3), and uses one bridge network with the site's port published, not the hand runs' network-less one. (6) CI was not watched: the launch prompt leaves that to the Build board.
- Checks: `GOFLAGS=-p=2 make check` exit 0; pytest 110 passed, 8 skipped. 289 `func Test` lines in *_test.go, TestMain left out (284 on the base branch). shellcheck (koalaman/shellcheck:stable) exit 0 on every script. `make live-rebuild-check` exit 0, run once. 7 deliberate breaks of live-prepare.sh each failed a test.
- Not verified: live-prepare has run only against fake aws, terraform and gh, live-check only against fake sites and the local containers. Not seen: the real AWS CLI reading `--value file:///dev/stdin` (read from its source), a real `terraform show -json` of the bootstrap plan, every command in docs/runbook.md, and what Terraform plans for a stopped instance.
- Open: nothing restores the data disk from its final snapshot. make live-rebuild-check is not run by CI.

## For METRICS.md
Nothing measured on the host.

## For docs/resume_log.md
No entry: tooling and docs; nothing runs on AWS yet.

## Merge of #59 and main (2026-12-24)
- Merged origin/z3-s03m-monitoring (f449dec), which already holds main. One conflict, the Makefile's .PHONY line: both sides kept.
- On the merged tree: `GOFLAGS=-p=2 make check` exit 0 (pytest 110 passed, 8 skipped); `make live-rebuild-check` exit 0 (certificate, redirect and strict-transport-security lines skipped on localhost).

## Merge of #59's branch, which holds origin/main (f795af6, Z4-S2), 2026-12-24
- Merged origin/z3-s03m-monitoring (d0269f1) without conflicts. origin/main was then already in the branch.
- On the merged tree: `GOFLAGS=-p=2 make check` exit 0 (pytest 110 passed, 8 skipped; some Go packages from the test cache); `GOFLAGS=-p=2 make live-rebuild-check` exit 0 (certificate, redirect and strict-transport-security lines skipped on localhost). 312 `func Test` lines, TestMain left out (307 on #59's branch).
- No load test was run here.
