"""The spread between players (zugzwang.spread): by hand, on seasons with a known truth, and as a job.

The suite runs two small seasons. The full report (no real data; every number is an assumption at work):

    docker run --rm -e ZZ_SIM_REPORT=1 -v "$PWD":/repo:ro -w /repo/spark zugzwang-spark \
        python -m pytest -q -s tests/test_spread.py -k report
"""

import json
import math
import os
import random

import pytest
from pyspark.sql import functions as F
from pyspark.sql import types as T

from tests.no_tilt_sim import SEED, World, parsed_rows
from tests.test_month import MONTH, results, write_month
from zugzwang import estimate, month, spread
from zugzwang.sessions import build

GAMES = T.StructType(
    [
        T.StructField("player_key", T.StringType()),
        T.StructField("speed_class", T.StringType()),
        T.StructField("session_id", T.StringType()),
        T.StructField("expected_score", T.DoubleType()),
        T.StructField("residual", T.DoubleType()),
        T.StructField("in_baseline", T.BooleanType()),
        T.StructField("h1_treated", T.BooleanType()),
    ]
)
# Sessions by half: pmod(xxhash64(id), 2) is 0 for the first list and 1 for the second.
SESSIONS = {"a": ["s1", "s3"], "b": ["s0", "s2"]}
SPREAD_KEYS = ["mean_change", "spread", "ci_low", "ci_high", "se", "typical_difference"]

REPLICATES = 200
SIM_SESSIONS = 60
SUITE_PLAYERS = 3_000
REPORT_PLAYERS = 30_000
TILTERS = World("one in five drops 0.15", drop=0.15, tilter_share=0.2, mean_sessions=SIM_SESSIONS)
NO_TILT = World("no tilt", mean_sessions=SIM_SESSIONS)
WORLDS = {
    "none": NO_TILT,
    "form": World("no tilt, form sd 50", form_sd=50.0, mean_sessions=SIM_SESSIONS),
    "fixed": World("no tilt, ratings never move", rating_step=0.0, mean_sessions=SIM_SESSIONS),
    "all": World("everyone drops 0.02", drop=0.02, mean_sessions=SIM_SESSIONS),
    "few": World("one in twenty drops 0.10", drop=0.10, tilter_share=0.05, mean_sessions=SIM_SESSIONS),
    "fifth": TILTERS,
}


def group(player, half, n, mean, *, treated, e=0.5, speed="blitz"):
    """n games whose residuals differ but average to mean, spread over the half's two sessions."""
    offsets = [0.05, -0.05] * (n // 2) + [0.0] * (n % 2)
    return [
        (player, speed, SESSIONS[half][i // 2 % 2], e, mean + d, not treated, treated)
        for i, d in enumerate(offsets)
    ]


def player(key, d_a, d_b, counts=(10, 10, 10, 10), **kw):
    """counts: treated and baseline games in half a, then in half b."""
    rows = []
    for half, d, (n_treated, n_baseline) in (("a", d_a, counts[:2]), ("b", d_b, counts[2:])):
        rows += group(key, half, n_treated, 0.1 + d, treated=True, **kw)
        rows += group(key, half, n_baseline, 0.1, treated=False, **kw)
    return rows


def frame(spark, rows):
    return spark.createDataFrame(rows, GAMES)


def by_speed(out):
    return {r["speed_class"]: r for r in out}


def test_by_hand(spark):
    rows = player("p10", -0.4, -0.2)  # V per group 0.25/10, four groups: weight 10
    rows += player("p20", 0.2, 0.4, (20, 20, 20, 20))  # weight 20
    rows += player("uneven", 0.0, -0.1, (5, 10, 20, 20))  # 0.05 + 0.025 + 0.0125 + 0.0125: weight 10
    rows += player("strong", -0.2, 0.04, (16, 16, 16, 16), e=0.8)  # 0.16/16 four times: weight 25
    games = frame(spark, rows)
    got = {r["player_key"]: r for r in spread.halves(games).collect()}
    want = {
        "p10": (-0.4, -0.2, 10),
        "p20": (0.2, 0.4, 20),
        "uneven": (0.0, -0.1, 10),
        "strong": (-0.2, 0.04, 25),
    }
    assert {k: (r["d_a"], r["d_b"], r["weight"]) for k, r in got.items()} == {
        k: pytest.approx(v) for k, v in want.items()
    }
    counts = ("treated_a", "baseline_a", "treated_b", "baseline_b")
    assert [got["uneven"][c] for c in counts] == [5, 10, 20, 20]

    out = by_speed(spread.spread(games, REPLICATES))
    # sums: w = 65, w*D_a = -5, w*D_b = 6, w*D_a*D_b = 0.8 + 1.6 + 0 - 0.2 = 2.2
    blitz = out["blitz"]
    assert blitz["players"] == 4
    assert blitz["mean_change"] == pytest.approx(1 / 130)
    assert blitz["spread"] == pytest.approx(2.2 / 65 + 30 / 65**2)
    assert blitz["typical_difference"] == pytest.approx(math.sqrt(2.2 / 65 + 30 / 65**2))
    assert out["bullet"] == {"speed_class": "bullet", "players": 0, **dict.fromkeys(SPREAD_KEYS)}


def test_a_negative_spread_is_reported_and_has_no_square_root(spark):
    rows = player("x", 0.2, -0.2) + player("y", -0.2, 0.2)
    blitz = by_speed(spread.spread(frame(spark, rows), REPLICATES))["blitz"]
    assert blitz["spread"] == pytest.approx(-0.04)
    assert blitz["typical_difference"] is None


def test_interval_matches_the_bootstrap_worked_out_in_python(spark):
    rng = random.Random(3)
    truth = {f"p{i}": (rng.gauss(0, 0.2), rng.gauss(0, 0.2)) for i in range(12)}
    games = frame(spark, [r for k, (a, b) in truth.items() for r in player(k, a, b)])
    draws = (
        spark.createDataFrame([(k,) for k in truth], "player_key string")
        .crossJoin(spark.range(REPLICATES))
        .select("player_key", "id", estimate.poisson_weight(F.col("player_key"), F.col("id")).alias("k"))
        .collect()
    )
    k = {(r["player_key"], r["id"]): r["k"] for r in draws}
    values = []
    for rep in range(REPLICATES):  # every player has the same weight, so it cancels
        n = sum(k[p, rep] for p in truth)
        a, b, ab = (
            sum(k[p, rep] * f(*d) for p, d in truth.items()) / n
            for f in (lambda a, b: a, lambda a, b: b, lambda a, b: a * b)
        )
        values.append(ab - a * b)
    values.sort()
    mean = sum(values) / len(values)
    got = by_speed(spread.spread(games, REPLICATES))["blitz"]
    assert got["se"] == pytest.approx(math.sqrt(sum((v - mean) ** 2 for v in values) / (len(values) - 1)))
    # 200 sorted values: 2.5% is 0.975 of the way from the 5th to the 6th; 97.5% mirrors it
    assert got["ci_low"] == pytest.approx(values[4] + 0.975 * (values[5] - values[4]))
    assert got["ci_high"] == pytest.approx(values[194] + 0.025 * (values[195] - values[194]))


def test_minimums_hold_in_each_half(spark):
    rows = player("enough", 0.1, 0.1, (5, 10, 5, 10))
    for i, counts in enumerate([(4, 10, 40, 40), (5, 9, 40, 40), (40, 40, 4, 10), (40, 40, 5, 9)]):
        rows += player(f"short{i}", 0.9, 0.9, counts)
    rows += [r for r in player("one_half", 0.9, 0.9, (40, 40, 40, 40)) if r[2] in SESSIONS["a"]]
    assert [r["player_key"] for r in spread.halves(frame(spark, rows)).collect()] == ["enough"]


def test_bullet_and_blitz_never_mix_and_other_games_do_not_count(spark):
    rows = player("both", -0.4, -0.2, speed="bullet") + player("both", 0.2, 0.4, speed="blitz")
    # Enough only if the speeds were pooled.
    rows += player("split", 0.9, 0.9, (3, 6, 3, 6), speed="bullet")
    rows += player("split", 0.9, 0.9, (3, 6, 3, 6), speed="blitz")
    rows += player("rapid", 0.9, 0.9, speed="rapid")
    # Neither treated nor baseline, such as the game after a single loss.
    rows += [
        ("both", speed, s, 0.5, 0.9, False, False) for speed in ("bullet", "blitz") for s in ("s0", "s1")
    ]
    got = {
        (r["player_key"], r["speed_class"]): (r["d_a"], r["d_b"])
        for r in spread.halves(frame(spark, rows)).collect()
    }
    assert got == {
        ("both", "bullet"): pytest.approx((-0.4, -0.2)),
        ("both", "blitz"): pytest.approx((0.2, 0.4)),
    }


def measure(spark, world, players, path):
    """The blitz row of spread.spread for a synthetic season, through this repository's own sessions code."""
    rows, treated = parsed_rows(spark, world, players, str(path))
    # Only what the job reads: the simulator has no loss types, and leaving them out saves time.
    games = build(rows).select(*GAMES.names, "h2_treated").cache()
    # The simulator can drop the score only in the games the sessions code treats.
    assert games.filter("h1_treated or h2_treated").count() == treated
    out = by_speed(spread.spread(games, REPLICATES))
    games.unpersist()
    assert out["bullet"]["players"] == 0
    return out["blitz"]


def test_finds_a_known_spread_and_little_without_tilt(spark, tmp_path):
    assert TILTERS.true_spread == pytest.approx(0.0036)
    found = measure(spark, TILTERS, SUITE_PLAYERS, tmp_path / "tilters.csv")
    assert found["ci_low"] > 0
    assert 0.5 * 0.0036 < found["spread"] < 1.5 * 0.0036
    nothing = measure(spark, NO_TILT, SUITE_PLAYERS, tmp_path / "none.csv")
    assert nothing["spread"] < found["spread"] / 4


@pytest.mark.skipif(not os.environ.get("ZZ_SIM_REPORT"), reason="the full simulation, run by hand")
@pytest.mark.parametrize("name", WORLDS)
def test_report(spark, tmp_path, name):
    world = WORLDS[name]
    r = measure(spark, world, REPORT_PLAYERS, tmp_path / "games.csv")
    print(
        f"\nsimulation, not data | {world.name} | true spread {world.true_spread:.6f} | "
        f"spread {r['spread']:+.6f} | se {r['se']:.6f} | ci {r['ci_low']:+.6f} {r['ci_high']:+.6f} | "
        f"mean change {r['mean_change']:+.4f} | players {r['players']} of {REPORT_PLAYERS} | "
        f"sessions {SIM_SESSIONS} | replicates {REPLICATES} | seed {SEED}",
        flush=True,
    )


def noisy(players=12):
    rng = random.Random(11)
    rows = []
    for i in range(players):
        speed = ("bullet", "blitz")[i % 2]
        rows += player(f"p{i}", rng.gauss(0, 0.2), rng.gauss(0, 0.2), e=rng.uniform(0.3, 0.7), speed=speed)
    return rows


def write_games(spark, data, m=MONTH):
    """player_games and the month job's marker, where the month job leaves them."""
    out = results(data, m)
    frame(spark, noisy()).write.partitionBy("speed_class").parquet(str(out / "player_games"))
    (out / "_SUCCESS").touch()
    return out


def run(spark, data, m=MONTH, **kw):
    return spread.run(spark, m, str(data), replicates=20, log=lambda _: None, **kw)


def test_rerun_is_byte_identical_and_needs_overwrite(spark, tmp_path):
    out = write_games(spark, tmp_path)
    written = run(spark, tmp_path)
    path = out / "player_spread.json"
    first = path.read_bytes()
    assert json.loads(first) == written
    assert written["exploratory"] is True and written["month"] == MONTH
    assert [(r["speed_class"], r["players"]) for r in written["speeds"]] == [("bullet", 6), ("blitz", 6)]
    assert set(written["speeds"][0]) == {"speed_class", "players", *SPREAD_KEYS}  # no p-value, no verdict
    with pytest.raises(month.CheckFailed, match="--overwrite"):
        run(spark, tmp_path)
    assert path.read_bytes() == first
    path.write_text("old")
    run(spark, tmp_path, overwrite=True)
    assert path.read_bytes() == first
    # The order Spark meets the rows in does not matter either (D42).
    shuffled = frame(spark, noisy()).repartition(7, "residual")
    assert spread.spread(shuffled, 20) == written["speeds"]


def test_guards_write_nothing(spark, tmp_path):
    personal = tmp_path / "data" / "personal"
    for data, m, message in [(personal, MONTH, "D41"), (tmp_path, "2026-11", "holdout")]:
        out = write_games(spark, data, m)
        with pytest.raises(month.CheckFailed, match=message):
            run(spark, data, m)
        assert not (out / "player_spread.json").exists()
    run(spark, tmp_path, "2026-11", holdout=True)
    assert (results(tmp_path, "2026-11") / "player_spread.json").exists()


def test_main_needs_a_finished_month_and_prints_counts_only(spark, tmp_path, capsys):
    argv = ["--month", MONTH, "--data", str(tmp_path)]
    out = write_games(spark, tmp_path)
    (out / "_SUCCESS").unlink()
    assert spread.main(argv, spark) == 1
    assert "month job did not finish" in capsys.readouterr().err
    assert not (out / "player_spread.json").exists()
    (out / "_SUCCESS").touch()
    assert spread.main(argv, spark) == 0
    printed = capsys.readouterr().out
    assert "players: bullet=6 blitz=6" in printed
    speeds = json.loads((out / "player_spread.json").read_text())["speeds"]
    for row in speeds:
        for key in SPREAD_KEYS:
            assert key not in printed.replace("player_spread.json", "").replace("spread_s=", "")
            assert row[key] is None or str(row[key]) not in printed


def test_a_month_rerun_clears_the_spread(spark, tmp_path):
    path = write_games(spark, tmp_path) / "player_spread.json"
    run(spark, tmp_path)
    assert path.exists()
    write_month(spark, tmp_path)
    month.run(spark, MONTH, str(tmp_path), overwrite=True, replicates=20, log=lambda _: None)
    assert not path.exists() and (results(tmp_path) / "_SUCCESS").exists()
    # The month job's own table has every column the job reads. Its players have one session each.
    assert [r["players"] for r in run(spark, tmp_path)["speeds"]] == [0, 0]
