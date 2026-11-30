# Budget

Target: $0 out of pocket on the AWS free plan (D8). The free plan cannot charge a card until upgraded, and it closes the account after 6 months or when credits run out, whichever comes first. Every billable resource must be listed here before Terraform creates it.

Estimates are rough, from on-demand list prices, region us-west-2; Z2's first session replaces them with priced figures. Measured costs go in METRICS.md.

| Resource | Phase | Estimate |
| --- | --- | --- |
| ECS task to parse one Lichess month (a few hours; raw file streamed, not stored) | Z2 | under $1 per month parsed |
| Glue Spark job, one full-month run | Z2 | $2-5 per run |
| Lambda Stockfish checks | Z2, Z3 | $0: sample sized to the free allowance |
| S3 storage and Athena queries | Z2 on | under $2 a month |
| One EC2 host (Kafka, Postgres, monitoring, Go services) with its disk and public IP | Z3 on | about $30 a month |
| Load balancer for the load test | one week in Z4 | about $4 |

Not allowed without a superseding decision: NAT gateway, MSK, Kinesis, EMR, EKS, RDS (D4, D5, D7).
