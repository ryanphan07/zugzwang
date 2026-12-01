# Metrics

Every value must be an exact number with its source (a make target, a CI run, an AWS bill line or a command Ryan ran). Every row carries a date and a commit SHA; research rows also carry the dataset month and the engine version. Nothing is estimated or rounded. Add new rows; never edit or delete an existing row.

## Pipeline

| metric | value | date | how measured | commit |
|---|---|---|---|---|
| Sample 2026-10 day 1: compressed bytes streamed | 993127408 | 2026-11-30 | `make sample MONTH=2026-10 DAYS=1`, program output; Ryan's laptop: AMD Ryzen AI 7 PRO 350 (16 threads), 9.7 GiB RAM, WSL2 Linux 6.6.87.2, Go 1.24.7 | 9409909 (PR #1) |
| Sample 2026-10: monthly file size, bytes (Content-Length) | 30982323881 | 2026-11-30 | `make sample MONTH=2026-10 DAYS=1`, program output; Ryan's laptop: AMD Ryzen AI 7 PRO 350 (16 threads), 9.7 GiB RAM, WSL2 Linux 6.6.87.2, Go 1.24.7 | 9409909 (PR #1) |
| Sample 2026-10 day 1: games kept | 3035388 | 2026-11-30 | `make sample MONTH=2026-10 DAYS=1`, program output; Ryan's laptop: AMD Ryzen AI 7 PRO 350 (16 threads), 9.7 GiB RAM, WSL2 Linux 6.6.87.2, Go 1.24.7 | 9409909 (PR #1) |
| Sample 2026-10 day 1: wall time, download included | 11m11.52s | 2026-11-30 | `make sample MONTH=2026-10 DAYS=1`, program output; Ryan's laptop: AMD Ryzen AI 7 PRO 350 (16 threads), 9.7 GiB RAM, WSL2 Linux 6.6.87.2, Go 1.24.7 | 9409909 (PR #1) |
| Parse 2026-10 day 1: games read | 3035388 | 2026-11-30 | `make parse IN=data/raw/2026-10-d1.pgn.zst`, program output; Ryan's laptop: AMD Ryzen AI 7 PRO 350 (16 threads), 9.7 GiB RAM, WSL2 Linux 6.6.87.2, Go 1.24.7 | a9dd666 (PR #1) |
| Parse 2026-10 day 1: rows written | 6024142 | 2026-11-30 | `make parse IN=data/raw/2026-10-d1.pgn.zst`, program output; Ryan's laptop: AMD Ryzen AI 7 PRO 350 (16 threads), 9.7 GiB RAM, WSL2 Linux 6.6.87.2, Go 1.24.7 | a9dd666 (PR #1) |
| Parse 2026-10 day 1: games dropped, variant (2 rows each) | 0 | 2026-11-30 | `make parse IN=data/raw/2026-10-d1.pgn.zst`, program output; Ryan's laptop: AMD Ryzen AI 7 PRO 350 (16 threads), 9.7 GiB RAM, WSL2 Linux 6.6.87.2, Go 1.24.7 | a9dd666 (PR #1) |
| Parse 2026-10 day 1: games dropped, bot (2 rows each) | 15194 | 2026-11-30 | `make parse IN=data/raw/2026-10-d1.pgn.zst`, program output; Ryan's laptop: AMD Ryzen AI 7 PRO 350 (16 threads), 9.7 GiB RAM, WSL2 Linux 6.6.87.2, Go 1.24.7 | a9dd666 (PR #1) |
| Parse 2026-10 day 1: games dropped, no_result (2 rows each) | 323 | 2026-11-30 | `make parse IN=data/raw/2026-10-d1.pgn.zst`, program output; Ryan's laptop: AMD Ryzen AI 7 PRO 350 (16 threads), 9.7 GiB RAM, WSL2 Linux 6.6.87.2, Go 1.24.7 | a9dd666 (PR #1) |
| Parse 2026-10 day 1: games dropped, no_clock (2 rows each) | 7800 | 2026-11-30 | `make parse IN=data/raw/2026-10-d1.pgn.zst`, program output; Ryan's laptop: AMD Ryzen AI 7 PRO 350 (16 threads), 9.7 GiB RAM, WSL2 Linux 6.6.87.2, Go 1.24.7 | a9dd666 (PR #1) |
| Parse 2026-10 day 1: parse errors | 0 | 2026-11-30 | `make parse IN=data/raw/2026-10-d1.pgn.zst`, program output; Ryan's laptop: AMD Ryzen AI 7 PRO 350 (16 threads), 9.7 GiB RAM, WSL2 Linux 6.6.87.2, Go 1.24.7 | a9dd666 (PR #1) |
| Parse 2026-10 day 1: wall time | 2m11.13s | 2026-11-30 | `make parse IN=data/raw/2026-10-d1.pgn.zst`, program output; Ryan's laptop: AMD Ryzen AI 7 PRO 350 (16 threads), 9.7 GiB RAM, WSL2 Linux 6.6.87.2, Go 1.24.7 | a9dd666 (PR #1) |
| Spark sessions 2026-10 day 1: rows read | 6024142 | 2026-11-30 | `make spark-local IN=data/parquet/2026-10-d1 OUT=data/spark/2026-10-d1`, OUT/summary.json and program output; one-day input, so sessions are cut at midnight UTC; Ryan's laptop: AMD Ryzen AI 7 PRO 350 (16 threads), 9.7 GiB RAM, WSL2 Linux 6.6.87.2, Docker 29.9.2, Spark 4.1.1 local[*], driver memory 4g | 1227ed1 (PR #3) |
| Spark sessions 2026-10 day 1: rows written | 6024066 | 2026-11-30 | `make spark-local IN=data/parquet/2026-10-d1 OUT=data/spark/2026-10-d1`, OUT/summary.json and program output; one-day input, so sessions are cut at midnight UTC; Ryan's laptop: AMD Ryzen AI 7 PRO 350 (16 threads), 9.7 GiB RAM, WSL2 Linux 6.6.87.2, Docker 29.9.2, Spark 4.1.1 local[*], driver memory 4g | 1227ed1 (PR #3) |
| Spark sessions 2026-10 day 1: rows excluded, rules_infraction_loss | 76 | 2026-11-30 | `make spark-local IN=data/parquet/2026-10-d1 OUT=data/spark/2026-10-d1`, OUT/summary.json and program output; one-day input, so sessions are cut at midnight UTC; Ryan's laptop: AMD Ryzen AI 7 PRO 350 (16 threads), 9.7 GiB RAM, WSL2 Linux 6.6.87.2, Docker 29.9.2, Spark 4.1.1 local[*], driver memory 4g | 1227ed1 (PR #3) |
| Spark sessions 2026-10 day 1: rows excluded, unterminated_loss | 0 | 2026-11-30 | `make spark-local IN=data/parquet/2026-10-d1 OUT=data/spark/2026-10-d1`, OUT/summary.json and program output; one-day input, so sessions are cut at midnight UTC; Ryan's laptop: AMD Ryzen AI 7 PRO 350 (16 threads), 9.7 GiB RAM, WSL2 Linux 6.6.87.2, Docker 29.9.2, Spark 4.1.1 local[*], driver memory 4g | 1227ed1 (PR #3) |
| Spark sessions 2026-10 day 1: players | 680064 | 2026-11-30 | `make spark-local IN=data/parquet/2026-10-d1 OUT=data/spark/2026-10-d1`, OUT/summary.json and program output; one-day input, so sessions are cut at midnight UTC; Ryan's laptop: AMD Ryzen AI 7 PRO 350 (16 threads), 9.7 GiB RAM, WSL2 Linux 6.6.87.2, Docker 29.9.2, Spark 4.1.1 local[*], driver memory 4g | 1227ed1 (PR #3) |
| Spark sessions 2026-10 day 1: sessions (30-minute gap) | 1659498 | 2026-11-30 | `make spark-local IN=data/parquet/2026-10-d1 OUT=data/spark/2026-10-d1`, OUT/summary.json and program output; one-day input, so sessions are cut at midnight UTC; Ryan's laptop: AMD Ryzen AI 7 PRO 350 (16 threads), 9.7 GiB RAM, WSL2 Linux 6.6.87.2, Docker 29.9.2, Spark 4.1.1 local[*], driver memory 4g | 1227ed1 (PR #3) |
| Spark sessions 2026-10 day 1: h1 treated games | 638831 | 2026-11-30 | `make spark-local IN=data/parquet/2026-10-d1 OUT=data/spark/2026-10-d1`, OUT/summary.json and program output; one-day input, so sessions are cut at midnight UTC; Ryan's laptop: AMD Ryzen AI 7 PRO 350 (16 threads), 9.7 GiB RAM, WSL2 Linux 6.6.87.2, Docker 29.9.2, Spark 4.1.1 local[*], driver memory 4g | 1227ed1 (PR #3) |
| Spark sessions 2026-10 day 1: h2 treated games | 39288 | 2026-11-30 | `make spark-local IN=data/parquet/2026-10-d1 OUT=data/spark/2026-10-d1`, OUT/summary.json and program output; one-day input, so sessions are cut at midnight UTC; Ryan's laptop: AMD Ryzen AI 7 PRO 350 (16 threads), 9.7 GiB RAM, WSL2 Linux 6.6.87.2, Docker 29.9.2, Spark 4.1.1 local[*], driver memory 4g | 1227ed1 (PR #3) |
| Spark sessions 2026-10 day 1: overlap-excluded games (gap below -60 s) | 31920 | 2026-11-30 | `make spark-local IN=data/parquet/2026-10-d1 OUT=data/spark/2026-10-d1`, OUT/summary.json and program output; one-day input, so sessions are cut at midnight UTC; Ryan's laptop: AMD Ryzen AI 7 PRO 350 (16 threads), 9.7 GiB RAM, WSL2 Linux 6.6.87.2, Docker 29.9.2, Spark 4.1.1 local[*], driver memory 4g | 1227ed1 (PR #3) |
| Spark sessions 2026-10 day 1: games, speed_class ultrabullet | 55576 | 2026-11-30 | `make spark-local IN=data/parquet/2026-10-d1 OUT=data/spark/2026-10-d1`, OUT/summary.json and program output; one-day input, so sessions are cut at midnight UTC; Ryan's laptop: AMD Ryzen AI 7 PRO 350 (16 threads), 9.7 GiB RAM, WSL2 Linux 6.6.87.2, Docker 29.9.2, Spark 4.1.1 local[*], driver memory 4g | 1227ed1 (PR #3) |
| Spark sessions 2026-10 day 1: games, speed_class bullet | 2138233 | 2026-11-30 | `make spark-local IN=data/parquet/2026-10-d1 OUT=data/spark/2026-10-d1`, OUT/summary.json and program output; one-day input, so sessions are cut at midnight UTC; Ryan's laptop: AMD Ryzen AI 7 PRO 350 (16 threads), 9.7 GiB RAM, WSL2 Linux 6.6.87.2, Docker 29.9.2, Spark 4.1.1 local[*], driver memory 4g | 1227ed1 (PR #3) |
| Spark sessions 2026-10 day 1: games, speed_class blitz | 2788233 | 2026-11-30 | `make spark-local IN=data/parquet/2026-10-d1 OUT=data/spark/2026-10-d1`, OUT/summary.json and program output; one-day input, so sessions are cut at midnight UTC; Ryan's laptop: AMD Ryzen AI 7 PRO 350 (16 threads), 9.7 GiB RAM, WSL2 Linux 6.6.87.2, Docker 29.9.2, Spark 4.1.1 local[*], driver memory 4g | 1227ed1 (PR #3) |
| Spark sessions 2026-10 day 1: games, speed_class rapid | 1008387 | 2026-11-30 | `make spark-local IN=data/parquet/2026-10-d1 OUT=data/spark/2026-10-d1`, OUT/summary.json and program output; one-day input, so sessions are cut at midnight UTC; Ryan's laptop: AMD Ryzen AI 7 PRO 350 (16 threads), 9.7 GiB RAM, WSL2 Linux 6.6.87.2, Docker 29.9.2, Spark 4.1.1 local[*], driver memory 4g | 1227ed1 (PR #3) |
| Spark sessions 2026-10 day 1: games, speed_class classical | 33637 | 2026-11-30 | `make spark-local IN=data/parquet/2026-10-d1 OUT=data/spark/2026-10-d1`, OUT/summary.json and program output; one-day input, so sessions are cut at midnight UTC; Ryan's laptop: AMD Ryzen AI 7 PRO 350 (16 threads), 9.7 GiB RAM, WSL2 Linux 6.6.87.2, Docker 29.9.2, Spark 4.1.1 local[*], driver memory 4g | 1227ed1 (PR #3) |
| Spark sessions 2026-10 day 1: wall time, Spark job (wall_time_s) | 150.6 s | 2026-11-30 | `make spark-local IN=data/parquet/2026-10-d1 OUT=data/spark/2026-10-d1`, OUT/summary.json and program output; one-day input, so sessions are cut at midnight UTC; Ryan's laptop: AMD Ryzen AI 7 PRO 350 (16 threads), 9.7 GiB RAM, WSL2 Linux 6.6.87.2, Docker 29.9.2, Spark 4.1.1 local[*], driver memory 4g | 1227ed1 (PR #3) |

## Research

| metric | value | date | dataset month | how measured | commit |
|---|---|---|---|---|---|

## Live lane and load

| metric | value | date | how measured | commit |
|---|---|---|---|---|

## Cost

| metric | value | date | how measured | commit |
|---|---|---|---|---|
