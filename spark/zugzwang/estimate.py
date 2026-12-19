"""H1, H2 and loss-type estimators with a player-level Poisson bootstrap (D25, D30).

Input is the sessions job's player_games table. Each statistic compares a
game's residual with its player's baseline for that speed class:

    dev = residual - mean residual over the player's baseline games (same speed_class)

and a (player, speed_class) with fewer than MIN_BASELINE_GAMES baseline games
contributes nothing. Players are resampled with Poisson(1) weights drawn from
xxhash64(player_key, replicate), so a rerun gives identical intervals. A
player's baseline uses only their own games, so reweighting players leaves it
unchanged and each replicate needs only per-player sums.

Z1 runs these on synthetic data only; no estimate on real data before Z2.
"""

import math
from collections.abc import Callable, Sequence
from dataclasses import dataclass, replace

from pyspark.sql import Column, DataFrame
from pyspark.sql import functions as F

from zugzwang.sessions import FAST

REPLICATES = 1000
ALPHA = 0.05
EFFECT_FLOOR = 0.01  # D25: |estimate| must reach 1 point of expected score
MIN_BASELINE_GAMES = 10
# Sums run in exact decimal: double addition depends on the order Spark's tasks finish,
# which broke D30's identical reruns. 18 places is far below any residual's precision.
EXACT = "decimal(38,18)"
# The pre-registered loss-type family (D14, D28). Blunder and humiliation need Stockfish (Z2).
LOSS_TYPES = ("blunder", "time_trouble", "cheeky", "humiliation")
ENGINE_FREE_LOSS_TYPES = ("time_trouble", "cheeky")

_U_BITS = 53
# Poisson(1) CDF up to k = 15; P(K > 15) is below 1e-13.
_POISSON_CDF = [sum(math.exp(-1) / math.factorial(j) for j in range(k + 1)) for k in range(16)]


@dataclass(frozen=True)
class Result:
    name: str
    estimate: float
    ci_low: float
    ci_high: float
    se: float
    p: float
    games: int
    players: int
    p_holm: float | None = None  # set for the primary and loss-type families
    reject: bool | None = None  # Holm-adjusted p <= ALPHA
    meaningful: bool | None = None  # reject and |estimate| >= EFFECT_FLOOR


@dataclass(frozen=True)
class FamilyResult(Result):
    estimable: bool = True  # both groups have an evaluated game (D75)
    dropped_replicates: int = 0  # bootstrap replicates where either group drew no game


def poisson_weight(player_key: Column, replicate: Column) -> Column:
    """A Poisson(1) draw by inverse CDF from a uniform made of xxhash64(player_key, replicate)."""
    h = F.xxhash64(player_key, replicate)
    u = h.bitwiseAND(F.lit((1 << _U_BITS) - 1)).cast("double") / float(1 << _U_BITS)
    w = F.lit(len(_POISSON_CDF))
    for k in reversed(range(len(_POISSON_CDF))):
        w = F.when(u < _POISSON_CDF[k], k).otherwise(w)
    return w


def deviations(games: DataFrame) -> DataFrame:
    """Games of (player, speed_class) pairs with enough baseline games, with dev = residual - baseline."""
    base = (
        games.filter("in_baseline")
        .groupBy("player_key", "speed_class")
        .agg(
            (F.sum(F.col("residual").cast(EXACT)) / F.count("*")).cast("double").alias("baseline"),
            F.count("*").alias("baseline_games"),
        )
        .filter(F.col("baseline_games") >= MIN_BASELINE_GAMES)
    )
    return games.join(base, ["player_key", "speed_class"]).withColumn(
        "dev", F.col("residual") - F.col("baseline")
    )


def _groups(dev: DataFrame, loss_types: Sequence[str]) -> DataFrame:
    """One row per (game, group label) for every group a game belongs to."""
    fast = F.col("speed_class").isin(FAST)
    after_loss = F.coalesce(F.col("prev_score") == 0, F.lit(False))
    band = (F.floor(F.col("rating") / 400) * 400).cast("int").cast("string")
    labels = []
    for h in ("h1", "h2"):
        treated = F.col(f"{h}_treated")
        labels += [
            F.when(treated, F.lit(h)),
            F.when(treated, F.concat(F.lit(f"{h}|speed="), F.col("speed_class"))),
            F.when(treated, F.concat(F.lit(f"{h}|band="), band)),
        ]
    plain = fast & after_loss & (F.size("prev_loss_types") == 0)
    labels.append(F.when(plain, F.lit("after:plain")))
    for t in loss_types:
        labels.append(F.when(fast & after_loss & F.array_contains("prev_loss_types", t), F.lit(f"after:{t}")))
    return dev.select(
        "player_key", "dev", F.explode(F.filter(F.array(*labels), lambda x: x.isNotNull())).alias("group")
    )


def _player_sums(grouped: DataFrame) -> DataFrame:
    """Per (player, group): s = sum of dev, n = games. The "pp:" groups weight each player 1."""
    per = grouped.groupBy("player_key", "group").agg(
        F.sum(F.col("dev").cast(EXACT)).cast(EXACT).alias("s"), F.count("*").alias("n")
    )
    pp = per.filter(F.col("group").isin("h1", "h2")).select(
        "player_key",
        F.concat(F.lit("pp:"), "group").alias("group"),
        (F.col("s") / F.col("n")).cast(EXACT).alias("s"),
        F.lit(1).cast("long").alias("n"),
    )
    return per.unionByName(pp)


def _percentile(sorted_vals: list[float], q: float) -> float:
    pos = q * (len(sorted_vals) - 1)
    lo = math.floor(pos)
    hi = min(lo + 1, len(sorted_vals) - 1)
    return sorted_vals[lo] + (sorted_vals[hi] - sorted_vals[lo]) * (pos - lo)


def _summarize(name: str, point: float, reps: list[float], games: int, players: int) -> Result:
    reps = sorted(r for r in reps if not math.isnan(r))
    mean = sum(reps) / len(reps)
    se = math.sqrt(sum((r - mean) ** 2 for r in reps) / (len(reps) - 1))
    p = math.erfc(abs(point / se) / math.sqrt(2)) if se > 0 else float("nan")
    return Result(name, point, _percentile(reps, 0.025), _percentile(reps, 0.975), se, p, games, players)


def holm(pvalues: Sequence[float]) -> list[float]:
    """Holm-adjusted p-values, in the input order."""
    m = len(pvalues)
    order = sorted(range(m), key=lambda i: pvalues[i])
    adjusted = [0.0] * m
    running = 0.0
    for rank, i in enumerate(order):
        running = max(running, min(1.0, (m - rank) * pvalues[i]))
        adjusted[i] = running
    return adjusted


def _with_holm[R: Result](results: list[R], pvalues: Sequence[float] | None = None) -> list[R]:
    """Sets p_holm, reject and meaningful; pvalues replaces the results' own p in the adjustment."""
    adjusted = holm([r.p for r in results] if pvalues is None else pvalues)
    out = []
    for r, adj in zip(results, adjusted, strict=True):
        reject = adj <= ALPHA
        meaningful = reject and abs(r.estimate) >= EFFECT_FLOOR
        out.append(replace(r, p_holm=adj, reject=reject, meaningful=meaningful))
    return out


def _bootstrap(grouped: DataFrame, replicates: int) -> tuple[dict, list[dict]]:
    """Point totals {group: (s, n, players)} and, per replicate, the reweighted {group: (s, n)}.

    grouped has one row (player_key, group, dev) per game and group. Players are the
    resampling unit: every group in a replicate uses the same weight for a player (D30).
    """
    sums = _player_sums(grouped).cache()
    totals = {
        r["group"]: (float(r["s"]), r["n"], r["players"])
        for r in sums.groupBy("group")
        .agg(F.sum("s").alias("s"), F.sum("n").alias("n"), F.countDistinct("player_key").alias("players"))
        .collect()
    }

    weights = (
        sums.select("player_key")
        .distinct()
        .crossJoin(grouped.sparkSession.range(replicates).withColumnRenamed("id", "replicate"))
        .withColumn("w", poisson_weight(F.col("player_key"), F.col("replicate")))
    )
    boot = (
        sums.join(weights, "player_key")
        .groupBy("replicate", "group")
        .agg(F.sum(F.col("w") * F.col("s")).alias("s"), F.sum(F.col("w") * F.col("n")).alias("n"))
        .collect()
    )
    sums.unpersist()
    reps: list[dict[str, tuple[float, float]]] = [{} for _ in range(replicates)]
    for row in boot:
        reps[row["replicate"]][row["group"]] = (float(row["s"]), row["n"])
    return totals, reps


def _mean(table: dict, group: str) -> float:
    s, n = table.get(group, (0.0, 0))[:2]
    return s / n if n else float("nan")


def _minus_plain(table: dict, loss_type: str) -> float:
    return _mean(table, f"after:{loss_type}") - _mean(table, "after:plain")


def estimate(
    games: DataFrame,
    replicates: int = REPLICATES,
    loss_types: Sequence[str] = ENGINE_FREE_LOSS_TYPES,
) -> dict[str, list[Result]]:
    """Returns "primary" (H1, H2; Holm over 2), "loss_types" (each type minus plain; Holm over
    the types given) and "secondary" (per-player means and breakdowns; unadjusted, exploratory)."""
    totals, reps = _bootstrap(_groups(deviations(games), loss_types), replicates)

    def stat(name: str, f: Callable[[dict], float], groups: list[str]) -> Result | None:
        if any(g not in totals for g in groups):
            return None
        games_n = sum(totals[g.removeprefix("pp:")][1] for g in groups)
        players = max(totals[g][2] for g in groups)
        return _summarize(name, f(totals), [f(r) for r in reps], games_n, players)

    primary = [stat(h, lambda t, h=h: _mean(t, h), [h]) for h in ("h1", "h2")]
    types = [
        stat(
            f"{t}_vs_plain",
            lambda tb, t=t: _minus_plain(tb, t),
            [f"after:{t}", "after:plain"],
        )
        for t in loss_types
    ]
    secondary = [
        stat(g, lambda t, g=g: _mean(t, g), [g])
        for g in sorted(totals)
        if g.startswith(("pp:", "h1|", "h2|"))
    ]
    return {
        "primary": _with_holm([r for r in primary if r is not None]),
        "loss_types": _with_holm([r for r in types if r is not None]),
        "secondary": [r for r in secondary if r is not None],
    }


def family(evaluated: DataFrame, replicates: int = REPLICATES) -> list[FamilyResult]:
    """The pre-registered loss-type family: each of LOSS_TYPES minus plain, Holm over all four (D67, D75).

    evaluated has one row per evaluated game: player_key, dev (deviations()), and types, the
    merged loss types of the sampled loss before it (empty for plain). A comparison with an
    empty group is not estimable: NaN statistics, and p = 1 in Holm so the family stays at 4.
    """
    labels = [F.when(F.size("types") == 0, F.lit("after:plain"))]
    labels += [F.when(F.array_contains("types", t), F.lit(f"after:{t}")) for t in LOSS_TYPES]
    grouped = evaluated.select(
        "player_key", "dev", F.explode(F.filter(F.array(*labels), lambda x: x.isNotNull())).alias("group")
    )
    totals, reps = _bootstrap(grouped, replicates)
    nan = float("nan")
    results = []
    for t in LOSS_TYPES:
        groups = [totals[g] for g in (f"after:{t}", "after:plain") if g in totals]
        games_n, players = sum(g[1] for g in groups), max((g[2] for g in groups), default=0)
        name = f"{t}_vs_plain"
        if len(groups) < 2:
            results.append(FamilyResult(name, nan, nan, nan, nan, nan, games_n, players, estimable=False))
            continue
        diffs = [_minus_plain(r, t) for r in reps]
        r = _summarize(name, _minus_plain(totals, t), diffs, games_n, players)
        results.append(FamilyResult(**r.__dict__, dropped_replicates=sum(math.isnan(d) for d in diffs)))
    # A p-value that does not exist (an empty group, or a zero standard error) enters Holm as 1.
    return _with_holm(results, [1.0 if math.isnan(r.p) else r.p for r in results])


def confirmed(discovery: Result, holdout: Result) -> bool:
    """D25: meaningful in the discovery month and again in the holdout month, same direction."""
    return bool(
        discovery.meaningful
        and holdout.meaningful
        and math.copysign(1, discovery.estimate) == math.copysign(1, holdout.estimate)
    )
