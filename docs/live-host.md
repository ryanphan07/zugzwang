# The live host: switching on, a domain, restoring

Switching on worked on 2026-12-27. Adding a domain and restoring a backup are untried. The resources are in infra/main behind `live_host_enabled` (D104, D110, D113-D117).

## Switching on
Everything runs from the repository root, in us-east-2, with Ryan's admin credentials in the environment.
1. Apply the bootstrap changes (infra/bootstrap/README.md, "Before the live host"): `terraform -chdir=infra/bootstrap apply`. One apply covers both the live host's permissions and D116's; expect 0 to add, 2 to change, 0 to destroy, otherwise answer `no`.
2. Check that docs/budget.md has the live host's, the public address's and the daily backup's rows (it does as of 2026-12-25). `live_host_enabled` must not be true without them.
3. After the live services (D110) are applied, set both secrets once:
```
aws ssm put-parameter --region us-east-2 --name /zz/ZZ_TOKEN_KEY --type SecureString --overwrite --value "$(openssl rand -base64 32)"
aws ssm put-parameter --region us-east-2 --name /zz/ZZ_POSTGRES_PASSWORD --type SecureString --overwrite --value "$(openssl rand -hex 32)"
```
   /zz/ZZ_PLAYER_SALT and /zz/ZZ_CONTACT_EMAIL must hold real values too; the month parse already needs them.
4. A PR sets `default = true` for `live_host_enabled` in infra/main/host.tf. Both `off_by_default` test runs rely on the default, so that PR gives each `variables { live_host_enabled = false }`. Ryan merges and approves aws-apply. Hourly costs start here.
5. Open the site at the output `live_site_url`, printed at the end of the apply job's log. A Session Manager port forward to 8080 does not work, because the site is not on loopback.
- The first apply takes longer: AWS says a VPC origin needs up to 15 minutes, and the distribution follows. zz-apply's credentials last 60 minutes.
- New AWS accounts are sometimes refused CloudFront until support verifies them (from memory, not checked for this account). The apply would then stop at the distribution.
- ECS reads a secret only when a task starts. After changing one: `aws ecs update-service --region us-east-2 --cluster zz --service zz-live-site --force-new-deployment`, and the same for zz-live-tracker if it uses that secret.
- Postgres reads the password only when the database is first created. Changing the parameter later does not change the database: `ALTER ROLE zugzwang PASSWORD ...` must be run in it as well, then new deployments of the site and the tracker.
- A changed token key makes the stored Lichess tokens and cookies unreadable; players sign in again (read from how the key is used, not tested).

## Adding a domain later
1. A PR sets the default of `live_domain` in infra/main/live_public.tf; Ryan merges and approves.
2. Create every record from the output `live_dns_records` at the DNS provider and leave them there. If the domain has CAA records, they must allow amazon.com.
3. When AWS has issued the certificate, rerun the newest Terraform run on main (`gh run rerun <id>`) and approve. Everyone signs in again.

## Restore the live database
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
