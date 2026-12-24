# Pending: z3-s03l-backup (2026-12-24)

Builds on z3-s03k-public-address (#57) and z3-s03f-live-services (#53).

## Decision entry (needs a number)
## D? — 2026-12-24 — A daily dump of the live database, kept seven days, with a restore tested on every pull request
Decision: behind `live_host_enabled`, infra/main/live_backup.tf makes the bucket zz-backup-<account id> (not versioned, public access blocked, SSE-S3, TLS only, `force_destroy = false`, objects expire after 7 days) and EventBridge Scheduler starts one ECS task on the host daily at 10:00 UTC. Its first container (the postgres image) runs internal/backup/dump.sh, which writes `pg_dump --format=custom` and a `.tables` file (row count and order-independent checksum of every table) from one exported snapshot; the second (`zugzwang backup-upload`) uploads both with single PutObject requests, the dump last, checks the checksum S3 answers with, logs bytes and seconds and removes the local files. The task role may only `s3:PutObject` under `db/`. Objects are `db/<UTC time>-<schema version>.dump` and `.tables`. scripts/restore.sh restores, in one transaction, into a database with no users, runs `zugzwang restore-check`, then empties `stream_offsets` and `stream_rejects`. `make restore-drill` and internal/backup's tests run the same scripts.
Alternative: a prefix of the data bucket (versioned, so expired objects would live on); point-in-time recovery with WAL archiving; EBS snapshots; a cron job on the host; computing the checksums after the dump.
Why: nearly every row belongs to a player, so copies must expire on their own. One snapshot means a busy site cannot make a good dump look wrong. Kafka is on the same disk as Postgres: on a new, empty topic the tracker stops for good at the first stored offset. The follower fetches again from `follow_marks`, and scored games are skipped (D88), so clearing the offsets is safe also when Kafka survived.
Tradeoff: up to a day is lost. S3 removes an expired object at the first midnight UTC after it is 7 days old, so a copy lasts a little over 7 days. A restore brings back players who deleted their data after the dump was made. Nothing alerts when a backup fails. A single PutObject stops at 5 GB. Only the checksum of the upload is compared (it covers the size); reading the object back would need a read permission the role does not have.

## For docs/budget.md
**Add with the live host's rows before `live_host_enabled` is set to true.**

### Daily backup (infra/main live_backup.tf), not created while live_host_enabled is false
S3 prices are the ones already in docs/budget.md (read 2026-12-01, not re-read for Ohio). Scheduler's free amount read 2026-12-24 from https://aws.amazon.com/eventbridge/pricing/. The dump size is an assumption; nothing has been measured with real data.
| Resource | Stack | Unit price | Estimate |
| --- | --- | --- | --- |
| S3 bucket zz-backup-*, at most 8 dumps at a time (7 days, plus the time until S3 removes one) | main | $0.023 per GB-month | at an assumed 1 GB a dump: 8 x $0.023 = $0.19 a month; $0.00 while small |
| S3 PUTs, 2 a day | main | $0.005 per 1,000 | under $0.01 a month |
| EventBridge Scheduler schedule zz-live-backup, one start a day | main | first 14,000,000 invocations a month free | $0 |
| Task zz-live-backup on the live host; IAM roles; logs in /zz/live | main | the host's own price; IAM free; logs inside the /zz/live row | $0 |
| Download of one dump for a restore | main | inside AWS's 100 GB a month free (not re-read) | $0 |

## Runbook: restore the live database
Use this when the data disk or the database is lost. **Backups expire after about 7 days, also the good ones: restore within that time, or download the newest good `.dump` and `.tables` first.** Run from the repository root on the laptop, with admin credentials, Docker, Go and the AWS CLI with its Session Manager plugin.

1. Only if the disk is dead: in the EC2 console (us-east-2) terminate the instance `zz-live` and delete the volume `zz-live-data`. Then rerun the newest Terraform run on main (`gh run rerun <id>`) and approve. It makes a new disk and a new host with an empty database.
2. Stop the two programs that write:
```
for s in zz-live-site zz-live-tracker; do aws ecs update-service --region us-east-2 --cluster zz --service $s --desired-count 0 >/dev/null; done
```
3. In a second terminal, forward the host's Postgres to local port 15432 and leave it running:
```
ID=$(aws ec2 describe-instances --region us-east-2 --filters Name=tag:Name,Values=zz-live Name=instance-state-name,Values=running --query 'Reservations[0].Instances[0].InstanceId' --output text)
aws ssm start-session --region us-east-2 --target "$ID" --document-name AWS-StartPortForwardingSession --parameters '{"portNumber":["5432"],"localPortNumber":["15432"]}'
```
4. Find the newest backup made before the failure (a new, empty database may have been backed up since):
```
BUCKET=zz-backup-$(aws sts get-caller-identity --query Account --output text)
aws s3 ls s3://$BUCKET/db/
```
5. Restore it (put its name in place of NAME):
```
export PGPASSWORD=$(aws ssm get-parameter --region us-east-2 --name /zz/ZZ_POSTGRES_PASSWORD --with-decryption --query Parameter.Value --output text)
export ZZ_DATABASE_URL='postgres://zugzwang@127.0.0.1:15432/zugzwang?sslmode=disable'
scripts/restore.sh s3://$BUCKET/db/NAME.dump
unset PGPASSWORD
```
It ends with `restored and checked`. If it says the target has users, someone signed in before step 2: `DELETE FROM users` in that database (they sign in again), then run it again. If it says the database differs, do not start the site; try the backup before it, after emptying the database the same way.
6. Start them again:
```
for s in zz-live-site zz-live-tracker; do aws ecs update-service --region us-east-2 --cluster zz --service $s --desired-count 1 >/dev/null; done
```
A player who deleted their data after the backup was made is back. Nothing records who that was.

To see that last night's backup ran: `aws s3 ls` as in step 4, or the streams starting `backup/` in the log group `/zz/live`.

Turning `live_host_enabled` off again fails on the bucket while it holds backups: wait for them to expire, or empty it first.

## For CLAUDE.md
- Commands: `make restore-drill` — invented players, dumped as the backup task dumps them, restored into a second compose database and compared (CI runs it in the Go job).
- Commands: `scripts/restore.sh <file.dump | s3://bucket/db/name.dump>` — restores a backup into the userless database ZZ_DATABASE_URL names.
- `make check` now also needs Docker's host networking (internal/backup's tests).

## For docs/STATUS.md
- Done: internal/backup (dump.sh, checksum.sql, backup.go and tests), scripts/restore.sh and restore-drill.sh, cmd/zugzwang/backup.go (`backup-upload`, `restore-check`), s3sink.PutChecked (fakes3 checks checksums), ZZ_BACKUP_DIR and ZZ_BACKUP_BUCKET, infra/main/live_backup.tf and its test, `make restore-drill` and its CI step, one sentence on the About and profile pages.
- Deviations: (1) the upload is checked by the SHA-256 S3 returns, not by reading a size back, because the role may only put. (2) restore.sh also empties stream_offsets and stream_rejects. (3) The pages say "about 7 days". (4) CI's shellcheck now covers scripts/*.sh and dump.sh. (5) CI was not watched: the launch prompt leaves that to the Build board.
- Not verified: nothing has run on AWS. Not seen for real: the scheduler starting the task under the workload boundary; the upload container getting its task role on the host's network (AWS's page on task roles asks for extra agent settings only on images other than the ECS-optimized one, which this host uses); S3 answering with the checksum; the dump fitting in the host's free memory; the runbook.
- Open: nothing alerts when a backup fails or stops running. A restore brings deleted players back. A program taken over on the host gets the task role while a backup runs and could overwrite a backup whose name it knows.

## For METRICS.md
Nothing measured on real data.

## For docs/resume_log.md
No entry: nothing runs on AWS yet.
