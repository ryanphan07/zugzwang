"""The estimators on synthetic populations with known effects."""

import random

import pytest
from pyspark.sql import functions as F
from pyspark.sql import types as T

from zugzwang import estimate as est

SCHEMA = T.StructType(
    [
        T.StructField("player_key", T.StringType()),
        T.StructField("speed_class", T.StringType()),
        T.StructField("rating", T.IntegerType()),
        T.StructField("residual", T.DoubleType()),
        T.StructField("in_baseline", T.BooleanType()),
        T.StructField("h1_treated", T.BooleanType()),
        T.StructField("h2_treated", T.BooleanType()),
        T.StructField("prev_score", T.DoubleType()),
        T.StructField("prev_loss_types", T.ArrayType(T.StringType())),
    ]
)
PLANTED = -0.03


def population(spark, seed, players=400, h1=0.0, h2=0.0, time_trouble=0.0):
    """Each player: 20 baseline games, 10 H1 games, 10 H2 games, and 8 games after each kind of loss.

    Residual = the player's own level + the planted shift + noise (sd 0.3). One extra player has
    only 9 baseline games and absurd treated games; the baseline minimum must drop them.
    """
    rng = random.Random(seed)
    rows = []

    def add(key, speed, level, n, shift, *, base=False, t1=False, t2=False, prev=None, types=()):
        for _ in range(n):
            rows.append(
                (
                    key,
                    speed,
                    1200 + 400 * (hash(key) % 3),
                    level + shift + rng.gauss(0, 0.3),
                    base,
                    t1,
                    t2,
                    prev,
                    list(types),
                )
            )

    for p in range(players):
        key, speed, level = f"p{p:04d}", rng.choice(["bullet", "blitz"]), rng.uniform(-0.05, 0.05)
        add(key, speed, level, 20, 0.0, base=True)
        add(key, speed, level, 10, h1, t1=True)
        add(key, speed, level, 10, h2, t2=True)
        add(key, speed, level, 8, time_trouble, prev=0.0, types=["time_trouble"])
        add(key, speed, level, 8, 0.0, prev=0.0, types=["cheeky"])
        add(key, speed, level, 8, 0.0, prev=0.0)
    add("thin", "bullet", 0.0, 9, 0.0, base=True)
    add("thin", "bullet", 0.0, 50, -5.0, t1=True, t2=True, prev=0.0, types=["time_trouble"])
    return spark.createDataFrame(rows, SCHEMA)


def by_name(results):
    return {r.name: r for rs in results.values() for r in rs}


def test_deviations_subtracts_player_baseline(spark):
    def game(player, residual, in_baseline):
        return (player, "blitz", 1500, residual, in_baseline, False, False, None, [])

    rows = []
    for player, level in (("above", 0.10), ("below", -0.10)):
        rows += [game(player, level, True)] * est.MIN_BASELINE_GAMES
        rows.append(game(player, 0.25, False))
    dev = est.deviations(spark.createDataFrame(rows, SCHEMA)).filter(~F.col("in_baseline"))
    got = {r["player_key"]: r["dev"] for r in dev.collect()}
    assert got == pytest.approx({"above": 0.15, "below": 0.35})


def test_planted_effect_is_recovered(spark):
    res = by_name(est.estimate(population(spark, 1, h1=PLANTED, time_trouble=PLANTED)))
    h1, h2 = res["h1"], res["h2"]
    assert h1.ci_low <= PLANTED <= h1.ci_high
    assert h1.reject and h1.meaningful and h1.estimate < 0
    assert h1.games == 4000 and h1.players == 400  # the thin player is out
    assert not h2.reject
    tt, cheeky = res["time_trouble_vs_plain"], res["cheeky_vs_plain"]
    assert tt.ci_low <= PLANTED <= tt.ci_high and tt.reject and tt.meaningful
    assert not cheeky.reject
    assert {"pp:h1", "h1|speed=bullet", "h1|speed=blitz"} <= res.keys()
    assert res["pp:h1"].ci_low <= PLANTED <= res["pp:h1"].ci_high


def test_no_effect_does_not_reject(spark):
    res = est.estimate(population(spark, 2))
    assert [r.name for r in res["primary"]] == ["h1", "h2"]
    assert not any(r.reject for r in res["primary"] + res["loss_types"])


def test_bootstrap_reruns_are_identical(spark):
    df = population(spark, 3, players=60)
    assert est.estimate(df, replicates=100) == est.estimate(df, replicates=100)


def test_estimate_does_not_depend_on_partitioning(spark):
    # Sums are exact, so the order rows reach each aggregate cannot change a result bit.
    df = population(spark, 3, players=60)
    one = est.estimate(df.coalesce(1), replicates=50)
    assert one == est.estimate(df.repartition(7, "player_key"), replicates=50)
    assert one == est.estimate(df.orderBy(F.desc("residual")).repartition(3), replicates=50)


def test_poisson_weights_have_mean_and_variance_one(spark):
    w = spark.range(20000).select(est.poisson_weight(F.lit("player"), F.col("id")).alias("w"))
    row = w.agg(F.avg("w").alias("m"), F.var_samp("w").alias("v")).first()
    assert row["m"] == pytest.approx(1, abs=0.03) and row["v"] == pytest.approx(1, abs=0.05)


@pytest.mark.parametrize(
    "pvalues, want",
    [
        ([0.01, 0.04, 0.03], [0.03, 0.06, 0.06]),
        ([0.02, 0.01], [0.02, 0.02]),
        ([0.6, 0.001], [0.6, 0.002]),
        ([0.4, 0.3, 0.2, 0.1], [0.6, 0.6, 0.6, 0.4]),
    ],
)
def test_holm(pvalues, want):
    assert est.holm(pvalues) == pytest.approx(want)


def test_confirmed_needs_both_months_same_direction():
    def r(e, meaningful):
        return est.Result("h1", e, 0, 0, 0, 0, 0, 0, meaningful=meaningful)

    assert est.confirmed(r(-0.02, True), r(-0.015, True))
    assert not est.confirmed(r(-0.02, True), r(0.02, True))
    assert not est.confirmed(r(-0.02, True), r(-0.02, False))
