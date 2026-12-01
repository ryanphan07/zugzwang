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

Nothing created here has an hourly price: no public IPv4 address ($0.005 an hour each), no NAT gateway, no KMS key ($1 a month), no interface endpoint.

## Not yet created (rough estimates)
| Resource | Phase | Estimate |
| --- | --- | --- |
| ECS task to parse one Lichess month (a few hours; raw file streamed, not stored) | Z2 | not yet created; under $1 per month parsed |
| Glue Spark job, one full-month run | Z2 | not yet created; $2-5 per run |
| Lambda Stockfish checks | Z2, Z3 | not yet created; $0: sample sized to the free allowance |
| S3 storage and Athena queries (the data itself) | Z2 on | not yet created; under $2 a month |
| One EC2 host (Kafka, Postgres, monitoring, Go services) with its disk and public IP | Z3 on | not yet created; about $30 a month |
| Load balancer for the load test | one week in Z4 | not yet created; about $4 |

Not allowed without a superseding decision: NAT gateway, MSK, Kinesis, EMR, EKS, RDS (D4, D5, D7).
