"""The pre-registered loss-type family on the engine sample (D54, D67, D73-D75).

    python -m zugzwang.family --month YYYY-MM --data <dir or s3a://bucket> [--overwrite] [--holdout]

Joins the engine sample's labels (engine/month=M/labels/, D60, D64) to the month
job's player_games (results/month=M/) and compares the games that follow a
sampled blunder, time-trouble, cheeky or humiliation loss with those that follow
a plain sampled loss:

    label -> the loser's row -> merged types -> the next game of the same session
          -> bullet or blitz, with a baseline -> estimate.family (Holm over 4)

Every coverage check (D74) runs before anything is estimated; a failed one exits
1 and writes nothing. Output is results/month=M/loss_type_family.json, then
_FAMILY_SUCCESS last. player_games is only read and estimates.json is not
touched. stdout carries counts, durations and paths, never an estimate.
"""

import argparse
import json
import sys
import time

from pyspark.sql import DataFrame, SparkSession
from pyspark.sql import functions as F

from zugzwang import estimate, fs, month, sessions
from zugzwang.month import CheckFailed

ENGINE_STATS = "_engine_stats.json"
KEY = ["game_id", "color"]


def _require(spark: SparkSession, path: str, why: str) -> None:
    if not fs.exists(spark, path):
        raise CheckFailed(f"{path} is missing: {why}")


def read_labels(spark: SparkSession, engine: str) -> tuple[DataFrame, dict]:
    """The sample's labels and stats, after checking that they agree with each other (D74)."""
    labels_dir, stats_path = fs.join(engine, "labels"), fs.join(engine, "sample", ENGINE_STATS)
    _require(spark, fs.join(labels_dir, month.SUCCESS), "the engine sample did not finish (D64)")
    _require(spark, stats_path, "the engine sample wrote no stats (D64)")
    stats = json.loads(fs.read_text(spark, stats_path))
    skipped = sum((stats["skipped"] or {}).values())
    if stats["selected"] != stats["labelled"] + skipped:
        raise CheckFailed(
            f"engine stats: selected {stats['selected']} != labelled {stats['labelled']} + skipped {skipped}"
        )
    parts = fs.list_parts(spark, labels_dir)
    if not parts:
        raise CheckFailed(f"{labels_dir} holds no part files")
    labels = spark.read.parquet(*parts).select(*KEY, "blunder", "humiliation").cache()
    rows = labels.count()
    if rows != stats["labelled"]:
        raise CheckFailed(f"the labels hold {rows} rows but the engine stats say {stats['labelled']}")
    distinct = labels.select(KEY).distinct().count()
    if distinct != rows:
        raise CheckFailed(f"the labels repeat a (game_id, color): {rows} rows, {distinct} keys")
    return labels, stats


def sampled_losses(games: DataFrame, labels: DataFrame, expected: int) -> DataFrame:
    """One row per label: the loser's session position and the loss's merged types (D74).

    Time trouble and cheeky come from the row's own loss_types, blunder and humiliation
    from the engine. No type at all is a plain loss (D67).
    """
    engine = F.array(
        F.when(F.col("blunder"), F.lit("blunder")), F.when(F.col("humiliation"), F.lit("humiliation"))
    )
    losses = (
        games.join(F.broadcast(labels), KEY)
        .select(
            *KEY,
            "session_id",
            "game_index",
            "score",
            F.array_union("loss_types", F.filter(engine, lambda t: t.isNotNull())).alias("types"),
        )
        .cache()
    )
    matched = losses.agg(
        F.count("*").alias("rows"),
        F.countDistinct(*KEY).alias("keys"),
        F.count_if(F.col("score") == 0).alias("lost"),
    ).first()
    if not matched["rows"] == matched["keys"] == expected:
        raise CheckFailed(
            f"{expected} labels match {matched['rows']} player_games rows on {matched['keys']} keys; "
            "each must match exactly one"
        )
    if matched["lost"] != expected:
        raise CheckFailed(f"{expected - matched['lost']} labels sit on a row whose score is not 0")
    return losses


def next_games(games: DataFrame, losses: DataFrame) -> DataFrame:
    """The game right after each sampled loss in the same session, with the loss's types."""
    after = losses.select("session_id", (F.col("game_index") + 1).alias("game_index"), "types")
    found = (
        games.join(F.broadcast(after), ["session_id", "game_index"])
        .select(*KEY, "player_key", "speed_class", "prev_score", "types")
        .cache()
    )
    wrong = found.filter(~F.coalesce(F.col("prev_score") == 0, F.lit(False))).count()
    if wrong:
        raise CheckFailed(f"{wrong} games after a sampled loss have a prev_score that is not 0")
    return found


def run(
    spark: SparkSession,
    m: str,
    data: str,
    holdout: bool = False,
    overwrite: bool = False,
    replicates: int = estimate.REPLICATES,
    log=print,
) -> dict:
    """Runs the family and returns loss_type_family.json's content; raises CheckFailed on a failed check."""
    month.guard(m, data, holdout)
    dst = month.results_dir(data, m, None)
    out_path, marker = fs.join(dst, month.FAMILY_JSON), fs.join(dst, month.FAMILY_SUCCESS)
    if not overwrite and (fs.exists(spark, out_path) or fs.exists(spark, marker)):
        raise CheckFailed(f"{dst} already holds a family result; pass --overwrite to replace it (D71, D73)")
    _require(spark, fs.join(dst, month.SUCCESS), "the month job did not finish (D53)")

    t = time.monotonic()
    labels, stats = read_labels(spark, fs.join(data, "engine", f"month={m}"))
    games = spark.read.parquet(fs.join(dst, "player_games"))
    losses = sampled_losses(games, labels, stats["labelled"])
    found = next_games(games, losses)
    fast = found.filter(F.col("speed_class").isin(sessions.FAST))
    join_s = time.monotonic() - t

    t = time.monotonic()
    # A baseline uses only its own player's games, so every other player can be left out.
    players = F.broadcast(fast.select("player_key").distinct())
    theirs = (
        games.select(*KEY, "player_key", "speed_class", "residual", "in_baseline")
        .join(players, "player_key", "left_semi")
        .cache()
    )
    evaluated = (
        estimate.deviations(theirs)
        .join(F.broadcast(fast.select(*KEY, "types")), KEY)
        .select("player_key", "dev", "types")
        .cache()
    )
    per_type = losses.agg(
        *[F.count_if(F.array_contains("types", x)).alias(x) for x in estimate.LOSS_TYPES],
        F.count_if(F.size("types") == 0).alias("plain"),
    ).first()
    out = {
        "month": m,
        "sample": {
            "selected": stats["selected"],
            "labelled": stats["labelled"],
            "skipped": stats["skipped"] or {},
            "labels_parquet_sha256": stats.get("labels_parquet_sha256"),
        },
        "funnel": {
            "labels_matched": stats["labelled"],  # sampled_losses checked one row per label
            "followed_in_session": found.count(),
            "followed_bullet_or_blitz": fast.count(),
            "evaluated": evaluated.count(),
        },
        "sampled_losses": per_type.asDict(),
    }
    results = estimate.family(evaluated, replicates)
    estimate_s = time.monotonic() - t
    for df in (labels, losses, found, theirs, evaluated):
        df.unpersist()

    # The marker goes first and comes back last, so it never sits next to a half-written result.
    fs.delete(spark, marker)
    full = {**out, "loss_types": [month.result_row(r) for r in results]}
    fs.write_text(spark, out_path, json.dumps(full, indent=2, sort_keys=True, allow_nan=False) + "\n")
    fs.write_text(spark, marker, "")
    log(f"family counts: {json.dumps(out, sort_keys=True)}")
    log(f"timings: join_s={join_s:.1f} family_s={estimate_s:.1f}")
    log(f"wrote {out_path} and {month.FAMILY_SUCCESS}")
    return full


def parse_args(argv: list[str]) -> argparse.Namespace:
    p = argparse.ArgumentParser(description=__doc__.splitlines()[0], allow_abbrev=False)
    p.add_argument("--month", required=True, help="YYYY-MM")
    p.add_argument("--data", required=True, help="directory or s3a://bucket holding engine/ and results/")
    p.add_argument("--overwrite", action="store_true", help="replace an existing family result")
    p.add_argument("--holdout", action="store_true", help="allow the holdout month (Z2-S5 only)")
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
