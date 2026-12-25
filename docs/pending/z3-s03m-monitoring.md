# Pending: z3-s03m-monitoring (2026-12-24)

Stacked on z3-s03l-backup (#58), which holds #57 and #53. Where they disagree, this file is newer.

## Decision entries (need numbers)
## D? — 2026-12-24 — Monitoring on the live host: four more services, configured from files passed as environment variables
Decision: infra/main/live_monitoring.tf runs zz-live-prometheus, zz-live-grafana, zz-live-alertmanager and zz-live-node-exporter behind `live_host_enabled`, each an ECS service of one task on the host's network, listening on 127.0.0.1 only. The files of monitoring/ are read by Terraform into environment variables, and each container writes them to /tmp before it starts its program. Prometheus keeps 7 days and at most 850 MB under /data/prometheus. Grafana is 12.4.18, serves anonymous read-only visitors and has no login and no admin account; it is opened through a Session Manager port forward. Grafana's database is not kept: everything it shows is provisioned. node_exporter runs the CPU, memory, filesystem and textfile collectors and is shown two empty directories, one on each disk, not the host's root. The soft memory limits of everything on the host, the backup task included, stay under 1500 MiB, and a Terraform test adds them up.
Alternative: images of our own with the files inside; files written by the host's user data (a change would replace the machine); SSM parameters read at start (4 KB each in the free tier); Grafana 13; a Grafana password in SSM; node_exporter with the host's root mounted; the CloudWatch agent with CloudWatch dashboards.
Why: a changed rule or panel is a new task definition and a restart, with no new image or repository. The largest task definition is Grafana's, under 10 KB of the 64 KB allowed. Grafana 13 starts a program for each of its 16 built-in data sources: under 192 MiB it was still not listening after 8 minutes. Two empty directories give the same disk numbers as the whole root without showing any file.
Tradeoff: the files are limited by the 64 KB of a task definition. Any process on the host can read the dashboard and post to Alertmanager. The 12.4 line will stop getting fixes before 13 does.

## D? — 2026-12-24 — Alarms by email: Alertmanager to SNS, and one CloudWatch alarm outside the host
Decision: Alertmanager publishes to the SNS topic zz-live-alarms with the task role zz-live-alerts, which may only publish to that topic. The topic has one email subscription, to `var.alarm_email` (the budget alarms' address). The CloudWatch alarm zz-live-host-gone watches the instance's StatusCheckFailed for 5 minutes, counts missing data as failed, and uses the same topic. Alertmanager is a service of its own so that no other container gets the role.
Alternative: SES or SMTP from Alertmanager (a password to keep); Grafana's alerting (more memory, and rules that are not unit-tested); Alertmanager inside Prometheus's task (Prometheus would get the role too).
Why: no new secret, and the rules stay in files that promtool tests. A dead host cannot send mail, so one alarm has to live outside it.
Tradeoff: nothing watches Prometheus or Alertmanager themselves: if either stops, the host sends nothing and no mail says so.

## D? — 2026-12-24 — The last backup's time reaches Prometheus as a file that node_exporter reads
Decision: after both objects are in S3, `zugzwang backup-upload` writes `zugzwang_backup_last_success_timestamp_seconds` to ZZ_BACKUP_METRICS_DIR (/data/metrics on the host). NoBackup fires when that time is over 26 hours old, NoBackupRecorded when there has been none for 26 hours.
Alternative: a CloudWatch custom metric and alarm (a monthly price and one more permission); the site listing the bucket (a read permission on backups); a row in Postgres (the upload has no database access).
Why: no new permission, and the file survives a replaced host because it is on the data disk.
Tradeoff: a success is recorded by the program that succeeded; nothing reads the object back. The backup task now mounts one directory of the host.

## D? — 2026-12-24 — The site's metrics: hand-written, on a listener of its own, with closed label sets
Decision: `serve -metrics-port p` serves /metrics on 127.0.0.1 only (9102 on the host); the public handler has no such route. Request counts and durations are labelled by the ServeMux pattern that matched (or "other") and by status. Also: sign-ins started and finished, imports waiting, running, failed and idle seconds, open Lichess streams, the database pool, and the number of accounts. No pprof.
Alternative: a route on the site's own port behind a check; the Prometheus client library.
Why: a route that does not exist on the public port cannot be opened by a mistake in a check. A pattern is one of a fixed set of strings, so no path, name or ID can become a label. As D94, a page of text needs no library.
Tradeoff: the counts restart at 0 with the site. The first request of a new page-and-status pair is not seen by rate().

## Opening the dashboard (after the host is on)
1. AWS mails "AWS Notification - Subscription Confirmation" to the alarm address at the first apply. Click **Confirm subscription**. No alarm arrives before that.
2. From the laptop, with admin credentials and the Session Manager plugin; leave it running and open http://localhost:3000:
```
ID=$(aws ec2 describe-instances --region us-east-2 --filters Name=tag:Name,Values=zz-live Name=instance-state-name,Values=running --query 'Reservations[0].Instances[0].InstanceId' --output text)
aws ssm start-session --region us-east-2 --target "$ID" --document-name AWS-StartPortForwardingSession --parameters '{"portNumber":["3000"],"localPortNumber":["3000"]}'
```
   Prometheus and Alertmanager open the same way with 9090 and 9095.
3. To see that mail arrives: `aws sns publish --region us-east-2 --topic-arn arn:aws:sns:us-east-2:$(aws sts get-caller-identity --query Account --output text):zz-live-alarms --subject test --message test`
- To silence an alarm during planned work, forward 9095 and use Alertmanager's page.
- The first apply may send one zz-live-host-gone alarm and its OK, before the new instance has reported.

## For docs/budget.md
**Add with the live host's rows before `live_host_enabled` is set to true.**

### Monitoring (infra/main live_monitoring.tf), not created while live_host_enabled is false
Prices read 2026-12-24 from AWS's public price list files for us-east-2: https://pricing.us-east-1.amazonaws.com/offers/v1.0/aws/AmazonCloudWatch/current/us-east-2/index.csv (published 2026-12-17T17:17:58Z) and https://pricing.us-east-1.amazonaws.com/offers/v1.0/aws/AmazonSNS/current/us-east-2/index.csv (published 2026-12-15T16:41:32Z).
| Resource | Stack | Unit price | Estimate |
| --- | --- | --- | --- |
| CloudWatch alarm zz-live-host-gone, standard (USE2-CW:AlarmMonitorUsage) | main | $0.10 per alarm metric a month | at most $0.10 a month |
| SNS email from zz-live-alarms (USE2-DeliveryAttempts-SMTP) | main | first 1,000 a month free, then $2.00 per 100,000 | $0 |
| SNS publishes (USE2-Requests-Tier1) | main | first 1,000,000 a month free | $0 |
| Four tasks on the live host; role zz-live-alerts; logs in /zz/live; Prometheus's data on zz-live-data | main | the host's and the volume's own price; IAM free; logs inside the /zz/live row | $0 |
| Total while on | | | at most $0.10 a month |

## Run by hand on the laptop, 2026-12-24
Container settings came from `terraform test`'s plan: images, commands, environment, users, memory limits and mounts. The differences: throwaway secrets, our image built locally, the site on 127.0.0.1, directories under /tmp for the host's, a holder container with `--network none` as the shared namespace, and a small stand-in for SNS and for the task role's credentials (Alertmanager got its address as `api_url`).
- Listening: everything on 127.0.0.1. The site's public port answered /metrics with 404.
- Prometheus reached tracker, site and node_exporter. Grafana loaded the 12 panels as its home page, every query answered through its data source, and admin and write calls got 403.
- A 30-hour-old backup time, written by the backup task's user, and a stopped site: NoBackup and then SiteDown arrived at the stand-in, signed with the credentials it had given out.
- Grafana 13.4.1 did not fit (see the first decision). 12.4.18 alone, capped at 2 CPUs, took 103 s to listen on its first start and then used 118 MiB.
- `docker stats` at rest, a laptop value and not a result for the host (MiB used of hard limit): Kafka 377 of 768, Grafana 139 of 192, Prometheus 73 of 256, Postgres 37 of 512, Alertmanager 32 of 48, node_exporter 24 of 32, tracker 15 of 256, site 13 of 384.

## For CLAUDE.md
- Commands: `zugzwang serve -metrics-port p` — the site's metrics on 127.0.0.1.
- Commands: `bash monitoring/check.sh` — promtool on the config, the alarms and their tests, amtool on Alertmanager's config (needs Docker; CI runs it).

## For docs/STATUS.md
- Done: internal/web/metrics.go and test (new); web.go, serve.go, load.go (`localServer`), importer.Stats, Follower.Open, store.PoolStats and Accounts, backup.RecordSuccess, ZZ_BACKUP_METRICS_DIR; monitoring/ (prometheus.yml, rules.yml and tests, alertmanager.yml.tftpl, grafana/, dashboard.json, check.sh); infra/main/live_monitoring.tf and its test (new); live_services.tf, live_backup.tf; terraform.yml watches monitoring/; cmd/zugzwang/monitoring_test.go (every dashboard and alarm query names an exported metric).
- Deviations: (1) branched from z3-s03l-backup, not main. (2) Alertmanager and node_exporter are services of their own, so four were added. (3) One alarm more than asked, HostNumbersMissing: without node_exporter the disk and memory alarms are silent. "No backup" is two rules, NoBackup and NoBackupRecorded. (4) node_exporter also has the textfile collector, for the backup's time. (5) live_backup.tf changed, and one assertion of live_backup.tftest.hcl now names both volumes where it asked for one without a host path. (6) Grafana 12.4.18, not 13. (7) CI was not watched: the launch prompt leaves that to the Build board.
- Deviations: the command that removed the hand run's containers also held an `rm -rf` for its scratch directory, and Claude Code's safety check refused it. The containers were removed separately; /tmp/zz-mon.oodsSS was left for Ryan.
- Not verified: nothing has run on AWS. Not seen for real: the task role reaching Alertmanager on the host's network (AWS's page says the ECS-optimized image needs no extra setting), SNS and the confirmation mail, the CloudWatch alarm, the disk numbers on two real disks, whether everything fits in 2 GB plus swap, Grafana's start time on a t3.small with standard CPU credits.
- Open: nothing watches Prometheus or Alertmanager.
- Open: node_exporter (24 of 32 MiB), Alertmanager (32 of 48) and Grafana (139 of 192) have little room on the laptop.
- Open: the tracker's delay quantiles are since its start, so the dashboard also shows the mean of the last 5 minutes.
- Open: the alarm thresholds are untried on real traffic. SiteErrors with very little traffic can fire on a few failed requests spread over 10 minutes.

## For METRICS.md
Nothing measured on the host; the laptop values above are not results.

## For docs/resume_log.md
No entry: nothing runs on AWS yet.

## Merge of #58's branch, which holds origin/main (25ef27d), 2026-12-24
- Merged without conflicts after #58's branch was repaired. `make check` exit 0.
- With S3h on main, `outcome="rejected"` no longer counts messages of players who left, so TrackerRejects does not fire for them.
- Open: `gone` is not on the tracker's /metrics page (internal/stream/metrics.go) or its closing line (cmd/zugzwang/stream.go).
- Open: TrackerRejects's first_look says to read the newest stream_rejects rows, which may be no_user rows of players who left.

## Merge of origin/main (f795af6, which holds Z4-S2), 2026-12-24
- #58's branch had nothing new (acfb499, already merged here).
- Conflicts in cmd/zugzwang: load.go, main.go, serve.go, serve_test.go. `serve` keeps both flags, `-metrics-port` (monitoring) and `-pprof-port` (the load test), each on its own 127.0.0.1 listener. Both branches' tests are kept; the two bad-argument tests are now one, TestServeRefusesBadFlags, with every case of both.
- `GOFLAGS=-p=2 make check` exit 0 (Go with `-race`; pytest 110 passed, 8 skipped). 307 `func Test` lines, TestMain left out (290 on origin/main). monitoring/check.sh and `terraform test` were not rerun: main changed neither monitoring/ nor infra/.
- Open: the load test (docs/load-test.md) runs neither the four monitoring containers nor the site's `-metrics-port`, so its results leave out what monitoring costs on the live host's CPUs and memory.
