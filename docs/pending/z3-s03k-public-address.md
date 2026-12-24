# Pending: z3-s03k-public-address (2026-12-24)

Builds on z3-s03f-live-services (#53). Where the two disagree, this file is newer.

## Decision entries (need numbers)
## D? — 2026-12-24 — The public address: CloudFront with a VPC origin, let in by CloudFront's own security group
Decision: infra/main/live_public.tf puts a CloudFront distribution in front of the site, behind `live_host_enabled`. It reaches the host through a VPC origin, on the host's private address, port 8080, over plain HTTP inside AWS. The site listens on that address; Postgres, Kafka and the tracker's metrics stay on 127.0.0.1. The one inbound rule names the security group CloudFront makes for VPC origins as its source, and aws_vpc_security_group_rules_exclusive removes any other rule. HTTP is redirected; HTTP/2 and 3 are on; pages use the managed policy CachingDisabled and get every header, cookie and query string plus CloudFront-Viewer-Address and CloudFront-Viewer-TLS; `/static/*` uses CachingOptimized and is kept 5 minutes. There are no access logs. ZZ_BASE_URL is the distribution's own address, or `live_domain` once its certificate is issued. `live_base_url` is now empty by default and only overrides that.
Alternative: a custom origin on the instance's public DNS name, open to CloudFront's managed prefix list, with a secret header; a load balancer (about $16 a month, from memory); Caddy with Let's Encrypt on the host and ports 80 and 443 open.
Why: AWS's page on VPC origins (https://docs.aws.amazon.com/AmazonCloudFront/latest/DeveloperGuide/private-content-vpc-origins.html, read 2026-12-24) describes origins in private subnets, but does not rule a public one out: its steps for an existing distribution test and promote the VPC origin first and make the subnet private afterwards. The prefix list was not used although the page offers it: it holds the addresses of every AWS customer's distributions, and this host has a public address (it needs one, because there is no NAT gateway), so a stranger's distribution could reach the site and send any visitor address. CachingDisabled also matters for safety: under other policies CloudFront keeps error pages for 10 seconds even with no-store and may answer simultaneous visitors with one response (https://docs.aws.amazon.com/AmazonCloudFront/latest/DeveloperGuide/HTTPStatusCodes.html). The site's "Many imports are waiting" page is such an error page and sets a session cookie.
Tradeoff: AWS does not say in so many words that a public subnet works; the first apply shows it. If it does not, the fallback is the custom origin above. A VPC origin cannot be changed while in use, so a new machine gets a new one (create_before_destroy). Terraform applies that order to everything the VPC origin depends on, so a replaced host is now created before the old one is removed; the data disk still moves only after the old machine has stopped. The last leg is not encrypted, but stays inside AWS.

## D? — 2026-12-24 — live_domain moves the site in two applies, with no second setting
Decision: setting `live_domain` requests a certificate in us-east-1 and prints the DNS records in the output `live_dns_records`. The alias, the certificate and the base URL change only when the certificate's status is ISSUED, which the next apply sees.
Alternative: aws_acm_certificate_validation, which holds the apply open until the DNS record exists, while the record is known only after an apply; a second on/off variable.
Why: the first apply always succeeds and the site keeps running on the free address meanwhile.
Tradeoff: the second apply has to be started by hand (rerun the workflow). Moving signs everyone out, because cookies belong to one address. After the move the free address still shows pages, but a sign-in started there ends in "Sign-in expired".

## D? — 2026-12-24 — A limit on sign-in requests per visitor, in memory
Decision: /auth/login and /auth/callback together take 20 requests per visitor in 10 minutes, then answer 429. A visitor is an IPv4 address or an IPv6 /64, read from CloudFront-Viewer-Address only when ZZ_BEHIND_CLOUDFRONT is true, otherwise from the connection. At most 10,000 visitors are remembered per window; further new ones are refused. The site also refuses connections older than TLS 1.2, using CloudFront-Viewer-TLS, and sends HSTS (one year) when its address is https. The other security headers were already sent.
Alternative: a limit on /auth/login only; AWS WAF (monthly cost, out of scope); a limit in Postgres.
Why: /auth/login never calls Lichess. The callback does, and one login cookie can be replayed there with made-up codes for 10 minutes, each time using the one Lichess slot (D2). On its free address CloudFront always accepts TLS 1.0, whatever is configured (https://docs.aws.amazon.com/AmazonCloudFront/latest/DeveloperGuide/DownloadDistValuesGeneral.html), so the site has to refuse it.
Tradeoff: people behind one shared address share 10 sign-ins per 10 minutes. An attacker with many addresses is not stopped. Files under /static/ that CloudFront already holds are still sent over old TLS. A restart forgets the counts.

## D? — 2026-12-24 — One bootstrap change for the rest of the live lane
Decision: zz-apply may also pass /zz/ roles to EventBridge Scheduler. The workload boundary gains ecs:RunTask on zz-* task definitions in cluster zz, iam:PassRole on /zz/ roles to ECS tasks, and sns:Publish to zz-* topics.
Alternative: also listing CloudFront, certificates, S3, SNS, CloudWatch and Scheduler for zz-apply.
Why: zz-apply has PowerUserAccess, which already allows all of those, including the service-linked role for VPC origins (https://docs.aws.amazon.com/aws-managed-policy/latest/reference/PowerUserAccess.html, v12). Narrow statements next to it would allow nothing new and would look like a limit that is not there. zz-backup-* needs nothing in the boundary, which already has s3:*.
Tradeoff: zz-apply stays as wide as D39 made it; the names are narrow only for passing roles and for workloads. The boundary now contains one IAM action.

## For docs/budget.md
**`live_host_enabled` must not be set to true before these rows and those of z3-s03b-live-host are in docs/budget.md.**

### Public address (infra/main live_public.tf), not created while live_host_enabled is false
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

## Switching on (replaces step 5 of z3-s03f-live-services, and adds to step 1)
- One `terraform -chdir=infra/bootstrap apply` after this PR is merged covers #47's change and this one: still 0 to add, 2 to change, 0 to destroy.
- The site opens at the output `live_site_url`, printed at the end of the apply job's log. The Session Manager port forward to 8080 no longer works, because the site is not on loopback any more.
- The first apply takes longer: AWS says a VPC origin needs up to 15 minutes, and the distribution follows. zz-apply's credentials last 60 minutes.
- New AWS accounts are sometimes refused CloudFront until support verifies them (from memory, not checked for this account). The apply would then stop at the distribution.

## Adding a domain later
1. A PR sets the default of `live_domain` in infra/main/live_public.tf; Ryan merges and approves.
2. Create every record from the output `live_dns_records` at the DNS provider and leave them there. If the domain has CAA records, they must allow amazon.com.
3. When AWS has issued the certificate, rerun the newest Terraform run on main (`gh run rerun <id>`) and approve. Everyone signs in again.

## For CLAUDE.md
- Nothing new; the `terraform test` line in docs/pending/z3-s03b-live-host.md covers infra/main. The same command works in infra/bootstrap and CI now runs it there too.

## For docs/STATUS.md
- Done: infra/main/live_public.tf, tests/live_public.tftest.hcl, infra/bootstrap/tests/roles.tftest.hcl, internal/web/limit.go and public_test.go (new); host.tf (rules as resources of their own); live_services.tf (site address, base URL, ZZ_BEHIND_CLOUDFRONT); bootstrap roles.tf and README.md; web.go (HSTS, old TLS, static caching); config, serve.go, .env.example; terraform.yml runs `terraform test` for both roots.
- Deviations: (1) the free address cannot be limited to TLS 1.2 in CloudFront, so the site refuses older versions, except for cached static files. (2) CloudFront's own security group instead of its prefix list. (3) The limit covers the callback too, because /auth/login alone never reaches Lichess. (4) Most of the bootstrap permissions asked for already exist through PowerUserAccess and were not repeated. (5) `live_base_url` is empty by default instead of the localhost address. (6) The inbound rule's source is checked by reading live_public.tf, because a plan does not know the ID of a group that does not exist yet.
- Checks: `make lint stream-up`, then `make -j2 check` with GOFLAGS=-p=4: exit 0; Go tests pass with -race; pytest 110 passed, 8 skipped; holdout-test.sh skipped its gate and chain tests (no jq here). After it only infra/ text, docs and one rule description changed. `terraform test`: 9 runs passed in infra/main, 1 in infra/bootstrap (on a copy without the state file); fmt and validate pass in both. 9 Go tests added. 12 deliberate mistakes (7 in Go, 5 in Terraform) each made a test fail. actionlint is not installed here and did not run. CI was not watched: the launch prompt leaves that to the Build board.
- Not verified: nothing has run on AWS. Not seen for real: a VPC origin reaching an instance in a public subnet, the name of CloudFront's security group, the form of an IPv6 CloudFront-Viewer-Address (both forms are handled), replacing a host while CloudFront uses it, a certificate moving from pending to issued.
- Open: sign-in on the free address after a move to a domain fails with "Sign-in expired"; a redirect to the domain would be kinder.
- Open: a changed stylesheet can be up to 5 minutes old after a deploy.

## For METRICS.md
Nothing measured.

## For docs/resume_log.md
No entry: nothing runs on AWS yet.
