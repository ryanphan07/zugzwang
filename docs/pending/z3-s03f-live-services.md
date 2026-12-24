# Pending: z3-s03f-live-services (2026-12-24)

## Decision entry (needs a number)
## D? — 2026-12-24 — The live services: four ECS services on the host's network, listening on 127.0.0.1 only
Decision: infra/main/live_services.tf describes zz-live-postgres, zz-live-kafka, zz-live-site and zz-live-tracker behind `live_host_enabled`, each an ECS service with one task, launch type EC2, minimum healthy 0 %, maximum 100 % and zone rebalancing off. Tasks use host networking and every program listens on 127.0.0.1 only. Declared port mappings publish nothing there; they make ECS hold the port until the old task has stopped. Every container has a soft and a hard memory limit, with swap left at Docker's default. One execution role, zz-live-exec, pulls zz-parser, writes to /zz/live and reads four SSM parameters; there are no task roles. The Postgres password is one parameter, given to Postgres as POSTGRES_PASSWORD and to the Go programs as PGPASSWORD, so ZZ_DATABASE_URL is plain text. Postgres exits while the password is the placeholder. Kafka's JMX agent is kept off, because by default it opens a random port on every address. The apply job pushes the parser image before the full plan.
Alternative: one task with all containers; Docker's bridge network with addresses between containers; a script that waits for Postgres; systemd units or docker compose on the host.
Why: a crash or a deploy of one service leaves the others running, and ECS restarts it with no code here. The tracker's metrics page is bound to 127.0.0.1 by design, and Kafka and Postgres need no address reachable from outside. The site and the tracker exit when Postgres is not up, and ECS starts them again, which is the start order.
Tradeoff: the metadata hop limit of 1 protects the instance's credentials only behind Docker's bridge. On the host network a program taken over in a container can reach them: they can pull zz images, write to one log group and act as this host's ECS agent, which receives the credentials of zz-live-exec and so the four secrets. Processes on the host also share 127.0.0.1, so Kafka, which has no password, is open to all of them. A deploy is a short outage of that service. The memory limits are starting values that nobody has measured on the host.

## Switching on (for a later session and Ryan)
Everything runs from the repository root, in us-east-2, with Ryan's admin credentials in the environment.
1. Apply #47's bootstrap change (infra/bootstrap/README.md, "Before the live host"): `terraform -chdir=infra/bootstrap apply`; expect 0 to add, 2 to change, 0 to destroy, otherwise answer `no`.
2. Put the rows from docs/pending/z3-s03b-live-host.md ("For docs/budget.md") into docs/budget.md. The services add no cost of their own.
3. After this PR is merged and applied, set both secrets once:
```
aws ssm put-parameter --region us-east-2 --name /zz/ZZ_TOKEN_KEY --type SecureString --overwrite --value "$(openssl rand -base64 32)"
aws ssm put-parameter --region us-east-2 --name /zz/ZZ_POSTGRES_PASSWORD --type SecureString --overwrite --value "$(openssl rand -hex 32)"
```
   /zz/ZZ_PLAYER_SALT and /zz/ZZ_CONTACT_EMAIL must hold real values too; the month parse already needs them.
4. A PR sets `default = true` for `live_host_enabled` in infra/main/host.tf. Both `off_by_default` test runs rely on the default, so that PR gives each `variables { live_host_enabled = false }`. Ryan merges and approves aws-apply. Hourly costs start here.
5. Open the site (needs the AWS CLI's Session Manager plugin), then go to http://localhost:8080:
```
ID=$(aws ec2 describe-instances --region us-east-2 --filters Name=tag:Name,Values=zz-live Name=instance-state-name,Values=running --query 'Reservations[0].Instances[0].InstanceId' --output text)
aws ssm start-session --region us-east-2 --target "$ID" --document-name AWS-StartPortForwardingSession --parameters '{"portNumber":["8080"],"localPortNumber":["8080"]}'
```
- ECS reads a secret only when a task starts. After changing one: `aws ecs update-service --region us-east-2 --cluster zz --service zz-live-site --force-new-deployment`, and the same for zz-live-tracker if it uses that secret.
- Postgres reads the password only when the database is first created. Changing the parameter later does not change the database: `ALTER ROLE zugzwang PASSWORD ...` must be run in it as well, then new deployments of the site and the tracker.
- A changed token key makes the stored Lichess tokens and cookies unreadable; players sign in again (read from how the key is used, not tested).

## Run by hand on the laptop, 2026-12-24
Container settings were read from `terraform test`'s plan, not retyped: images, commands, environment, users, memory limits, stop timeouts and health commands. The differences: throwaway secrets, the parser image built locally, health checks every 2 s instead of 10, a holder container with `--network none` as the shared namespace, and data directories under /tmp owned by root.
- Password `change-me`: Postgres exited 1 with the message naming the parameter, and its directory stayed empty.
- Site and tracker before Postgres: both exited 1 with "connection refused"; started again after it, both ran.
- Postgres refused a wrong password on 127.0.0.1 and accepted the right one. /about answered 200; the tracker's /metrics answered.
- Postgres and Kafka were killed with SIGKILL and replaced by new containers on the same directories: the row, the topic and a message in it were still there. The site and the tracker kept running through it, and the tracker rejoined its group.
- Found: Kafka's start script turns on Java's management agent, which listened on a random port on every address. `KAFKA_JMX_OPTS` now keeps it off. Kafka alone was run again after that change (start, topic, kill, new container): only 9092 and 9093 listened, both on 127.0.0.1, and the topic was still there. The other three were not run again; their definitions did not change.
- Stop: the site, the tracker and Postgres exited 0 and Kafka 143 (its normal exit on SIGTERM), all well inside their timeouts.
- `docker stats` at rest, a laptop value and not a result for the host: Postgres 53 MiB, Kafka 360 MiB (301 MiB in the second run), site 6 MiB, tracker 9 MiB. Kafka took 24 to 42 s to become healthy on a laptop with other work running.
- Everything was removed afterwards by name.

## For CLAUDE.md
- Nothing new; the `terraform test` line in docs/pending/z3-s03b-live-host.md covers these tests too.

## For docs/STATUS.md
- Done: infra/main/live_services.tf and tests/live_services.tftest.hcl (new); infra/main/host.tf (comments only); terraform.yml's apply job pushes the parser image before the full plan.
- Deviations: port mappings were added, because AWS's API reference counts only running and pending tasks towards the maximum, so a task that is still stopping might not block the new one. `KAFKA_CONTROLLER_QUORUM_VOTERS` says 127.0.0.1 instead of localhost, to match the listener. `KAFKA_JMX_OPTS` was added (see above). CI was not watched: the launch prompt leaves that to the Build board.
- Checks: `GOFLAGS=-p=2 make check` exit 0, pytest 110 passed and 8 skipped; `terraform test` 4 runs passed, #47's 2 unchanged; fmt and validate pass; actionlint 1.7.7 exit 0 on terraform.yml. No Go or Python test added.
- Not verified: nothing has run on AWS. Not seen for real: ECS placing the four services on the host, the execution role under the boundary, the port reservation during a deploy, the port forward, and whether everything fits in 2 GB plus swap.
- Open: ECS slows its restarts down when a task keeps failing to start, so after a long Postgres outage the site and the tracker may come back late (from AWS's documentation as remembered, not checked or tested).
- Open: Postgres and Kafka are pulled from Docker Hub by digest, so security updates need a new digest in live_services.tf.

## For METRICS.md
Nothing measured on the host; the laptop values above are not results.

## For docs/resume_log.md
No entry: nothing runs on AWS yet.
