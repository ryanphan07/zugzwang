# Runbook: the live site

For Ryan's own terminal; a session never runs these. Run from the repository root. Every block assumes these two lines ran first in the same terminal (`ID` stays empty until the host exists):
```
export AWS_PROFILE=<your admin profile> AWS_REGION=us-east-2
ID=$(aws ec2 describe-instances --filters Name=tag:Name,Values=zz-live Name=instance-state-name,Values=running,stopped --query 'Reservations[].Instances[].InstanceId' --output text)
```
Needed once: Terraform 1.17.2, the AWS CLI with its [Session Manager plugin](https://docs.aws.amazon.com/systems-manager/latest/userguide/session-manager-working-with-install-plugin.html), `gh` signed in, Docker, Go. The go-live run worked on 2026-12-27; the other commands here have not been tried on AWS. `make live-rebuild-check` shows what can be shown without AWS.

## Go live

1. Merge the live host's pull requests (#53, #57, #58, #59 and this runbook's) and approve the Terraform run on main. It creates the two secrets as placeholders and costs nothing.
2. `git switch main && git pull --ff-only`
3. `make live-prepare PROFILE=$AWS_PROFILE DRY_RUN=1` to see every step, then without `DRY_RUN=1`. It applies `infra/bootstrap` after you type `yes`, stores the two secrets, and takes the switch-on pull request out of draft.
4. Merge that pull request and approve its run. **Costs start here.** It may take over 15 minutes. The run ends by checking the site, and its summary shows the address.
5. Click **Confirm subscription** in the mail from AWS. No alarm arrives before that.
6. Open the address and sign in yourself. To check the site again:
```
make live-check URL=https://$(aws cloudfront list-distributions --query "DistributionList.Items[?Comment=='zz-live'].DomainName" --output text)
```
If the run fails at the CloudFront distribution, AWS may want to verify the account first: open a support case, then `gh run rerun <id>`. If CloudFront cannot reach the host, the VPC origin in a public subnet (never tried) is the first suspect.

## The check after a deploy failed

While the host is on, every Terraform run on main ends with "Check the live site": it waits up to 15 minutes for `/healthz`, then runs `scripts/live-check.sh`. Red there means Terraform applied, but the site is not right; the resources exist and are billed. The run's summary has the address and the lines that failed.

- Nothing answered: see whether the four services run (`aws ecs describe-services --cluster zz --services zz-live-site zz-live-postgres zz-live-kafka zz-live-tracker`), then read the `live/site` log ("Look at it"). If the services run, see the CloudFront note under "Go live".
- Some lines say FAIL: run `make live-check URL=<address>` again. If they still fail, go back ("A new version, and going back").

Once fixed, `gh run rerun <id> --failed` and approve.

## Look at it

Dashboard: leave this running and open http://localhost:3000 (Prometheus is 9090, Alertmanager 9095):
```
aws ssm start-session --target "$ID" --document-name AWS-StartPortForwardingSession --parameters '{"portNumber":["3000"],"localPortNumber":["3000"]}'
```
Logs (replace `live/site` with `live/tracker`, `live/postgres`, `live/kafka`, `monitoring/` or `backup/`):
```
aws logs tail /zz/live --since 1h --follow --log-stream-name-prefix live/site
```
A shell on the host, and then its containers:
```
aws ssm start-session --target "$ID"
sudo docker ps -a
```

## Read the live numbers
`make live-numbers PROFILE=$AWS_PROFILE` prints METRICS.md rows and saves them to data/live-numbers/<date>.md (git-ignored). `scripts/live-numbers.sh <profile> <days>` asks for another period than 30 days; Prometheus keeps 30 (D133). If the command fails, use the port forward under "Look at it" (9090).

## A new version, and going back

A new version is a merge to main: approve the Terraform run. The site is down for the moment its task restarts.

To go back, revert the merge. `pr-guard` turns red if the reverted change had added tests; it is not a required check, so you can merge all the same. A database migration stays applied, so check that the old code can live with it.
```
git switch main && git pull --ff-only
git log --merges --oneline -5
git switch -c qt-rollback
git revert -m 1 --no-edit <merge commit>
git push -u origin qt-rollback
gh pr create --fill
```
Merge it and approve the run. To bring the change back later, revert the revert.

## Restore the database

Use this when the data disk or the database is lost. **Backups expire after about 7 days, also the good ones:** restore in time, or download the newest good `.dump` and `.tables` first.

1. Only if the disk is dead: in the EC2 console terminate the instance `zz-live` and delete the volume `zz-live-data`, then rerun the newest Terraform run on main (`gh run list --workflow terraform.yml --branch main --limit 3`, `gh run rerun <id>`) and approve. Set `ID` again.
2. Stop the two programs that write:
```
for s in zz-live-site zz-live-tracker; do aws ecs update-service --cluster zz --service $s --desired-count 0 >/dev/null; done
```
3. In a second terminal (with the two lines from the top), leave this running:
```
aws ssm start-session --target "$ID" --document-name AWS-StartPortForwardingSession --parameters '{"portNumber":["5432"],"localPortNumber":["15432"]}'
```
4. Pick the newest backup made before the failure (an empty database may have been backed up since):
```
BUCKET=zz-backup-$(aws sts get-caller-identity --query Account --output text)
aws s3 ls s3://$BUCKET/db/
```
5. Restore it, with its name in place of NAME:
```
export PGPASSWORD=$(aws ssm get-parameter --name /zz/ZZ_POSTGRES_PASSWORD --with-decryption --query Parameter.Value --output text)
ZZ_DATABASE_URL='postgres://zugzwang@127.0.0.1:15432/zugzwang?sslmode=disable' scripts/restore.sh s3://$BUCKET/db/NAME.dump
unset PGPASSWORD
```
It ends with `restored and checked`. If it says the target has users, someone signed in before step 2: delete them in that database (`DELETE FROM users`; they sign in again) and run it again. If it says the database differs, do not start the site; empty the database the same way and try the backup before.

6. Start them: the command of step 2 with `--desired-count 1`.

A player who deleted their data after the backup was made is back, and nothing records who. To see that last night's backup ran: `aws s3 ls` as in step 4. To make one now: `aws ecs run-task --cluster zz --task-definition zz-live-backup --launch-type EC2`.

## The disk is full

In a shell on the host, see which disk and what fills it. `/data` holds Postgres, Kafka and Prometheus; `/` holds images and swap.
```
df -h / /data
sudo du -xsh /data/*
sudo docker system df
```
- `/` is full: `sudo docker image prune -af` removes images nothing runs.
- `/data` is full: make the volume bigger. In a pull request, raise `size` of `aws_ebs_volume.live_data` in `infra/main/host.tf` and the number in `tests/live_host.tftest.hcl`; merge, approve, then on the host `sudo xfs_growfs /data`. A volume cannot shrink, and each GB costs $0.08 a month.

## A secret has to change

A program reads its secrets when it starts. After any change below:
```
for s in zz-live-site zz-live-tracker; do aws ecs update-service --cluster zz --service $s --force-new-deployment >/dev/null; done
```
- **Token key** (everyone has to sign in again): `openssl rand -base64 32 | tr -d '\n' | aws ssm put-parameter --name /zz/ZZ_TOKEN_KEY --type SecureString --overwrite --value file:///dev/stdin`
  After a rebuild with a new token key, stored tokens cannot be opened: following turns off for each followed player, their session page asks them to sign in again, and "delete my data" tells them to remove Zugzwang's access on lichess.org themselves.
- **Database password.** Postgres keeps its own copy, so change both. With the port forward of restore step 3 running:
```
export PGPASSWORD=$(aws ssm get-parameter --name /zz/ZZ_POSTGRES_PASSWORD --with-decryption --query Parameter.Value --output text)
NEW=$(openssl rand -hex 32)
printf "ALTER ROLE zugzwang PASSWORD '%s';\n" "$NEW" | docker run --rm -i --network host -e PGPASSWORD postgres:17 psql -v ON_ERROR_STOP=1 -h 127.0.0.1 -p 15432 -U zugzwang zugzwang && printf %s "$NEW" | aws ssm put-parameter --name /zz/ZZ_POSTGRES_PASSWORD --type SecureString --overwrite --value file:///dev/stdin
unset NEW PGPASSWORD
```
- **Contact email:** type it after the first command, press Enter.
```
read -rs V
printf %s "$V" | aws ssm put-parameter --name /zz/ZZ_CONTACT_EMAIL --type SecureString --overwrite --value file:///dev/stdin; unset V
```
- **Player salt:** do not change it. Player keys in stored data are made from it. To set it the first time, use the contact email's commands with `/zz/ZZ_PLAYER_SALT`.
- **Alarm address:** `gh secret set ZZ_ALARM_EMAIL`, rerun the newest Terraform run, approve, confirm the new mail.
- **Your AWS access key:** deactivate it in the IAM console and make a new one.

## Lichess refuses us

Signs: sign-ins or imports fail, the session page stops moving. Look:
```
aws logs tail /zz/live --since 6h --log-stream-name-prefix live/site | grep -Ei '429|rate limit|token refused|follow interrupted|import failed|sign-in failed'
```
- A 429 (too many requests): the site already waits 60 seconds before its next request. Do nothing but watch; do not restart it, which forgets the wait.
- One `token refused`: that player withdrew the permission; following is off for them. Nothing to do.
- Every request refused: stop all calls with `aws ecs update-service --cluster zz --service zz-live-site --desired-count 0`, check that `/zz/ZZ_CONTACT_EMAIL` is an address you read, and ask Lichess (lichess.org/contact) before starting again with `--desired-count 1`. The next Terraform apply that changes the service also starts it.

## Alarms

Each comes by email from `zz-live-alarms`, except a failed `uptime` run, which GitHub mails.

| Alarm | Means | Do first |
| --- | --- | --- |
| zz-live-host-gone | the machine fails its check or is silent | EC2 console: instance state and status checks; reboot it |
| SiteDown | Prometheus cannot reach the site | read the `live/site` log |
| failed `uptime` run | from outside, the site did not answer on two tries | read the run (`gh run list --workflow uptime.yml`), then the SiteDown row |
| SiteErrors | over 5 % of requests fail | dashboard for the page, then `level=ERROR` in the site log |
| NobodyFollowed | players want to be followed and no Lichess connection is open for 10 minutes | search the site log for `follow interrupted` and `follower not running` |
| ImportsStuck | no import progress for 15 minutes | search the site log for `import`; a restart queues them again |
| TrackerDown | Prometheus cannot reach the tracker | read the `live/tracker` log |
| TrackerLagUnknown | lag not measured for a minute | tracker log `consumer lag sample missed`; are Postgres and Kafka up? |
| TrackerStuck | messages wait, none applied | tracker log `tracker interrupted` names the error |
| TrackerRejects | a message was rejected | the query below |
| NoBackup, NoBackupRecorded | no backup for 26 hours | read the `backup/` log; run one by hand (above) |
| DiskAlmostFull | a disk over 80 % | "The disk is full" |
| MemoryAlmostFull | under 10 % memory free | dashboard, then `sudo docker stats --no-stream` on the host |
| HostNumbersMissing | disk, memory and backup alarms are blind | `sudo docker ps -a` on the host: node-exporter |
| AWS Budgets mail | spending passed a share of the credits | Cost Explorer; switch off if unexplained |

The rejected messages, in a shell on the host:
```
sudo docker exec $(sudo docker ps -qf label=com.amazonaws.ecs.container-name=postgres) psql -U zugzwang -c 'SELECT rejected_at, reason FROM stream_rejects ORDER BY rejected_at DESC LIMIT 10'
```
Nothing watches Prometheus or Alertmanager themselves: if the dashboard is dead, no mail says so.

The `uptime` workflow looks at the site from outside about once an hour. GitHub starts scheduled runs late and sometimes skips one, so it is not a continuous measurement: a short outage between two runs goes unseen. GitHub turns a public repository's schedules off after 60 days without activity; `gh workflow enable uptime.yml` turns it on again.

- To see that mail arrives: `aws sns publish --region us-east-2 --topic-arn arn:aws:sns:us-east-2:$(aws sts get-caller-identity --query Account --output text):zz-live-alarms --subject test --message test`
- To silence an alarm during planned work, forward 9095 and use Alertmanager's page.
- The first apply may send one zz-live-host-gone alarm and its OK, before the new instance has reported.

## Switch it off

Run `gh workflow disable uptime.yml` first, or each hourly check fails and mails you. After starting again, run `gh workflow enable uptime.yml`.

**For a night.** Saves the machine and its public address ($0.0258 an hour together); the disks are still billed. The site shows an error page, one host-gone alarm arrives, and no backup runs.
```
aws ec2 stop-instances --instance-ids "$ID"
aws ec2 start-instances --instance-ids "$ID"
```
Start it before you approve any Terraform run: with the machine stopped, the plan may want to replace it (not tested).

**For good.** This deletes the host, the database disk, every backup, the logs, the site's address, the alarms and the schedule. It keeps the secrets, the images, the month's data and one final snapshot of the database disk. Players' data is gone unless you download a backup first (restore step 4, then `aws s3 cp`), and delete that copy when you are done: it is personal data.

1. A pull request sets `live_host_enabled` back to `default = false` (revert the switch-on merge as under "going back").
2. Empty the backup bucket, or the run fails on it: `aws s3 rm s3://zz-backup-$(aws sts get-caller-identity --query Account --output text) --recursive`
3. Merge and approve.
4. The snapshot costs money until deleted:
```
aws ec2 describe-snapshots --owner-ids self --query 'Snapshots[].[SnapshotId,StartTime,VolumeSize,Description]' --output table
aws ec2 delete-snapshot --snapshot-id <id>
```

## What it costs

Estimates from AWS's list prices, not measured; the rows are in `docs/budget.md`.

| While on | A month |
| --- | --- |
| Host: t3.small, two disks, a public address, logs | at most $23.36 |
| Daily backups (at an assumed 1 GB each) | about $0.20 |
| One CloudWatch alarm | $0.10 |
| CloudFront, inside its free amounts | $0 |

About $24 a month, paid from the free plan's credits. **The account closes when the credits run out**, and month runs of Spark spend the same credits. Watch the balance in the Billing console.
