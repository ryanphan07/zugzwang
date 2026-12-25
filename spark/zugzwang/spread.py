"""How much the change after a losing run differs from player to player (exploratory).

Not used: the run on real data was dropped on 2026-12-24 (docs/plan.md).

    python -m zugzwang.spread --month YYYY-MM --data <dir or s3a://bucket> [--overwrite] [--holdout]

Reads the month job's player_games (results/month=M/) and splits each player's
sessions into two halves by a hash of session_id. For a player, a speed (bullet
or blitz) and a half,

    D = mean residual of the h1_treated games - mean residual of the in_baseline games

and the spread is the weighted covariance of D_a and D_b across players. The
halves share no games, so luck in one says nothing about the other: what they
have in common belongs to the player. That needs no model of the noise, which
is far larger than the spread. Anything stable that differs between players
counts, not only tilt; tests/test_spread.py reports what comes out when the
truth is known.

Output is results/month=M/player_spread.json, marked exploratory: no p-value and
no verdict. player_games is only read. stdout carries counts, durations and
paths, never an estimate.
"""

import argparse
import json
import math
import sys
import time

from pyspark.sql import DataFrame, SparkSession
from pyspark.sql import functions as F

from zugzwang import estimate, fs, month, sessions
from zugzwang.month import CheckFailed

MIN_TREATED_GAMES = 5  # in each half; the baseline minimum is estimate.MIN_BASELINE_GAMES, also in each half
HALVES = ("a", "b")
GROUPS = {"treated": "h1_treated", "baseline": "in_baseline"}
SUMS = ("w", "wa", "wb", "wab")


def halves(games: DataFrame) -> DataFrame:
    """One row per player and speed with enough games in both halves.

    Columns: player_key, speed_class, treated_a, baseline_a, treated_b, baseline_b (games),
    d_a, d_b, and weight = 1 / (V_a + V_b), where V is the variance D would have if every game
    were a win or a loss with chance expected_score. Draws make V slightly too large, which
    changes how players are weighted and not what is estimated.
    """
    half = F.pmod(F.xxhash64("session_id"), F.lit(2))
    residual = F.col("residual").cast(estimate.EXACT)
    variance = (F.col("expected_score") * (1 - F.col("expected_score"))).cast(estimate.EXACT)
    aggs = []
    for i, h in enumerate(HALVES):
        for group, flag in GROUPS.items():
            here = (half == i) & F.col(flag)
            aggs += [
                F.count_if(here).alias(f"{group}_{h}"),
                F.sum(F.when(here, residual)).cast("double").alias(f"{group}_sum_{h}"),
                F.sum(F.when(here, variance)).cast("double").alias(f"{group}_var_{h}"),
            ]
    enough = F.lit(True)
    for h in HALVES:
        enough = enough & (F.col(f"treated_{h}") >= MIN_TREATED_GAMES)
        enough = enough & (F.col(f"baseline_{h}") >= estimate.MIN_BASELINE_GAMES)

    def mean(group: str, h: str):
        return F.col(f"{group}_sum_{h}") / F.col(f"{group}_{h}")

    def var(group: str, h: str):
        return F.col(f"{group}_var_{h}") / F.pow(F.col(f"{group}_{h}"), F.lit(2))

    return (
        games.filter(F.col("speed_class").isin(sessions.FAST))
        .groupBy("player_key", "speed_class")
        .agg(*aggs)
        .filter(enough)
        .select(
            "player_key",
            "speed_class",
            *[f"{group}_{h}" for h in HALVES for group in GROUPS],
            *[(mean("treated", h) - mean("baseline", h)).alias(f"d_{h}") for h in HALVES],
            (1 / sum((var(g, h) for h in HALVES for g in GROUPS), F.lit(0.0))).alias("weight"),
        )
    )


def _covariance(s: dict[str, float]) -> float:
    if not s["w"]:
        return float("nan")
    return s["wab"] / s["w"] - (s["wa"] / s["w"]) * (s["wb"] / s["w"])


def spread(games: DataFrame, replicates: int = estimate.REPLICATES) -> list[dict]:
    """One dict per speed: players, mean_change, spread, ci_low, ci_high, se and typical_difference.

    spread is a variance, and it is reported as it is when negative. typical_difference is its
    square root, None when the spread is not above zero. A speed with fewer than two eligible
    players has no spread. Players are resampled as in estimate.py: the same Poisson weights,
    and sums in exact decimal, so a rerun is identical (D30, D42).
    """
    per = (
        halves(games)
        .select(
            "player_key",
            "speed_class",
            F.col("weight").alias("w"),
            (F.col("weight") * F.col("d_a")).alias("wa"),
            (F.col("weight") * F.col("d_b")).alias("wb"),
            (F.col("weight") * F.col("d_a") * F.col("d_b")).alias("wab"),
        )
        .cache()
    )
    totals = {
        r["speed_class"]: r.asDict()
        for r in per.groupBy("speed_class")
        .agg(
            F.count("*").alias("players"),
            *[F.sum(F.col(c).cast(estimate.EXACT)).cast("double").alias(c) for c in SUMS],
        )
        .collect()
    }
    draws = (
        per.crossJoin(games.sparkSession.range(replicates).withColumnRenamed("id", "replicate"))
        .withColumn("k", estimate.poisson_weight(F.col("player_key"), F.col("replicate")))
        .groupBy("replicate", "speed_class")
        # The product is taken in double and only then cast: decimal(38,18) times an integer
        # would leave Spark 7 decimal places.
        .agg(*[F.sum((F.col("k") * F.col(c)).cast(estimate.EXACT)).cast("double").alias(c) for c in SUMS])
        .collect()
    )
    per.unpersist()
    reps: dict[str, list[float]] = {}
    for r in draws:
        reps.setdefault(r["speed_class"], []).append(_covariance(r.asDict()))

    out = []
    for speed in sessions.FAST:
        t = totals.get(speed, {"players": 0})
        row = {"speed_class": speed, "players": t["players"]}
        row |= dict.fromkeys(("mean_change", "spread", "ci_low", "ci_high", "se", "typical_difference"))
        if t["players"] >= 2:
            value = _covariance(t)
            row["mean_change"] = (t["wa"] + t["wb"]) / (2 * t["w"])
            row["spread"] = value
            row["typical_difference"] = math.sqrt(value) if value > 0 else None
            drawn = sorted(x for x in reps[speed] if not math.isnan(x))
            if len(drawn) >= 2:
                mean = sum(drawn) / len(drawn)
                row["se"] = math.sqrt(sum((x - mean) ** 2 for x in drawn) / (len(drawn) - 1))
                row["ci_low"] = estimate._percentile(drawn, 0.025)
                row["ci_high"] = estimate._percentile(drawn, 0.975)
        out.append(row)
    return out


def run(
    spark: SparkSession,
    m: str,
    data: str,
    holdout: bool = False,
    overwrite: bool = False,
    replicates: int = estimate.REPLICATES,
    log=print,
) -> dict:
    """Writes and returns player_spread.json's content; raises CheckFailed on a failed check."""
    month.guard(m, data, holdout)
    dst = month.results_dir(data, m, None)
    out_path = fs.join(dst, month.SPREAD_JSON)
    if not overwrite and fs.exists(spark, out_path):
        raise CheckFailed(f"{out_path} already exists; pass --overwrite to replace it (D71)")
    if not fs.exists(spark, fs.join(dst, month.SUCCESS)):
        raise CheckFailed(f"{dst}/{month.SUCCESS} is missing: the month job did not finish (D53)")

    t = time.monotonic()
    speeds = spread(spark.read.parquet(fs.join(dst, "player_games")), replicates)
    spread_s = time.monotonic() - t
    out = {"month": m, "exploratory": True, "speeds": speeds}
    fs.write_text(spark, out_path, json.dumps(out, indent=2, sort_keys=True, allow_nan=False) + "\n")
    log("players: " + " ".join(f"{r['speed_class']}={r['players']}" for r in speeds))
    log(f"timings: spread_s={spread_s:.1f}")
    log(f"wrote {out_path}")
    return out


def parse_args(argv: list[str]) -> argparse.Namespace:
    p = argparse.ArgumentParser(description=__doc__.splitlines()[0], allow_abbrev=False)
    p.add_argument("--month", required=True, help="YYYY-MM")
    p.add_argument("--data", required=True, help="directory or s3a://bucket holding results/")
    p.add_argument("--overwrite", action="store_true", help="replace an existing player_spread.json")
    p.add_argument("--holdout", action="store_true", help="allow the holdout month")
    return p.parse_args(argv)


def main(argv: list[str] | None = None, spark: SparkSession | None = None) -> int:
    args = parse_args(sys.argv[1:] if argv is None else argv)
    start = time.monotonic()
    own = spark is None
    if own:
        spark = sessions.session(driver_memory=None, master=None)
        spark.sparkContext.setLogLevel("WARN")
    try:
        run(spark, args.month, args.data, args.holdout, args.overwrite)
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
