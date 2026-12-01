# Resume log

Append-only facts for Ryan's experience bank. Format and rules: the Resume log section of CLAUDE.md.

## 2026-12-01 — z1-s03-history-reconcile
**Built:** Readers for one Chess.com and one Lichess account that write the parser's Parquet schema; a check of per-day parser game counts against Lichess's Hugging Face Parquet copy; a counts-only dry run of sample, parse and Spark on three days and on both personal histories.
**How:** Go (net/http range requests, httptest replay of synthetic fixtures, parquet-go footer and row-group statistics), one sequential HTTP client with a 60 s wait after a 429, a normalize hook in the existing parse pipeline, PySpark 4.1.1 in Docker, make.
**Measured:** METRICS.md rows dated 2026-12-01: Sample 2026-10 days 1-3, Sample 2025-09 days 1-3, Parse 2026-10 days 1-3, Parse 2025-09 days 1-3, Reconcile 2025-09, Spark sessions 2026-10 days 1-3, History Chess.com, History Lichess, Spark sessions for both histories, Population sample cleanup.
**Unverified:** 2026-10 reconciliation (Hugging Face has no 2026 files yet); the Spark job on AWS Glue.
