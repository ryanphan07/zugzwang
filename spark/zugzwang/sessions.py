"""Per-game analysis table from the parser's player-game Parquet (D28, D29, D32).

Reads one row per player-game, estimates each game's end, splits each player's
games into sessions, and writes one row per kept input row with its expected
score, residual, requeue gap, streak, loss types and H1/H2 flags. Only counts
leave this job: summary.json and stdout never carry a residual or an estimate.

    python -m zugzwang.sessions --in <parquet dir> --out <dir>
"""

import argparse
import json
import os
import time

from pyspark.sql import Column, DataFrame, SparkSession, Window
from pyspark.sql import functions as F

from zugzwang import fs
from zugzwang.traps import played_by_opponent

# The columns the job reads; Parquet skips the rest.
INPUT_COLUMNS = [
    "game_id",
    "color",
    "player_key",
    "utc_start",
    "base_seconds",
    "increment_seconds",
    "rating",
    "opponent_rating",
    "score",
    "termination",
    "plies",
    "clock_start_s",
    "clock_end_s",
    "lost_on_time",
    "mated",
    "moves_san",
]

# speed_class from Lichess's estimate base + 40 x increment (D24).
SPEED_LIMITS = [(30, "ultrabullet"), (180, "bullet"), (480, "blitz"), (1500, "rapid")]
FAST = ["bullet", "blitz"]  # the speeds H1, H2 and the loss-type family evaluate

# Losses with these terminations are excluded from all analysis (D28).
EXCLUDED_LOSS_TERMINATIONS = {
    "Rules infraction": "rules_infraction_loss",
    "Unterminated": "unterminated_loss",
}

SESSION_GAP_S = 30 * 60  # a gap of at least this starts a new session (D29)
OVERLAP_S = -60  # a requeue gap below this means overlapping games
H2_GAP_S = 10  # H2: requeue within this many seconds of a loss (D30)
H1_STREAK = 2  # H1: at least this many losses in a row
TIME_TROUBLE_FRACTION = 0.10
CHEEKY_PLIES = 40  # lost within 20 full moves
CHEEKY_MATE_PLIES = 30  # mated within 15 full moves

OUTPUT_COLUMNS = [
    "game_id",
    "color",
    "player_key",
    "utc_start",
    "speed_class",
    "rating",
    "opponent_rating",
    "score",
    "expected_score",
    "residual",
    "est_end",
    "requeue_gap_s",
    "session_id",
    "game_index",
    "prior_loss_streak",
    "prev_score",
    "prev_loss_types",
    "loss_types",
    "in_baseline",
    "h1_treated",
    "h2_treated",
    "overlap_excluded",
]


def speed_class(base: Column, inc: Column) -> Column:
    est = base + 40 * inc
    out = F.lit("classical")
    for limit, name in reversed(SPEED_LIMITS):
        out = F.when(est < limit, name).otherwise(out)
    return out


def own_moves(color: Column, plies: Column) -> Column:
    """Full moves the player made: white makes ceil(plies/2), black floor(plies/2)."""
    return F.when(color == "white", F.floor((plies + 1) / 2)).otherwise(F.floor(plies / 2)).cast("int")


def time_used_s() -> Column:
    """Clock the player used: start - end + increment x moves, the end taken as 0 if they lost on time.

    A player who never moved used nothing, or their whole base time if they lost on time.
    """
    end = F.when(F.col("lost_on_time"), F.lit(0)).otherwise(F.col("clock_end_s"))
    moved = (
        F.col("clock_start_s") - end + F.col("increment_seconds") * own_moves(F.col("color"), F.col("plies"))
    )
    never = F.when(F.col("lost_on_time"), F.col("base_seconds")).otherwise(F.lit(0))
    return F.when(F.col("clock_start_s").isNull(), never).otherwise(moved).cast("double")


def loss_types() -> Column:
    """The engine-free loss types of this row's game (D28); null if the row is not a loss."""
    ratio = F.when(F.col("clock_start_s") > 0, F.col("clock_end_s") / F.col("clock_start_s"))
    time_trouble = F.col("lost_on_time") | F.coalesce(ratio < TIME_TROUBLE_FRACTION, F.lit(False))
    cheeky = (F.col("termination") != "Abandoned") & (
        (F.col("plies") <= CHEEKY_PLIES)
        | (F.col("mated") & (F.col("plies") <= CHEEKY_MATE_PLIES))
        | played_by_opponent(F.col("moves_san"), F.col("color"))
    )
    types = F.array(F.when(time_trouble, F.lit("time_trouble")), F.when(cheeky, F.lit("cheeky")))
    return F.when(F.col("score") == 0, F.filter(types, lambda t: t.isNotNull()))


def excluded_reason() -> Column:
    out = F.lit(None).cast("string")
    for termination, reason in EXCLUDED_LOSS_TERMINATIONS.items():
        out = F.when((F.col("score") == 0) & (F.col("termination") == termination), reason).otherwise(out)
    return out


def build(df: DataFrame, session_gap_s: float = SESSION_GAP_S) -> DataFrame:
    """The analysis table, before writing. Excluded rows are removed; see excluded_counts."""
    df = df.withColumn("start_s", F.unix_micros(F.col("utc_start").cast("timestamp")) / 1e6)
    # Estimated game end needs both rows of the game, so it comes before any exclusion.
    by_game = Window.partitionBy("game_id")
    df = df.withColumn("est_end_s", F.col("start_s") + F.sum(time_used_s()).over(by_game))
    df = df.filter(excluded_reason().isNull())

    df = (
        df.withColumn("speed_class", speed_class(F.col("base_seconds"), F.col("increment_seconds")))
        .withColumn(
            "expected_score",
            1 / (1 + F.pow(F.lit(10.0), (F.col("opponent_rating") - F.col("rating")) / 400.0)),
        )
        .withColumn("residual", F.col("score") - F.col("expected_score"))
        .withColumn("loss_types", loss_types())
    )

    by_player = Window.partitionBy("player_key").orderBy("start_s", "game_id")
    gap = F.col("start_s") - F.lag("est_end_s").over(by_player)
    df = df.withColumn("requeue_gap_s", gap)
    new_session = F.col("requeue_gap_s").isNull() | (F.col("requeue_gap_s") >= session_gap_s)
    df = df.withColumn(
        "session_seq",
        F.sum(new_session.cast("int")).over(
            by_player.rowsBetween(Window.unboundedPreceding, Window.currentRow)
        ),
    )

    by_session = Window.partitionBy("player_key", "session_seq").orderBy("start_s", "game_id")
    before = by_session.rowsBetween(Window.unboundedPreceding, -1)
    df = (
        df.withColumn("game_index", F.row_number().over(by_session))
        .withColumn("session_id", F.concat_ws(":", "player_key", F.first("game_id").over(by_session)))
        .withColumn("prev_score", F.lag("score").over(by_session))
        .withColumn(
            "prev_loss_types",
            F.coalesce(F.lag("loss_types").over(by_session), F.array().cast("array<string>")),
        )
    )
    # A streak is the losses since the last win or draw in the session, any speed.
    last_non_loss = F.max(F.when(F.col("score") > 0, F.col("game_index"))).over(before)
    df = df.withColumn(
        "prior_loss_streak", (F.col("game_index") - 1 - F.coalesce(last_non_loss, F.lit(0))).cast("int")
    )

    fast = F.col("speed_class").isin(FAST)
    overlap = F.coalesce(F.col("requeue_gap_s") < OVERLAP_S, F.lit(False))
    after_loss = F.coalesce(F.col("prev_score") == 0, F.lit(False))
    df = (
        df.withColumn("overlap_excluded", overlap)
        .withColumn(
            "in_baseline",
            (F.col("speed_class") != "ultrabullet")
            & ((F.col("game_index") == 1) | F.coalesce(F.col("prev_score") > 0, F.lit(False))),
        )
        .withColumn("h1_treated", fast & (F.col("prior_loss_streak") >= H1_STREAK))
        .withColumn(
            "h2_treated",
            fast & after_loss & ~overlap & F.coalesce(F.col("requeue_gap_s") < H2_GAP_S, F.lit(False)),
        )
        .withColumn("est_end", F.timestamp_micros((F.col("est_end_s") * 1e6).cast("long")))
        .withColumn("utc_start", F.col("utc_start").cast("timestamp"))
    )
    return df.select(OUTPUT_COLUMNS)


def excluded_counts(df: DataFrame) -> dict[str, int]:
    rows = df.select(excluded_reason().alias("reason")).groupBy("reason").count().collect()
    found = {r["reason"]: r["count"] for r in rows if r["reason"] is not None}
    return {reason: found.get(reason, 0) for reason in EXCLUDED_LOSS_TERMINATIONS.values()}


def summarize(out: DataFrame, rows_read: int, excluded: dict[str, int], session_gap_s: float) -> dict:
    """Counts only (D32): no residual, mean or estimate."""
    row = out.agg(
        F.count("*").alias("rows_written"),
        F.countDistinct("player_key").alias("players"),
        F.countDistinct("session_id").alias("sessions"),
        F.sum(F.col("h1_treated").cast("long")).alias("h1_treated"),
        F.sum(F.col("h2_treated").cast("long")).alias("h2_treated"),
        F.sum(F.col("overlap_excluded").cast("long")).alias("overlap_excluded"),
    ).first()
    speeds = {r["speed_class"]: r["count"] for r in out.groupBy("speed_class").count().collect()}
    return {
        "rows_read": rows_read,
        "rows_written": row["rows_written"],
        "rows_excluded": excluded,
        "players": row["players"],
        "sessions": row["sessions"],
        "games_by_speed_class": {s: speeds.get(s, 0) for s in [n for _, n in SPEED_LIMITS] + ["classical"]},
        "h1_treated": row["h1_treated"] or 0,
        "h2_treated": row["h2_treated"] or 0,
        "overlap_excluded": row["overlap_excluded"] or 0,
        "session_gap_s": session_gap_s,
    }


def write_table(df: DataFrame, out_path: str, session_gap_s: float = SESSION_GAP_S) -> dict:
    """Writes OUT/player_games (partitioned by speed_class) from the parser's rows; returns the summary."""
    df = df.select(INPUT_COLUMNS)
    rows_read = df.count()
    excluded = excluded_counts(df)
    games_path = fs.join(out_path, "player_games")
    build(df, session_gap_s).write.mode("overwrite").partitionBy("speed_class").parquet(games_path)
    return summarize(df.sparkSession.read.parquet(games_path), rows_read, excluded, session_gap_s)


def run(spark: SparkSession, in_path: str, out_path: str, session_gap_s: float = SESSION_GAP_S) -> dict:
    """Writes OUT/player_games (partitioned by speed_class) and OUT/summary.json; returns the summary."""
    summary = write_table(spark.read.parquet(in_path), out_path, session_gap_s)
    text = json.dumps(summary, indent=2, sort_keys=True) + "\n"
    fs.write_text(spark, fs.join(out_path, "summary.json"), text)
    return summary


def session(
    driver_memory: str | None = "4g", master: str | None = "local[*]", conf: dict[str, str] | None = None
) -> SparkSession:
    """master=None keeps the cluster's own (AWS Glue); the UTC and TIMESTAMP_MICROS settings hold on both.
    conf adds settings before the session starts (zugzwang.task's Fargate settings, D68)."""
    builder = SparkSession.builder.appName("zugzwang-sessions")
    for key, value in (conf or {}).items():
        builder = builder.config(key, value)
    if master is not None:
        builder = (
            builder.master(master)
            .config("spark.ui.enabled", "false")
            .config("spark.ui.showConsoleProgress", "false")
        )
    if driver_memory is not None:
        builder = builder.config("spark.driver.memory", driver_memory)
    return (
        builder.config("spark.sql.session.timeZone", "UTC")
        .config("spark.sql.parquet.outputTimestampType", "TIMESTAMP_MICROS")
        .getOrCreate()
    )


def main() -> None:
    p = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    p.add_argument("--in", dest="in_path", required=True, help="directory of the parser's Parquet files")
    p.add_argument("--out", required=True, help="output directory")
    p.add_argument(
        "--session-gap-min",
        type=float,
        default=SESSION_GAP_S / 60,
        help="minutes of gap that start a new session (sensitivity runs: 15, 60)",
    )
    p.add_argument("--driver-memory", default=os.environ.get("ZZ_SPARK_DRIVER_MEMORY") or "4g")
    args = p.parse_args()

    start = time.monotonic()
    spark = session(args.driver_memory)
    spark.sparkContext.setLogLevel("WARN")
    summary = run(spark, args.in_path, args.out, args.session_gap_min * 60)
    spark.stop()
    print(json.dumps(summary, indent=2, sort_keys=True))
    print(f"wall_time_s={time.monotonic() - start:.1f}")


if __name__ == "__main__":
    main()
