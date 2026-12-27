# Budget

Target: $0 out of pocket on the AWS free plan (D8). The free plan cannot charge a card until upgraded, and it closes the account after 6 months or when credits run out, whichever comes first. Every billable resource must be listed here before Terraform creates it.

Prices are AWS on-demand list prices read 2026-12-01 from AWS pricing pages for the region first planned; D43 moved everything to us-east-2 and the S3 and ECR rows were not re-read for it (a search could not confirm Ohio prices), so recheck before the first paid use; they are not measured costs. Rows marked "not yet created" are still rough estimates until the session that creates them prices them. Measured costs go in METRICS.md. Alarms: D38 (monthly gross-usage budget against the credits).

## Created by Z2-S1 (infra/bootstrap, infra/main)
| Resource | Stack | Unit price | Estimate |
| --- | --- | --- | --- |
| S3 state bucket (versioned; a few KB of state, old versions expire after 90 days) | bootstrap (hand-run, D37) | $0.023 per GB-month; $0.005 per 1,000 PUTs; $0.0004 per 1,000 GETs | $0.00 a month |
| GitHub OIDC provider, zz-plan, zz-apply, zz-workload-boundary | bootstrap | IAM is free | $0 |
| S3 buckets zz-data-*, zz-glue-* (empty until Z2-S2; tmp/, spark-logs/, athena-results/ expire) | main | as above | $0.00 while empty; about $0.023 per GB-month stored after |
| ECR repository zz-parser (keeps 5 images, basic scan on push) | main | $0.10 per GB-month; basic scanning free | $0.00 while empty; about $0.01 a month for a few small Go images |
| VPC, 2 public + 2 private subnets, route tables, internet gateway, default SG locked down | main | free | $0 |
| S3 gateway endpoint | main | free (gateway endpoints have no hourly or data charge) | $0 |
| IAM roles zz-glue, zz-engine (unused until Z2-S2, Z2-S3) | main | free | $0 |
| AWS Budgets budget zz-credits-monthly with 4 email notifications, no actions | main | notifications free | $0 |
| Data transfer in, and S3 to anything in us-east-2 through the gateway endpoint | main | free | $0 |

Nothing created by Z2-S1 has an hourly price: no public IPv4 address ($0.005 an hour each), no NAT gateway, no KMS key ($1 a month), no interface endpoint.

## Created by Z2-S2 (infra/main ecs.tf, ssm.tf; D45, D46)
Fargate prices read 2026-12-02 from third-party tables (DEV Community, CloudZero) for US East (Ohio), Linux/x86, and cross-checked against AWS's own per-second N. Virginia rates, which convert to the same hourly figures; AWS's Ohio table itself was not read. Recheck before the full-month run.
| Resource | Stack | Unit price | Estimate |
| --- | --- | --- | --- |
| ECS cluster zz, task definition zz-parse, security group zz-parse, roles zz-parse and zz-parse-exec | main | free | $0 |
| SSM parameters /zz/ZZ_PLAYER_SALT, /zz/ZZ_CONTACT_EMAIL (Standard tier, AWS managed key aws/ssm) | main | free | $0 |
| Fargate task, 4 vCPU and 8 GB, Linux/x86, only while a run-month task runs | main | $0.04048 per vCPU-hour, $0.004445 per GB-hour: $0.1975 an hour | hard cap 20 h (D49): 20 h x $0.1975 = $3.95 per run at most |
| Public IPv4 address on the running task | main | $0.005 an hour | 20 h x $0.005 = $0.10 per run at most |
| Ephemeral storage, the free 20 GB (one part at a time) | main | first 20 GB included; $0.000111 per GB-hour beyond | $0 |
| CloudWatch Logs, /zz/ecs/parse, 14-day retention | main | $0.50 per GB ingested; storage $0.03 per GB-month | under $0.01 per run (a few hundred count lines) |
| S3 PUTs for one month's parts (multipart, 5 MB pieces), stats and marker; deletes on a rerun are free | main | $0.005 per 1,000 PUT/LIST | under $0.05 per run |
| Lichess download into the task; S3 traffic through the gateway endpoint | main | data transfer in and gateway endpoint free | $0 |
| Total per month parsed | | | $3.95 + $0.10 + under $0.05 (S3) + under $0.01 (logs): about $4.1 per run at the 20-hour cap (D49); a 1-day run costs far less |

## Created by Z2-S3 (infra/main glue.tf, athena.tf; D52, D55, D56)
Read 2026-12-06 from AWS's public price list files for us-east-2 (https://pricing.us-east-1.amazonaws.com/offers/v1.0/aws/AWSGlue/current/us-east-2/index.json, published 2026-12-01; AmazonAthena likewise, published 2026-12-01). Glue in US East (Ohio): "AWS Glue ETL Job Run Glue 6.0+" $0.308 per DPU-hour (x86), "Graviton Glue 6.0+" $0.277, the older "AWS Glue ETL job" rate $0.44. zz-month runs x86 G.1X because the AWS provider does not accept G.1X.GRAVITON yet (D52), so the cap uses $0.308, the highest Glue 6.x x86 Spark job rate in the Ohio file; at the $0.44 rate, if 6.1 were billed at it, the cap would be $13.20. https://aws.amazon.com/glue/pricing/: billed per second with a 1-minute minimum (Glue 2.0 and later). A G.1X worker is 1 DPU (https://docs.aws.amazon.com/glue/latest/dg/worker-types.html). Athena in Ohio: $5.00 per TB scanned (price list); https://aws.amazon.com/athena/pricing/: rounded up to the MB with a 10 MB minimum per query, DDL and failed queries free, cancelled queries billed for what they scanned. Data Catalog: first million objects and first million requests a month free.
| Resource | Stack | Unit price | Estimate |
| --- | --- | --- | --- |
| Glue job zz-month (Glue 6.1, 10 x G.1X x86, 3-hour timeout, managed scaling off, no retries, one run at a time), only while a run-glue run runs: not created while glue_job_enabled is false (D57) | main | $0.308 per DPU-hour (Ohio, Glue 6.0+ x86) | hard cap 10 DPU x 3 h x $0.308 = $9.24 per run at most; a 1-day smoke run is billed by the second |
| Glue Data Catalog database zz, tables parsed and player_games (partition projection, no partitions stored, no crawler) | main | first 1,000,000 objects and 1,000,000 requests a month free | $0 |
| Athena workgroup zz (engine version 3, 10 GB per-query scan cutoff) and named count queries | main | $5 per TB scanned; workgroups and named queries free | a count(*) over Parquet reads footers only: 2 counts x the 10 MB minimum = $0.0001 per full-month run; any one query at most 10 GB x $5/TB = $0.05 |
| S3 objects scripts/glue_month.py and scripts/zugzwang.zip (a few KB), Spark event logs (spark-logs/, 14 days), Glue tmp/ and athena-results/ (7 days) | main | $0.023 per GB-month; $0.005 per 1,000 PUTs | under $0.01 a month |
| CloudWatch Logs for Glue runs (/aws-glue/*; Glue's default groups, no retention set by Terraform) | main | $0.50 per GB ingested; $0.03 per GB-month | under $0.05 per run (Spark's WARN-level driver and executor logs) |
| Results Parquet under results/month=M/ (about the parser's month in size) | main | $0.023 per GB-month | the full-month Parquet size x $0.023 a month; recorded in METRICS.md once measured |
| Total per full-month run | | | at most $9.24 (Glue cap) + under $0.10 (Athena, logs, S3) |

## Created by Z2-S4b (infra/main lambda.tf, ecr.tf; D63, D64, D66)
Lambda prices read 2026-12-09 from AWS's public price list for us-east-2 (https://pricing.us-east-1.amazonaws.com/offers/v1.0/aws/AWSLambda/current/us-east-2/index.json, publicationDate 2026-11-25T20:57:55Z): x86 duration (usagetype USE2-Lambda-GB-Second, first tier up to 6,000,000,000 GB-s) $0.0000166667 per GB-second; requests (USE2-Request) $0.0000002 per request, that is $0.20 per million; ephemeral storage (USE2-Lambda-Storage-GB-Second) $0.0000000309 per GB-second beyond the free 512 MB. Free allowance (https://aws.amazon.com/free/compute, read 2026-12-09): 1,000,000 requests and 400,000 GB-seconds a month, "always free ... on the Free and Paid plan", and "Use your credits to evaluate beyond these monthly limits". The ECR, Logs and S3 rates are the ones in the rows above (not re-read for Ohio). Data transfer out to the internet (the runner) is $0.09 per GB after AWS's 100 GB a month free; that rate was not re-read this session.
| Resource | Stack | Unit price | Estimate |
| --- | --- | --- | --- |
| Lambda function zz-engine (x86_64, 1,769 MB, 900 s timeout, 512 MB ephemeral storage, no VPC, no provisioned or reserved concurrency), only while run-engine runs | main | $0.0000166667 per GB-s and $0.20 per million requests beyond the free allowance | $0: the sample is sized to 150,000 GB-s per data month (D66) and the breaker stops each month's engine/ prefix before 160,000 GB-s (D64), so discovery and holdout together stay under 320,000 of the 400,000 free GB-s even in one calendar month; requests are a few thousand per run against 1,000,000 free |
| ECR repository zz-engine (keeps 3 images, untagged expire after a day, basic scan on push) | main | $0.10 per GB-month; basic scanning free | image size: METRICS.md row "Engine image, compressed size" (2026-12-09); 3 images x that size x $0.10, under $0.05 a month (layers shared between tags are stored once) |
| CloudWatch Logs /aws/lambda/zz-engine, 14-day retention | main | $0.50 per GB ingested; $0.03 per GB-month | under $0.01 a month: the function logs only Lambda's START, END and REPORT lines |
| S3 objects under engine/month=M/ (select.json, one JSON per shard, _engine_stats.json, labels Parquet) | main | $0.023 per GB-month; $0.005 per 1,000 PUT/LIST; $0.0004 per 1,000 GET | under $0.01 a month: a few hundred PUTs per run and well under 1 GB stored |
| Runner to S3 (shards, select.json, labels uploaded from GitHub's runner) and Lambda reading parquet/ | main | data transfer in free; S3 to Lambda in us-east-2 free | $0 |
| Lambda responses and S3 reads to the runner (keys, losses, outcomes; shard reads on a resume) | main | $0.09 per GB out after 100 GB a month free | $0: well under 1 GB per run |

## Created by Z2-S3b (infra/main ecs.tf, ecr.tf, iam.tf; D68-D70)
Fargate prices read 2026-12-10 from AWS's public price list for us-east-2 (https://pricing.us-east-1.amazonaws.com/offers/v1.0/aws/AmazonECS/current/us-east-2/index.json, publicationDate 2026-12-10T17:55:00Z), Linux/x86 On-Demand: USE2-Fargate-vCPU-Hours:perCPU $0.04048 per vCPU-hour; USE2-Fargate-GB-Hours $0.004445 per GB-hour; USE2-Fargate-EphemeralStorage-GB-Hours $0.000111 per GB-hour beyond the 20 GB every task gets. These match the Z2-S2 rows above, which came from third-party tables. The public IPv4 rate ($0.005 an hour) is the Z2-S2 row's and was not re-read. Fargate has no free allowance on the free plan: every task-second is paid from the account's credits (D8), not from an always-free tier.
| Resource | Stack | Unit price | Estimate |
| --- | --- | --- | --- |
| Task definition zz-spark, roles zz-spark and zz-spark-exec | main | free | $0 |
| Fargate task zz-spark: 4 vCPU, 30 GB, 200 GiB ephemeral storage, Linux/x86, only while a run-spark task runs | main | 4 x $0.04048 + 30 x $0.004445 + 180 x $0.000111 = $0.31525 an hour | hard cap 10 h (D70, `timeout` in the task definition): 10 h x $0.31525 = $3.1525 per run at most; a 1-day smoke run is billed by the second (one-minute minimum) |
| Public IPv4 address on the running task | main | $0.005 an hour | 10 h x $0.005 = $0.05 per run at most |
| ECR repository zz-spark (keeps 3 images, untagged expire after a day, basic scan on push) | main | $0.10 per GB-month; basic scanning free | image size: METRICS.md row "Spark task image, content size" (2026-12-10); three tags share the deps layers, so about one image's size x $0.10 a month, under $1 a month even with no layer shared |
| Image pull from ECR into the task (layers served from S3 in us-east-2) | main | same-region transfer free | $0 |
| CloudWatch Logs /ecs/zz-spark, 14-day retention | main | $0.50 per GB ingested; $0.03 per GB-month | under $0.05 per run (Spark at WARN level plus the job's count lines) |
| S3 requests for one run (Parquet reads, results writes, the default committer's copy and delete of each output file) | main | $0.005 per 1,000 PUT/COPY/LIST; $0.0004 per 1,000 GET; deletes free | under $0.10 per run |
| Athena counts after a full month (the two named queries, D55) | main | $5 per TB scanned, 10 MB minimum per query | $0.0001 per full-month run (footers only), as in the Z2-S3 rows |
| Total per run | | | at most $3.1525 + $0.05 + under $0.10 (S3) + under $0.05 (logs) + $0.0001 (Athena): under $3.36 at the 10-hour cap, paid from credits |

## Created by Z2-S3c (infra/main s3.tf; D71, D72)
No new resource has an hourly price. Versioning on zz-data-* adds S3 Standard storage ($0.023 per GB-month) only for noncurrent versions, which expire after 7 days: whatever the job overwrites or deletes, mostly the committer's `_temporary` copies and a rerun's replaced player_games. The Parquet size is not measured, so there is no dollar figure: the cost is the size of the replaced output x $0.023 x 7/30 per overwrite. Smoke output under results/smoke/ expires after 14 days. Credits pay for any Fargate rerun as the Z2-S3b rows say; a rerun is not a new line item.

## Created by Z2-S4c (D73)
No new resource and no new price: the family job runs on the same zz-spark task definition and size as the month job.
| Resource | Stack | Unit price | Estimate |
| --- | --- | --- | --- |
| Fargate task zz-spark running job=family, only while a run-spark task runs | main | the Z2-S3b rates above: $0.31525 an hour plus $0.005 an hour for the public IPv4 address | expected to take minutes, not yet measured; the same 10 h cap (D70), so at most $3.1525 + $0.05 per run, paid from credits |

## Created by Z2-S7b (no new resource)
No new resource and no new price: the exploratory spread job runs on the same zz-spark task definition and size as the month job, and only if Ryan starts it. Not used: its run on real data was dropped on 2026-12-24 (docs/plan.md).
| Resource | Stack | Unit price | Estimate |
| --- | --- | --- | --- |
| Fargate task zz-spark running job=spread, only while a run-spark task runs | main | the Z2-S3b rates above: $0.31525 an hour plus $0.005 an hour for the public IPv4 address | runtime not measured; the same 10 h cap (D70), so at most $3.1525 + $0.05 per run, paid from credits |

## Created by Z2-S5 (no new resource; D76, D77)
| Resource | Stack | Unit price | Estimate |
| --- | --- | --- | --- |
| Holdout chain: one run-holdout parse and one analyze for 2026-11 | main | the Z2-S2 (zz-parse), Z2-S3b (zz-spark) and Z2-S4b (zz-engine) rows above | parse: about $4.1 at its 20 h cap; month job: under $3.36 at its 10 h cap; family and confirm: minutes each at $0.32025 an hour (METRICS.md "Discovery 2026-10: family job wall time"), at most $3.2025 each at the same cap; paid from credits. Lambda: $0, because the breaker stops engine/month=2026-11/ before 160,000 GB-s, and December's recorded engine total (METRICS.md "month_billed_gb_s_recorded after the sample") plus 160,000 stays under the 400,000 GB-s monthly allowance |

## Created by Z3-S3o (infra/main host.tf, live_public.tf, live_backup.tf, live_monitoring.tf; live_host_enabled is true)
These replace the earlier "One EC2 host" estimate of about $30 a month, which stays the line the total must not pass. A month is 730 hours. All prices read 2026-12-24 for us-east-2 from AWS's public price list files under https://pricing.us-east-1.amazonaws.com/offers/v1.0/aws/ (AmazonEC2 published 2026-12-24, AmazonVPC 2026-12-14, AmazonCloudWatch 2026-12-17, AmazonCloudFront 2026-12-18, AWSDataTransfer 2026-12-16, AmazonSNS 2026-12-15), except where a row says otherwise. Nothing here is measured.

| Resource | Stack | Unit price | Estimate, a month |
| --- | --- | --- | --- |
| EC2 instance zz-live, t3.small, Linux, on demand; standard CPU credits, so no surplus-credit charge | main | $0.0208 an hour | 730 x $0.0208 = $15.18 |
| Root volume, 30 GB gp3, baseline IOPS and throughput | main | $0.08 per GB-month | $2.40 |
| Data volume zz-live-data, 20 GB gp3; billed while the instance is stopped too | main | $0.08 per GB-month | $1.60 |
| Public IPv4 address on the instance | main | $0.005 an hour | 730 x $0.005 = $3.65 |
| CloudWatch Logs /zz/live, 14-day retention | main | $0.50 per GB ingested; $0.03 per GB-month stored | at most $0.53 if the services log 1 GB (an assumption) |
| CloudFront requests and data out to visitors | main | first 10,000,000 requests and 1,024 GB a month free; then $0.0100 to $0.0120 per 10,000 HTTPS requests and $0.085 per GB (US and Europe) | $0 inside the free amounts |
| CloudFront VPC origin, data between the host and CloudFront, certificate (only with live_domain), origin request policy | main | $0 (VPC origin and certificate from AWS's announcement and pricing pages; no price list row) | $0 |
| S3 bucket zz-backup-*, at most 8 dumps (7 days, plus the time until S3 removes one) | main | $0.023 per GB-month (the S3 rate above, read 2026-12-01, not re-read for Ohio) | at an assumed 1 GB a dump: $0.19 |
| S3 PUTs for the backup, 2 a day | main | $0.005 per 1,000 (read 2026-12-01) | $0.01 at most |
| EventBridge Scheduler zz-live-backup, one start a day (https://aws.amazon.com/eventbridge/pricing/) | main | first 14,000,000 invocations a month free | $0 |
| CloudWatch alarm zz-live-host-gone, standard | main | $0.10 per alarm metric a month | $0.10 |
| SNS topic zz-live-alarms, its publishes and email | main | first 1,000,000 publishes and 1,000 emails a month free | $0 |
| ECS services, task definitions, IAM roles, instance profile, security group, Session Manager | main | free (no price list checked); tasks run on the host's own price | $0 |
| Total while on | | | $15.18 + $2.40 + $1.60 + $3.65 + $0.53 + $0.19 + $0.01 + $0.10 = $23.66, inside the $30 line |

Not in the total: the final snapshot of the data volume, only after Terraform deletes the volume and until someone deletes the snapshot (at most 20 x $0.05 = $1.00 a month); data the host itself sends to the internet (calls to Lichess and AWS; that price was not read).

## Live host (infra/main host.tf), not created while live_host_enabled is false
Prices read 2026-12-24 from AWS's public price list files for us-east-2: https://pricing.us-east-1.amazonaws.com/offers/v1.0/aws/AmazonEC2/current/us-east-2/index.csv (published 2026-12-24T01:39:42Z), https://pricing.us-east-1.amazonaws.com/offers/v1.0/aws/AmazonVPC/current/us-east-2/index.csv (published 2026-12-14T17:14:13Z) and https://pricing.us-east-1.amazonaws.com/offers/v1.0/aws/AmazonCloudWatch/current/us-east-2/index.csv (published 2026-12-17T17:17:58Z). A month is 730 hours.
| Resource | Stack | Unit price | Estimate |
| --- | --- | --- | --- |
| EC2 instance zz-live, t3.small, Linux, on demand (USE2-BoxUsage:t3.small); standard CPU credits, so no surplus-credit charge | main | $0.0208 an hour | 730 h x $0.0208 = $15.18 a month |
| Root volume, 30 GB gp3 (USE2-EBS:VolumeUsage.gp3), baseline IOPS and throughput | main | $0.08 per GB-month | 30 x $0.08 = $2.40 a month |
| Data volume zz-live-data, 20 GB gp3, baseline IOPS and throughput; billed while the instance is stopped too | main | $0.08 per GB-month | 20 x $0.08 = $1.60 a month |
| Public IPv4 address on the instance (USE2-PublicIPv4:InUseAddress) | main | $0.005 an hour | 730 h x $0.005 = $3.65 a month |
| CloudWatch Logs /zz/live, 14-day retention (USE2-DataProcessing-Bytes, USE2-TimedStorage-ByteHrs) | main | $0.50 per GB ingested; $0.03 per GB-month stored | at most $0.53 a month if the services log 1 GB; the volume is an assumption, not measured |
| Final snapshot of the data volume (USE2-EBS:SnapshotUsage), only after Terraform deletes the volume, until someone deletes the snapshot | main | $0.05 per GB-month | at most 20 x $0.05 = $1.00 a month; $0 while the volume exists |
| Security group, IAM role, instance profile, Session Manager shell | main | free (no price list checked) | $0 |
| Total while on | | | $15.18 + $2.40 + $1.60 + $3.65 + $0.53 = $23.36 a month, inside the $30 line; a final snapshot adds at most $1.00 a month after the volume is gone |

Data out to the internet is not in the total: that price was not read this session.

## Public address (infra/main live_public.tf), not created while live_host_enabled is false
Prices read 2026-12-24 from AWS's public price list files: https://pricing.us-east-1.amazonaws.com/offers/v1.0/aws/AmazonCloudFront/current/index.csv (published 2026-12-18T17:53:04Z) and https://pricing.us-east-1.amazonaws.com/offers/v1.0/aws/AWSDataTransfer/current/us-east-2/index.csv (published 2026-12-16T20:12:15Z). The price lists have no row for VPC origins or public certificates; those two come from AWS's pages named in the table.
| Resource | Stack | Unit price | Estimate |
| --- | --- | --- | --- |
| CloudFront requests (Global-Requests-Tier1, then US-Requests-Tier2-HTTPS) | main | first 10,000,000 a month free; then $0.0100 per 10,000 HTTPS requests in the US, $0.0120 in Europe | $0 inside the free amount |
| CloudFront data out to visitors (Global-DataTransfer-Out-Bytes, then US- and EU-DataTransfer-Out-Bytes) | main | first 1,024 GB a month free; then $0.085 per GB | $0 inside the free amount |
| Data between the host and CloudFront (USE2-CloudFront-Out-Bytes, USE2-CloudFront-In-Bytes) | main | $0.00 per GB | $0 |
| VPC origin | main | no additional cost (https://aws.amazon.com/blogs/aws/introducing-amazon-cloudfront-vpc-origins-enhanced-security-and-streamlined-operations-for-your-applications/) | $0 |
| Public certificate in us-east-1, only with live_domain | main | no additional charge (https://aws.amazon.com/certificate-manager/pricing/) | $0 |
| Origin request policy, security group rules | main | free (no price list checked) | $0 |
| Total | | | $0 a month inside the free amounts. A domain is bought elsewhere and is not in this table |

## Daily backup (infra/main live_backup.tf), not created while live_host_enabled is false
S3 prices are the ones already in docs/budget.md (read 2026-12-01, not re-read for Ohio). Scheduler's free amount read 2026-12-24 from https://aws.amazon.com/eventbridge/pricing/. The dump size is an assumption; nothing has been measured with real data.
| Resource | Stack | Unit price | Estimate |
| --- | --- | --- | --- |
| S3 bucket zz-backup-*, at most 8 dumps at a time (7 days, plus the time until S3 removes one) | main | $0.023 per GB-month | at an assumed 1 GB a dump: 8 x $0.023 = $0.19 a month; $0.00 while small |
| S3 PUTs, 2 a day | main | $0.005 per 1,000 | under $0.01 a month |
| EventBridge Scheduler schedule zz-live-backup, one start a day | main | first 14,000,000 invocations a month free | $0 |
| Task zz-live-backup on the live host; IAM roles; logs in /zz/live | main | the host's own price; IAM free; logs inside the /zz/live row | $0 |
| Download of one dump for a restore | main | inside AWS's 100 GB a month free (not re-read) | $0 |

## Monitoring (infra/main live_monitoring.tf), not created while live_host_enabled is false
Prices read 2026-12-24 from AWS's public price list files for us-east-2: https://pricing.us-east-1.amazonaws.com/offers/v1.0/aws/AmazonCloudWatch/current/us-east-2/index.csv (published 2026-12-17T17:17:58Z) and https://pricing.us-east-1.amazonaws.com/offers/v1.0/aws/AmazonSNS/current/us-east-2/index.csv (published 2026-12-15T16:41:32Z).
| Resource | Stack | Unit price | Estimate |
| --- | --- | --- | --- |
| CloudWatch alarm zz-live-host-gone, standard (USE2-CW:AlarmMonitorUsage) | main | $0.10 per alarm metric a month | at most $0.10 a month |
| SNS email from zz-live-alarms (USE2-DeliveryAttempts-SMTP) | main | first 1,000 a month free, then $2.00 per 100,000 | $0 |
| SNS publishes (USE2-Requests-Tier1) | main | first 1,000,000 a month free | $0 |
| Four tasks on the live host; role zz-live-alerts; logs in /zz/live; Prometheus's data on zz-live-data | main | the host's and the volume's own price; IAM free; logs inside the /zz/live row | $0 |
| Total while on | | | at most $0.10 a month |

## Not yet created (rough estimates)
| Resource | Phase | Estimate |
| --- | --- | --- |
| Lambda Stockfish checks for signed-in players | Z3 | not yet created; $0: inside the free allowance left after the Z2 samples |
| S3 storage of the data itself beyond the rows above | Z2 on | under $2 a month |
| Load balancer for the load test | one week in Z4 | not yet created; about $4 |

Not allowed without a superseding decision: NAT gateway, MSK, Kinesis, EMR, EKS, RDS (D4, D5, D7).
