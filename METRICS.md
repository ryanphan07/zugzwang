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

## Research

| metric | value | date | dataset month | how measured | commit |
|---|---|---|---|---|---|

## Live lane and load

| metric | value | date | how measured | commit |
|---|---|---|---|---|

## Cost

| metric | value | date | how measured | commit |
|---|---|---|---|---|
