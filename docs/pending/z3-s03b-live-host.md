# Pending: z3-s03b-live-host (2026-12-24)

## Decision entry (needs a number)
## D? — 2026-12-24 — The live host in Terraform, behind a switch that is off
Decision: infra/main/host.tf describes the one EC2 host of D7 behind `live_host_enabled` (default false): a t3.small (x86_64) with standard CPU credits in a public subnet, with a public IPv4 address, no inbound rule and HTTPS out only; shell access through SSM Session Manager; IMDSv2 with a hop limit of 1; AWS's ECS-optimized Amazon Linux 2023 image, with later image changes ignored. Postgres and Kafka data go on a separate encrypted 20 GB gp3 volume that takes a final snapshot when Terraform deletes it. The user data masks the ECS agent first and unmasks it last, makes a filesystem only when blkid finds none, and makes the agent require the /data mount. zz-apply may manage instance profiles under /zz/ and pass /zz/ roles to EC2; the workload boundary gains the ECS agent's and Session Manager's actions, listed one by one.
Alternative: t4g.small, a little cheaper, but every image here is x86_64; t3.micro, with half the memory; a private subnet with a NAT gateway (not allowed, D4, D7); SSH with a key and an open port; data on the root disk; the managed policies AmazonEC2ContainerServiceforEC2Role and AmazonSSMManagedInstanceCore, which allow more than needed (the second reads any SSM parameter).
Why: replacing the machine keeps the data, a missing disk stops the services instead of starting an empty database, and the merge creates nothing billable.
Tradeoff: 2 GB of memory plus 2 GB of swap is tight for Kafka, Postgres and monitoring, and nobody has measured whether they fit. Security patches in newer images arrive only when someone replaces the host on purpose. With standard credits a busy host slows down instead of costing more. A change to the user data replaces the machine.

## For docs/budget.md
**`live_host_enabled` must not be set to true before these rows are in docs/budget.md.** They replace the "One EC2 host" row under "Not yet created".

### Live host (infra/main host.tf), not created while live_host_enabled is false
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

## For CLAUDE.md
- Commands: `cd infra/main && terraform init -backend=false -lockfile=readonly && terraform test` checks the live host's switch and settings with mocked providers; no credentials (CI runs it in terraform.yml's check job).

## For docs/STATUS.md
- Done: infra/main/host.tf, live_host.sh.tftpl and tests/live_host.tftest.hcl (new); infra/bootstrap/roles.tf (instance profiles, PassRole to EC2, two boundary statements) and README.md ("Before the live host"); terraform.yml's check job runs `terraform test` for main.
- Deviations: the first try at rendering the user data for shellcheck used `terraform apply` on a scratch directory with no resources; the auto mode rules denied it. Nothing ran. The script was rendered with `terraform console`, which applies nothing. The boundary and the host role leave out three actions of AWS's managed ECS policy (ecs:CreateCluster, ecs:TagResource, ecs:ListTagsForResource): the cluster exists and the agent's tag features are off. infra/bootstrap was checked on a copy without its state file.
- Note: AWS's free-plan page now also lists t8i.micro, t8i.small, t9g.micro and t9g.small, beyond the types in the brief. The choice stands: t8i.small costs $0.02496 an hour in Ohio, more than t3.small.
- Checks: `GOFLAGS=-p=2 make check` exit 0, pytest 110 passed and 8 skipped; `terraform test` 2 runs passed; fmt and validate pass in both roots; shellcheck exit 0 on the rendered user data; actionlint exit 0 on terraform.yml. No Go or Python test added.
- Not verified: nothing has run on a real machine. The user data's logic ran in a container with stubs for systemctl, blkid, mkfs, mount and swapon (new disk, disk with data, missing disk, blkid error, failed mount, failure after the unmask). Not seen for real: the disk's name under /dev/disk/by-id, the agent joining the cluster under the boundary, a Session Manager shell.
- Open: whether Kafka, Postgres, monitoring and the services fit in 2 GB plus swap; measure it once the task definitions exist.
- Open: /data/postgres and /data/kafka are owned by root. The task definitions must run images that take ownership, or set it.
- Open: turning the switch off deletes the data volume and leaves only its final snapshot; nothing here restores from a snapshot.
- Before switching on: Ryan applies infra/bootstrap (its README, "Before the live host"); the rows above go into docs/budget.md.

## For METRICS.md
Nothing measured.

## For docs/resume_log.md
No entry: nothing runs yet.
