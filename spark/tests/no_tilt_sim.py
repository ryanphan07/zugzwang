"""Seasons of synthetic players whose true strength is known, for test_no_tilt_bias.py.

No real data. Every constant below is an assumption, not a measurement. Each player has the
same fixed strength, meets opponents near their current rating, and moves by an Elo-like
update after each game. A game's rows go through sessions.build and estimate.estimate
unchanged, so what comes out is what the method reports when the truth is known.
"""

import csv
import random
from dataclasses import dataclass

from pyspark.sql import DataFrame, SparkSession
from pyspark.sql import functions as F

from zugzwang.sessions import H1_STREAK

SEED = 20261222
STRENGTH = 1500.0  # only rating differences matter
RATING_STEP = 11.6  # Elo K: a loss to an equal opponent costs half of it, 5.8 points
OPPONENT_SD = 40.0  # opponents' ratings around the player's own; an opponent's rating is exact
MEAN_SESSIONS = 24
KEEP_PLAYING = 0.73  # chance of another game in the session, whatever the last result
QUICK_REQUEUE = 0.3  # chance that the next game starts in 5 s rather than 60 s, whatever the last result
WARMUP_SESSIONS = 50  # played before the season and not recorded, so ratings start settled
GAME_S, QUICK_GAP_S, GAP_S, BREAK_S = 120, 5, 60, 7200
START_S = 1_790_812_800  # 2026-10-01 00:00 UTC


@dataclass(frozen=True)
class World:
    name: str
    drop: float = 0.0  # true loss of expected score in every game H1 or H2 treats
    form_sd: float = 0.0  # rating points; one draw per session, unrelated to results
    rating_step: float = RATING_STEP
    mean_sessions: int = MEAN_SESSIONS
    tilter_share: float = 1.0  # share of players the drop applies to

    @property
    def true_spread(self) -> float:
        """Variance across players of the drop: it is `drop` for tilter_share of them and 0 for the rest."""
        return self.drop**2 * self.tilter_share * (1 - self.tilter_share)


def expected(diff: float) -> float:
    return 1 / (1 + 10 ** (-diff / 400))


def season(world: World, player: int, seed: int):
    """Yields (start_s, rating, opponent_rating, score, treated) for one player's recorded games.

    treated marks the games H1 or H2 treats, whether or not this player is one the drop applies to.

    Every world uses the same random draws in the same order, so worlds differ only in their rules.
    """
    rng = random.Random(f"{seed}:{player}")
    # Its own generator, so the draws below are the same whatever the share is.
    tilts = random.Random(f"tilter:{seed}:{player}").random() < world.tilter_share
    rating, now = STRENGTH, START_S
    sessions = 1 + int(rng.expovariate(1 / (world.mean_sessions - 1)))
    for s in range(-WARMUP_SESSIONS, sessions):
        form = rng.gauss(0, 1) * world.form_sd
        streak, quick, playing = 0, False, True
        while playing:
            shown = round(rating)
            opponent = round(rating + rng.gauss(0, OPPONENT_SD))
            treated = streak >= H1_STREAK or (streak >= 1 and quick)
            p = expected(STRENGTH + form - opponent) - (world.drop if treated and tilts else 0)
            score = 1.0 if rng.random() < p else 0.0
            if s >= 0:
                yield now, shown, opponent, score, treated
            rating += world.rating_step * (score - expected(shown - opponent))
            streak = 0 if score else streak + 1
            quick = rng.random() < QUICK_REQUEUE
            playing = rng.random() < KEEP_PLAYING
            now += GAME_S + (QUICK_GAP_S if quick else GAP_S)
        now += BREAK_S


def parsed_rows(spark: SparkSession, world: World, players: int, path: str, seed: int = SEED):
    """The world as the parser's rows (sessions.INPUT_COLUMNS), and how many games H1 or H2 treats.

    One row per game, the player's own: the opponent is only a rating, and the player's clock
    carries the whole game's length. All games are 3+0 blitz, with no draws.
    """
    treated_games = 0
    with open(path, "w", newline="") as f:
        out = csv.writer(f)
        for p in range(players):
            for n, (start, rating, opponent, score, treated) in enumerate(season(world, p, seed)):
                out.writerow([f"{p}-{n:05d}", f"p{p}", start, rating, opponent, score])
                treated_games += treated
    schema = "game_id string, player_key string, start_s long, rating int, opponent_rating int, score double"
    rows: DataFrame = spark.read.schema(schema).csv(path)
    rows = rows.select(
        "game_id",
        F.lit("white").alias("color"),
        "player_key",
        F.timestamp_seconds("start_s").alias("utc_start"),
        F.lit(180).alias("base_seconds"),
        F.lit(0).alias("increment_seconds"),
        "rating",
        "opponent_rating",
        "score",
        F.lit("Normal").alias("termination"),
        F.lit(60).alias("plies"),
        F.lit(180.0).alias("clock_start_s"),
        F.lit(180.0 - GAME_S).alias("clock_end_s"),
        F.lit(False).alias("lost_on_time"),
        F.lit(False).alias("mated"),
        F.lit("d4 d5").alias("moves_san"),
    )
    return rows, treated_games
