"""The loss-type family job (D73-D75) on synthetic player_games and engine labels."""

import json
import random
from dataclasses import asdict

import pytest
from pyspark.sql import functions as F
from pyspark.sql import types as T

from tests.test_month import MONTH, results, snapshot, write_month
from zugzwang import estimate, family, month

GAMES = T.StructType(
    [
        T.StructField("game_id", T.StringType()),
        T.StructField("color", T.StringType()),
        T.StructField("player_key", T.StringType()),
        T.StructField("speed_class", T.StringType()),
        T.StructField("score", T.DoubleType()),
        T.StructField("residual", T.DoubleType()),
        T.StructField("session_id", T.StringType()),
        T.StructField("game_index", T.IntegerType()),
        T.StructField("prev_score", T.DoubleType()),
        T.StructField("loss_types", T.ArrayType(T.StringType())),
        T.StructField("in_baseline", T.BooleanType()),
    ]
)
LABELS = T.StructType(
    [
        T.StructField("game_id", T.StringType()),
        T.StructField("color", T.StringType()),
        T.StructField("blunder", T.BooleanType()),
        T.StructField("humiliation", T.BooleanType()),
        T.StructField("max_drop", T.DoubleType()),
    ]
)
SHA = "ab" * 32


class World:
    """player_games rows and labels, written where the month job and the engine sample leave them."""

    def __init__(self):
        self.games, self.labels, self.skipped, self.n = [], [], {}, 0

    def game(self, player, session, index, score, residual=0.0, *, speed="blitz", prev=None, types=(),
             base=False, gid=None):  # fmt: skip
        self.n += 1
        gid = gid or f"g{self.n}"
        self.games.append(
            (gid, "white", player, speed, score, residual, f"{player}:{session}", index, prev,
             list(types) if score == 0 else None, base)
        )  # fmt: skip
        return gid

    def baseline(self, player, n=10, residual=0.0, speed="blitz"):
        for i in range(n):
            self.game(player, f"b{speed}{i}", 1, 1.0, residual, speed=speed, base=True)

    def label(self, gid, blunder=False, humiliation=False):
        self.labels.append((gid, "white", blunder, humiliation, 12.5))

    def loss(
        self, player, session, types=(), *, speed="blitz", blunder=False, humiliation=False, sampled=True
    ):
        """A loss at index 1 of its session, labelled when it is in the sample."""
        gid = self.game(player, session, 1, 0.0, speed=speed, types=types)
        if sampled:
            self.label(gid, blunder, humiliation)
        return gid

    def pair(self, player, session, residual, types=(), *, next_speed="blitz", **kw):
        """A loss and the next game of the same session."""
        self.loss(player, session, types, **kw)
        return self.game(player, session, 2, 1.0, residual, speed=next_speed, prev=0.0)

    def write(self, spark, data, m=MONTH, **stats):
        out = results(data, m)
        df = spark.createDataFrame(self.games, GAMES)
        df.write.mode("overwrite").partitionBy("speed_class").parquet(str(out / "player_games"))
        (out / "estimates.json").write_text("{}\n")
        (out / "_SUCCESS").touch()
        write_labels(spark, data, self.labels, self.skipped, m, **stats)
        return out


def write_labels(spark, data, labels, skipped, m=MONTH, **stats):
    engine = data / "engine" / f"month={m}"
    spark.createDataFrame(labels, LABELS).coalesce(1).write.mode("overwrite").parquet(str(engine / "labels"))
    (engine / "sample").mkdir(exist_ok=True)
    n = len(labels)
    body = {
        "selected": n + sum(skipped.values()),
        "labelled": n,
        "skipped": skipped,
        "labels_parquet_sha256": SHA,
    }
    (engine / "sample" / "_engine_stats.json").write_text(json.dumps({**body, **stats}))


def run(spark, data, **kw):
    kw.setdefault("replicates", 50)
    return family.run(spark, MONTH, str(data), log=lambda _: None, **kw)


def rows(out):
    return {r["name"]: r for r in out["loss_types"]}


def small():
    """Two players with hand-checkable deviations, all four types, and one plain pair each."""
    w = World()
    w.baseline("a", residual=0.1)
    w.baseline("b", residual=0.0)
    w.pair("a", "s1", -0.3, blunder=True)  # dev -0.4
    w.pair("b", "s1", 0.2)  # plain, dev 0.2
    w.pair("b", "s2", -0.1)  # plain, dev -0.1
    w.pair("b", "s3", 0.3, types=["time_trouble"])  # dev 0.3
    w.pair("a", "s2", 0.2, types=["cheeky"], blunder=True)  # both groups, dev 0.1
    w.pair("b", "s4", -0.2, humiliation=True)  # dev -0.2
    return w


def test_point_estimates_by_hand_and_merged_types(spark, tmp_path):
    w = small()
    w.skipped = {"no_moves": 2, "illegal_moves": 1}
    w.write(spark, tmp_path)
    out = run(spark, tmp_path)
    # plain = (0.2 - 0.1) / 2 = 0.05; blunder = (-0.4 + 0.1) / 2 = -0.15
    r = rows(out)
    assert list(r) == [f"{t}_vs_plain" for t in estimate.LOSS_TYPES]
    want = {"blunder": -0.2, "time_trouble": 0.25, "cheeky": 0.05, "humiliation": -0.25}
    assert {t: r[f"{t}_vs_plain"]["estimate"] for t in want} == pytest.approx(want)
    assert r["blunder_vs_plain"]["games"] == 4 and r["cheeky_vs_plain"]["games"] == 3
    assert all(x["estimable"] for x in r.values())
    assert out["sampled_losses"] == {
        "blunder": 2, "time_trouble": 1, "cheeky": 1, "humiliation": 1, "plain": 2
    }  # fmt: skip
    assert out["sample"] == {
        "selected": 9, "labelled": 6, "skipped": w.skipped, "labels_parquet_sha256": SHA
    }  # fmt: skip
    assert out["funnel"] == {
        "labels_matched": 6, "followed_in_session": 6, "followed_bullet_or_blitz": 6, "evaluated": 6
    }  # fmt: skip


def test_only_sampled_losses_enter_a_group(spark, tmp_path):
    w = small()
    w.write(spark, tmp_path / "x")
    want = run(spark, tmp_path / "x")["loss_types"]
    # Not labelled: a typed loss and a plain one outside the sample, and one the labeler skipped.
    w.pair("a", "u1", -0.9, types=["time_trouble"], sampled=False)
    w.pair("b", "u2", -0.9, sampled=False)
    w.pair("b", "u3", -0.9, types=["cheeky"], sampled=False)
    w.skipped = {"illegal_moves": 1}
    w.write(spark, tmp_path / "y")
    got = run(spark, tmp_path / "y")
    assert got["loss_types"] == want
    assert got["funnel"]["evaluated"] == 6 and got["sample"]["skipped"] == {"illegal_moves": 1}


def test_evaluated_game_is_the_next_one_in_the_same_session(spark, tmp_path):
    w = small()
    w.loss("a", "end", blunder=True)  # ends its session
    w.game("a", "later", 1, 1.0, -0.9)  # the player's next session
    w.game("b", "end", 2, 1.0, -0.9, prev=0.0)  # index 2 of another player's session
    w.game("a", "s1", 3, 1.0, -0.9, prev=1.0)  # two games after a sampled loss
    w.write(spark, tmp_path)
    out = run(spark, tmp_path)
    assert out["funnel"] == {
        "labels_matched": 7, "followed_in_session": 6, "followed_bullet_or_blitz": 6, "evaluated": 6
    }  # fmt: skip
    assert rows(out)["blunder_vs_plain"]["estimate"] == pytest.approx(-0.2)


def test_speeds_and_the_baseline_minimum(spark, tmp_path):
    w = small()
    for speed in ("ultrabullet", "rapid"):
        w.baseline("a", speed=speed)
        w.pair("a", f"n-{speed}", -0.9, blunder=True, next_speed=speed)  # never evaluated
    w.pair("a", "ub", 0.1, speed="ultrabullet", blunder=True)  # the loss may be ultrabullet: dev 0.0
    w.baseline("thin", n=9)
    w.pair("thin", "s1", -0.9, blunder=True)
    w.pair("thin", "s2", -0.9)
    w.write(spark, tmp_path)
    out = run(spark, tmp_path)
    assert out["funnel"] == {
        "labels_matched": 11, "followed_in_session": 11, "followed_bullet_or_blitz": 9, "evaluated": 7
    }  # fmt: skip
    # blunder = (-0.4 + 0.1 + 0.0) / 3 = -0.1, plain stays 0.05
    assert rows(out)["blunder_vs_plain"]["estimate"] == pytest.approx(-0.15)


def noisy(players=15, humiliation=False):
    rng, w = random.Random(7), World()
    for p in range(players):
        key = f"p{p}"
        w.baseline(key, residual=rng.uniform(-0.05, 0.05))
        for i, kw in enumerate([{}, {"blunder": True}, {"types": ["time_trouble"]}, {"types": ["cheeky"]}]):
            w.pair(key, f"s{i}", rng.gauss(-0.1 * i, 0.3), **kw)
    if humiliation:
        w.pair("p0", "h", 0.2, humiliation=True)
    return w


def test_empty_humiliation_group_keeps_holm_over_four(spark, tmp_path):
    out = noisy().write(spark, tmp_path)
    r = list(rows(run(spark, tmp_path)).values())
    last = r[3]
    assert last["name"] == "humiliation_vs_plain" and last["estimable"] is False
    assert [last[k] for k in ("estimate", "ci_low", "ci_high", "se", "p")] == [None] * 5
    assert (last["p_holm"], last["reject"], last["meaningful"]) == (1.0, False, False)
    assert all(x["estimable"] and x["p"] is not None for x in r[:3])
    assert [x["p_holm"] for x in r] == estimate.holm([x["p"] for x in r[:3]] + [1.0])
    assert json.loads((out / "loss_type_family.json").read_text())["loss_types"] == r


def test_empty_plain_group_makes_nothing_estimable(spark, tmp_path):
    w = World()
    w.baseline("a")
    w.pair("a", "s1", 0.1, blunder=True)
    w.write(spark, tmp_path)
    r = rows(run(spark, tmp_path)).values()
    assert [(x["estimable"], x["p_holm"], x["reject"]) for x in r] == [(False, 1.0, False)] * 4


def test_replicates_without_a_group_are_dropped_and_counted(spark, tmp_path):
    noisy(humiliation=True).write(spark, tmp_path)
    r = rows(run(spark, tmp_path))
    # Only p0 has a humiliation game, so the replicates that give p0 weight 0 have none.
    weight = estimate.poisson_weight(F.lit("p0"), F.col("id"))
    zero = spark.range(50).filter(weight == 0).count()
    assert zero > 0 and r["humiliation_vs_plain"]["dropped_replicates"] == zero
    assert r["humiliation_vs_plain"]["estimable"] and r["blunder_vs_plain"]["dropped_replicates"] == 0


def test_family_matches_estimate_on_the_same_groups(spark):
    """Where both can run, the family's statistics are estimate()'s, bit for bit."""
    from tests.test_estimate import population

    games = population(spark, 5, players=40).withColumn("speed_class", F.lit("blitz"))
    want = estimate.estimate(games, replicates=50)["loss_types"]
    evaluated = (
        estimate.deviations(games).filter("prev_score = 0").withColumn("types", F.col("prev_loss_types"))
    )
    got = {r.name: asdict(r) for r in estimate.family(evaluated, replicates=50)}
    for r in want:
        for k in ("estimate", "ci_low", "ci_high", "se", "p", "games", "players"):
            assert got[r.name][k] == getattr(r, k)


def edit_stats(data, **changes):
    path = data / "engine" / f"month={MONTH}" / "sample" / "_engine_stats.json"
    path.write_text(json.dumps({**json.loads(path.read_text()), **changes}))


def drop(*parts):
    return lambda data: data.joinpath(*parts).unlink()


@pytest.mark.parametrize(
    "change, spoil, message",
    [
        (None, drop("results", f"month={MONTH}", "_SUCCESS"), "month job did not finish"),
        (None, drop("engine", f"month={MONTH}", "labels", "_SUCCESS"), "sample did not finish"),
        (None, drop("engine", f"month={MONTH}", "sample", "_engine_stats.json"), "wrote no stats"),
        (None, lambda d: edit_stats(d, labelled=7, selected=7), "engine stats say 7"),
        (None, lambda d: edit_stats(d, selected=8), "selected 8 != labelled 6"),
        (None, lambda d: edit_stats(d, selected=8, skipped={"no_moves": 1}), "skipped 1"),
        (lambda w: w.label("g21"), None, "repeat a"),
        (lambda w: w.label("nowhere"), None, "must match exactly one"),
        (lambda w: w.game("b", "dup", 1, 0.0, gid="g21"), None, "must match exactly one"),
        (lambda w: w.label("g1"), None, "score is not 0"),
        (lambda w: w.game("b", "bad", 2, 1.0, prev=1.0) and w.loss("b", "bad"), None, "prev_score"),
        (lambda w: w.game("b", "bad", 2, 1.0, prev=None) and w.loss("b", "bad"), None, "prev_score"),
    ],
)
def test_each_gate_fails_and_writes_nothing(spark, tmp_path, change, spoil, message):
    w = small()
    assert w.labels[0][0] == "g21"  # 20 baseline games come first
    if change:
        change(w)
    w.write(spark, tmp_path)
    if spoil:
        spoil(tmp_path)
    before = snapshot(tmp_path)
    with pytest.raises(month.CheckFailed, match=message):
        run(spark, tmp_path)
    assert snapshot(tmp_path) == before


def test_rerun_is_byte_identical_and_needs_overwrite(spark, tmp_path):
    out = noisy().write(spark, tmp_path)
    before = snapshot(out)
    run(spark, tmp_path)
    result, marker = out / "loss_type_family.json", out / "_FAMILY_SUCCESS"
    first = result.read_bytes()
    assert marker.stat().st_mtime_ns >= result.stat().st_mtime_ns
    after = snapshot(out)
    assert {k: after[k] for k in before} == before  # player_games, estimates.json and _SUCCESS untouched

    for gone in (None, marker, result):  # either file alone is enough to refuse
        if gone:
            saved = gone.read_bytes()
            gone.unlink()
        now = snapshot(out)
        with pytest.raises(month.CheckFailed, match="--overwrite"):
            run(spark, tmp_path)
        assert snapshot(out) == now
        if gone:
            gone.write_bytes(saved)
    run(spark, tmp_path, overwrite=True)
    assert result.read_bytes() == first and marker.exists()

    # A failed gate under --overwrite leaves the old result in place.
    edit_stats(tmp_path, selected=999)
    with pytest.raises(month.CheckFailed):
        run(spark, tmp_path, overwrite=True)
    assert result.read_bytes() == first and marker.exists()


def test_guards(spark, tmp_path):
    w = small()
    w.write(spark, tmp_path, "2026-11")
    with pytest.raises(month.CheckFailed, match="holdout"):
        family.run(spark, "2026-11", str(tmp_path))
    family.run(spark, "2026-11", str(tmp_path), holdout=True, replicates=20, log=lambda _: None)
    personal = tmp_path / "data" / "personal"
    w.write(spark, personal)
    with pytest.raises(month.CheckFailed, match="D41"):
        run(spark, personal)
    assert not (results(personal) / "loss_type_family.json").exists()


def test_main_prints_counts_only(spark, tmp_path, capsys):
    argv = ["--month", MONTH, "--data", str(tmp_path)]
    assert family.main(argv, spark) == 1
    assert "month job did not finish" in capsys.readouterr().err
    small().write(spark, tmp_path)
    assert family.main(argv, spark) == 0
    printed = capsys.readouterr().out
    assert '"evaluated": 6' in printed
    for word in ("estimate", "ci_low", "p_holm", "residual", "meaningful", "_vs_plain"):
        assert word not in printed
    with pytest.raises(SystemExit):
        family.parse_args([*argv, "--days", "1"])  # labels cover a full month only


def test_family_on_the_month_jobs_own_output_and_a_month_rerun_clears_it(spark, tmp_path):
    write_month(spark, tmp_path)
    quiet = {"replicates": 20, "log": lambda _: None}
    month.run(spark, MONTH, str(tmp_path), **quiet)
    games = spark.read.parquet(str(results(tmp_path) / "player_games"))
    # Every loss of the two repeated players: real session columns from the sessions job.
    lost = games.filter("score = 0 and player_key in ('p0', 'p1')").select("game_id", "color").collect()
    write_labels(spark, tmp_path, [(r[0], r[1], i % 2 == 0, False, 1.0) for i, r in enumerate(lost)], {})
    out = family.run(spark, MONTH, str(tmp_path), **quiet)
    want = games.filter("player_key in ('p0', 'p1') and prev_score = 0").count()
    assert out["funnel"]["labels_matched"] == len(lost) == 32
    assert out["funnel"]["followed_in_session"] == out["funnel"]["evaluated"] == want

    month.run(spark, MONTH, str(tmp_path), overwrite=True, **quiet)
    names = {p.name for p in results(tmp_path).iterdir()}
    assert "_SUCCESS" in names and not names & {"loss_type_family.json", "_FAMILY_SUCCESS"}
