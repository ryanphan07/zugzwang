"""One month of population games through the sessions job and the H1/H2 estimators (D53).

    python -m zugzwang.month --month YYYY-MM --data <dir or s3://bucket> [--days n] [--overwrite] [--holdout]

Reads <data>/parquet/month=M/ (the parser's output, D45) and writes
results_dir(): <data>/results/month=M/ for a full month (the prefix Athena
reads) or <data>/results/smoke/month=M/days=N/ for a --days run (D71). It holds
player_games/, summary.json (counts only), estimates.json (full month only)
and _SUCCESS last; the family job (zugzwang.family, D73) and the spread job
(zugzwang.spread) later add their own results next to them, which a month rerun
deletes. A full run refuses a prefix
that already holds output unless --overwrite is given (D71). Every check runs
before the step it guards; a failed check exits 1 and leaves no results/_SUCCESS.
stdout carries counts, durations and paths, never a residual or an estimate.
On AWS Glue the script spark/glue_month.py calls main(); Glue's own arguments
(--JOB_NAME and the rest) are ignored.
"""

import argparse
import calendar
import dataclasses
import json
import math
import re
import sys
import time
from datetime import UTC, datetime, timedelta

from pyspark.sql import DataFrame, SparkSession
from pyspark.sql import functions as F

from zugzwang import estimate, fs, sessions

HOLDOUT_MONTH = "2026-11"  # D23; only the holdout confirmation (Z2-S5) passes --holdout
SUCCESS = "_SUCCESS"
PARSE_STATS = "_parse_stats.json"
# Written by zugzwang.family (D73) into the same results prefix, computed from this job's player_games.
FAMILY_JSON = "loss_type_family.json"
FAMILY_SUCCESS = "_FAMILY_SUCCESS"
SPREAD_JSON = "player_spread.json"  # written by zugzwang.spread, from the same player_games


class CheckFailed(Exception):
    """A guard or a count check failed; nothing new is marked complete."""


def guard(month: str, data: str, holdout: bool) -> None:
    """D41 and D23: personal data never feeds an estimator; the holdout month needs --holdout."""
    if not re.fullmatch(r"20\d{2}-(0[1-9]|1[0-2])", month):
        raise CheckFailed(f"month must be YYYY-MM, got {month!r}")
    norm = data.rstrip("/") + "/"
    if "/personal/" in norm or norm.startswith(("data/personal", "./data/personal", "personal/")):
        raise CheckFailed("refusing a personal-data path: personal history never feeds an estimator (D41)")
    if month == HOLDOUT_MONTH and not holdout:
        raise CheckFailed(f"{HOLDOUT_MONTH} is the holdout month (D23); it needs --holdout")


def results_dir(data: str, month: str, days: int | None) -> str:
    """Where a run writes (D71). Keep in step with RESULTS in .github/scripts/run-spark.sh.

    Athena reads results/month=M/ only, so a --days run never touches or feeds it.
    """
    if days is None:
        return fs.join(data, "results", f"month={month}")
    return fs.join(data, "results", "smoke", f"month={month}", f"days={days}")


def days_in(month: str) -> int:
    year, mon = (int(x) for x in month.split("-"))
    return calendar.monthrange(year, mon)[1]


def parse_counts(stats: dict) -> dict:
    """The parser's stage counts; games kept are those neither dropped nor failed (internal/parse)."""
    dropped = sum(stats["dropped"].values())
    return {
        "games_read": stats["games_read"],
        "parse_errors": stats["parse_errors"],
        "games_dropped": dropped,
        "games_kept": stats["games_read"] - stats["parse_errors"] - dropped,
        "rows_written": stats["rows_written"],
    }


def _finite(v):
    return None if isinstance(v, float) and not math.isfinite(v) else v


def result_row(r: estimate.Result) -> dict:
    """A Result as JSON-ready fields, non-finite values as None."""
    return {k: _finite(v) for k, v in dataclasses.asdict(r).items()}


def estimates_json(month: str, results: dict) -> str:
    """H1 and H2 (Holm over 2) and the secondary breakdowns; zugzwang.family runs the family (D54)."""
    out: dict = {"month": month}
    for key in ("primary", "secondary"):
        out[key] = [result_row(r) for r in results[key]]
    return json.dumps(out, indent=2, sort_keys=True, allow_nan=False) + "\n"


def _days_filter(df: DataFrame, month: str, days: int) -> DataFrame:
    end = datetime.fromisoformat(f"{month}-01").replace(tzinfo=UTC) + timedelta(days=days)
    return df.filter(F.col("utc_start").cast("timestamp") < F.lit(end))


def run(
    spark: SparkSession,
    month: str,
    data: str,
    days: int | None = None,
    holdout: bool = False,
    replicates: int = estimate.REPLICATES,
    log=print,
    overwrite: bool = False,
) -> dict:
    """Runs the month and returns summary.json's content; raises CheckFailed on any failed check."""
    guard(month, data, holdout)
    if days is not None and not 1 <= days <= days_in(month) - 1:
        raise CheckFailed(f"days must be 1-{days_in(month) - 1} for {month}, got {days}")
    src = fs.join(data, "parquet", f"month={month}")
    if overwrite and days is not None:
        raise CheckFailed(
            "--overwrite applies to a full month only; a --days run replaces its own smoke prefix"
        )
    dst = results_dir(data, month, days)
    timings: dict[str, float] = {}

    if not fs.exists(spark, fs.join(src, SUCCESS)):
        raise CheckFailed(f"{src}/{SUCCESS} is missing: the parse did not finish (D45)")

    t = time.monotonic()
    counts = parse_counts(json.loads(fs.read_text(spark, fs.join(src, PARSE_STATS))))
    df = spark.read.parquet(src)
    parquet_rows = df.count()
    timings["count_s"] = time.monotonic() - t
    log(f"parse: {json.dumps(counts, sort_keys=True)} parquet_rows={parquet_rows}")
    if counts["rows_written"] != 2 * counts["games_kept"]:
        raise CheckFailed(
            f"parse stats: rows_written {counts['rows_written']} != 2 x games kept {counts['games_kept']}"
        )
    if days is None and parquet_rows != counts["rows_written"]:
        raise CheckFailed(f"Parquet has {parquet_rows} rows but the parse wrote {counts['rows_written']}")
    if days is not None:
        df = _days_filter(df, month, days)

    if days is None and not overwrite and fs.has_output(spark, dst):
        raise CheckFailed(f"{dst} already holds output; pass --overwrite to replace a full month (D71)")

    # Mark the month incomplete before touching anything under it. A family result
    # or a spread computed from the old player_games goes too (D73).
    for name in (SUCCESS, FAMILY_SUCCESS, FAMILY_JSON, SPREAD_JSON, "summary.json", "estimates.json"):
        fs.delete(spark, fs.join(dst, name))

    t = time.monotonic()
    table = sessions.write_table(df, dst)
    timings["sessions_s"] = time.monotonic() - t
    excluded = sum(table["rows_excluded"].values())
    if table["rows_read"] != table["rows_written"] + excluded:
        fs.delete(spark, fs.join(dst, "player_games"), recursive=True)
        raise CheckFailed(
            f"sessions: rows_read {table['rows_read']} != "
            f"rows_written {table['rows_written']} + excluded {excluded}"
        )
    if days is None and table["rows_read"] != parquet_rows:
        fs.delete(spark, fs.join(dst, "player_games"), recursive=True)
        raise CheckFailed(f"sessions read {table['rows_read']} rows, the Parquet has {parquet_rows}")
    summary = {"month": month, "days": days, "parse": counts, "parquet_rows": parquet_rows, **table}

    t = time.monotonic()
    results = estimate.estimate(spark.read.parquet(fs.join(dst, "player_games")), replicates, loss_types=())
    timings["estimators_s"] = time.monotonic() - t
    if days is None:
        fs.write_text(spark, fs.join(dst, "estimates.json"), estimates_json(month, results))
    # A partial run only times the estimators: no estimate from part of a month is written or printed.

    fs.write_text(spark, fs.join(dst, "summary.json"), json.dumps(summary, indent=2, sort_keys=True) + "\n")
    fs.write_text(spark, fs.join(dst, SUCCESS), "")
    log(f"summary: {json.dumps(summary, sort_keys=True)}")
    log("timings: " + " ".join(f"{k}={v:.1f}" for k, v in timings.items()))
    log(f"wrote {dst}/ (player_games, summary.json{', estimates.json' if days is None else ''}, {SUCCESS})")
    return summary


def parse_args(argv: list[str]) -> argparse.Namespace:
    p = argparse.ArgumentParser(description=__doc__.splitlines()[0], allow_abbrev=False)
    p.add_argument("--month", required=True, help="YYYY-MM")
    p.add_argument("--data", required=True, help="directory or s3://bucket holding parquet/ and results/")
    p.add_argument("--days", type=int, default=None, help="first n days only: counts, timings, no estimates")
    p.add_argument("--overwrite", action="store_true", help="replace an existing full-month output (D71)")
    p.add_argument("--holdout", action="store_true", help="allow the holdout month (Z2-S5 only)")
    # Glue passes its own arguments (--JOB_NAME, --TempDir, ...); they are not ours.
    args, _ = p.parse_known_args(argv)
    return args


def main(argv: list[str] | None = None, spark: SparkSession | None = None) -> int:
    args = parse_args(sys.argv[1:] if argv is None else argv)
    start = time.monotonic()
    own = spark is None
    if own:
        spark = sessions.session(driver_memory=None, master=None)
        spark.sparkContext.setLogLevel("WARN")
    try:
        run(spark, args.month, args.data, args.days, args.holdout, overwrite=args.overwrite)
    except CheckFailed as e:
        print(f"error: {e}", file=sys.stderr)
        return 1
    finally:
        if own:
            spark.stop()
    print(f"wall_time_s={time.monotonic() - start:.1f}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
