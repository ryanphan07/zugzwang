"""The sessions job on small synthetic games, and on the parser's committed fixture Parquet."""

import json
from datetime import UTC, datetime, timedelta

import pytest
from pyspark.sql import types as T

from tests.conftest import REPO
from zugzwang import sessions

SCHEMA = T.StructType(
    [
        T.StructField("game_id", T.StringType(), False),
        T.StructField("color", T.StringType(), False),
        T.StructField("player_key", T.StringType(), False),
        T.StructField("utc_start", T.TimestampType(), False),
        T.StructField("base_seconds", T.IntegerType(), False),
        T.StructField("increment_seconds", T.IntegerType(), False),
        T.StructField("rating", T.IntegerType(), False),
        T.StructField("opponent_rating", T.IntegerType(), False),
        T.StructField("score", T.DoubleType(), False),
        T.StructField("termination", T.StringType(), False),
        T.StructField("plies", T.IntegerType(), False),
        T.StructField("clock_start_s", T.IntegerType(), True),
        T.StructField("clock_end_s", T.IntegerType(), True),
        T.StructField("lost_on_time", T.BooleanType(), False),
        T.StructField("mated", T.BooleanType(), False),
        T.StructField("moves_san", T.StringType(), False),
    ]
)
T0 = datetime(2026, 10, 1, 12, 0, 0, tzinfo=UTC)


def game(
    gid,
    start_s,
    white,
    black,
    result,
    *,
    base=60,
    inc=0,
    plies=60,
    wclock=(60, 30),
    bclock=(60, 30),
    termination="Normal",
    lost_on_time=False,
    mated=False,
    moves="c4 c5",
):
    """Both rows of one game. With the defaults it lasts 60 s: each side uses 30."""
    score = {"1-0": 1.0, "0-1": 0.0, "1/2": 0.5}[result]
    rows = []
    for color, me, s, clock in (("white", white, score, wclock), ("black", black, 1 - score, bclock)):
        rows.append(
            {
                "game_id": gid,
                "color": color,
                "player_key": me,
                "utc_start": T0 + timedelta(seconds=start_s),
                "base_seconds": base,
                "increment_seconds": inc,
                "rating": 1500,
                "opponent_rating": 1500,
                "score": s,
                "termination": termination,
                "plies": plies,
                "clock_start_s": clock[0] if clock else None,
                "clock_end_s": clock[1] if clock else None,
                "lost_on_time": lost_on_time and s == 0,
                "mated": mated and s == 0,
                "moves_san": moves,
            }
        )
    return rows


def run(spark, games, gap=sessions.SESSION_GAP_S):
    df = spark.createDataFrame([r for g in games for r in g], SCHEMA)
    out = sessions.build(df, gap).collect()
    return {(r["game_id"], r["player_key"]): r for r in out}, sessions.excluded_counts(df)


def chain(player, results, *, step=5, speeds=None):
    """Consecutive games of `player` (white), each starting `step` s after the last one's estimated end."""
    games, start = [], 0
    for i, res in enumerate(results):
        base = (speeds or {}).get(i, 60)
        games.append(game(f"{player}{i}", start, player, f"{player}-opp{i}", res, base=base))
        start += 60 + step
    return games


def test_session_split_at_gap(spark):
    games = [
        game("g1", 0, "a", "o1", "1-0"),  # ends at 60
        game("g2", 60 + 1799, "a", "o2", "1-0"),  # ends at 1919
        game("g3", 1919 + 1800, "a", "o3", "1-0"),
    ]
    rows, _ = run(spark, games)
    g1, g2, g3 = (rows[(g, "a")] for g in ("g1", "g2", "g3"))
    assert [g1["requeue_gap_s"], g2["requeue_gap_s"], g3["requeue_gap_s"]] == [None, 1799.0, 1800.0]
    assert g1["session_id"] == g2["session_id"] == "a:g1"
    assert g3["session_id"] == "a:g3"
    assert [g1["game_index"], g2["game_index"], g3["game_index"]] == [1, 2, 1]
    assert g1["prev_score"] is None and g3["prev_score"] is None and g2["prev_score"] == 1.0


def test_session_gap_is_configurable(spark):
    rows, _ = run(
        spark, [game("g1", 0, "a", "o1", "1-0"), game("g2", 60 + 900, "a", "o2", "1-0")], gap=15 * 60
    )
    assert rows[("g2", "a")]["game_index"] == 1


def test_game_end_estimate(spark):
    # White lost on time: end taken as 0, so 60 + 2 x 21 moves; black: 60 - 40 + 2 x 20.
    long = game("g1", 0, "w", "b", "0-1", inc=2, plies=41, wclock=(60, 3), bclock=(60, 40), lost_on_time=True)
    # Black never moved and lost on time: their whole base; white: 60 - 58 + 1 x 1.
    short = game(
        "g2",
        1000,
        "w2",
        "b2",
        "1-0",
        inc=1,
        plies=1,
        wclock=(60, 58),
        bclock=None,
        lost_on_time=True,
        termination="Time forfeit",
    )
    rows, _ = run(spark, [long, short])
    for gid, player, secs in (("g1", "w", 102 + 60), ("g1", "b", 162), ("g2", "b2", 1000 + 60 + 3)):
        assert rows[(gid, player)]["est_end"] == T0.replace(tzinfo=None) + timedelta(seconds=secs)


def test_requeue_gap_and_overlap(spark):
    long_game = {"base": 300, "wclock": (300, 200), "bclock": (300, 200)}  # 200 s
    games = [
        game("o1", 0, "a", "x1", "0-1", **long_game),
        game("o2", 200 - 61, "a", "x2", "1-0"),  # gap -61
        game("p1", 0, "b", "y1", "0-1", **long_game),
        game("p2", 200 - 60, "b", "y2", "1-0"),  # gap -60
        game("q1", 0, "c", "z1", "0-1"),
        game("q2", 60 + 10, "c", "z2", "1-0"),  # gap 10
        game("r1", 0, "d", "v1", "0-1"),
        game("r2", 60 + 9.5, "d", "v2", "1-0"),  # gap 9.5
    ]
    rows, _ = run(spark, games)
    o2, p2, q2, r2 = rows[("o2", "a")], rows[("p2", "b")], rows[("q2", "c")], rows[("r2", "d")]
    assert (o2["requeue_gap_s"], o2["overlap_excluded"], o2["h2_treated"]) == (-61.0, True, False)
    assert (p2["requeue_gap_s"], p2["overlap_excluded"], p2["h2_treated"]) == (-60.0, False, True)
    assert (q2["h2_treated"], r2["h2_treated"]) == (False, True)


def test_streaks_cross_speeds_and_draws_break_them(spark):
    # Bullet loss, blitz loss, rapid loss, bullet win, bullet game.
    games = chain("s", ["0-1", "0-1", "0-1", "1-0", "1-0"], speeds={1: 300, 2: 900})
    games += chain("d", ["0-1", "1/2", "0-1", "1-0"])
    rows, _ = run(spark, games)
    s = [rows[(f"s{i}", "s")] for i in range(5)]
    assert [r["speed_class"] for r in s] == ["bullet", "blitz", "rapid", "bullet", "bullet"]
    assert [r["prior_loss_streak"] for r in s] == [0, 1, 2, 3, 0]
    assert [r["h1_treated"] for r in s] == [False, False, False, True, False]
    assert [r["in_baseline"] for r in s] == [True, False, False, False, True]
    assert [r["h2_treated"] for r in s] == [False, True, False, True, False]  # rapid is never treated
    d = [rows[(f"d{i}", "d")] for i in range(4)]
    assert [r["prior_loss_streak"] for r in d] == [0, 1, 0, 1]
    assert d[2]["in_baseline"]  # follows a draw


def test_ultrabullet_is_never_evaluated(spark):
    rows, _ = run(spark, chain("u", ["0-1", "0-1", "0-1"], speeds={2: 15}))
    ub = rows[("u2", "u")]
    assert ub["speed_class"] == "ultrabullet"
    assert ub["prior_loss_streak"] == 2
    assert not (ub["h1_treated"] or ub["h2_treated"] or ub["in_baseline"])


@pytest.mark.parametrize(
    "kwargs, loser, want",
    [
        ({"lost_on_time": True, "wclock": (60, 1), "termination": "Time forfeit"}, "w", ["time_trouble"]),
        ({"wclock": (100, 9)}, "w", ["time_trouble"]),
        ({"wclock": (100, 10)}, "w", []),
        ({"plies": 40}, "w", ["cheeky"]),
        ({"plies": 41}, "w", []),
        ({"plies": 30, "mated": True}, "w", ["cheeky"]),
        ({"plies": 30, "lost_on_time": True}, "w", ["time_trouble", "cheeky"]),
        ({"plies": 10, "termination": "Abandoned"}, "w", []),
        # Englund Gambit, played by black: a type only when black is the opponent.
        ({"moves": "d4 e5 dxe5 Nc6 Nf3 Qe7"}, "w", ["cheeky"]),
        ({"moves": "d4 e5 dxe5 Nc6 Nf3 Qe7"}, "b", []),
        ({"moves": "d4 e5 dxe5 Nc6 Nf3 Qe7", "termination": "Abandoned"}, "w", []),
        # Jerome Gambit with its check mark; played by white.
        ({"moves": "e4 e5 Nf3 Nc6 Bc4 Bc5 Bxf7+ Kxf7"}, "b", ["cheeky"]),
        # Not a listed prefix: e4 e5 Nf3 d6 is not the Elephant Gambit's d5.
        ({"moves": "e4 e5 Nf3 d6 d4"}, "w", []),
    ],
)
def test_loss_types(spark, kwargs, loser, want):
    rows, _ = run(spark, [game("g", 0, "w", "b", "0-1" if loser == "w" else "1-0", **kwargs)])
    winner = "b" if loser == "w" else "w"
    assert rows[("g", loser)]["loss_types"] == want
    assert rows[("g", winner)]["loss_types"] is None


def test_previous_loss_types(spark):
    games = [
        game("g1", 0, "a", "o1", "0-1", plies=20),
        game("g2", 65, "a", "o2", "1-0"),
        game("g3", 130, "a", "o3", "1-0"),
    ]
    rows, _ = run(spark, games)
    assert rows[("g2", "a")]["prev_loss_types"] == ["cheeky"]
    assert rows[("g3", "a")]["prev_loss_types"] == []
    assert rows[("g1", "a")]["prev_loss_types"] == []


def test_excluded_terminations(spark):
    games = [
        game("ri", 0, "a", "b", "0-1", termination="Rules infraction"),
        game("un", 0, "c", "d", "1-0", termination="Unterminated"),
        game("ab", 0, "e", "f", "1-0", termination="Abandoned"),
    ]
    rows, excluded = run(spark, games)
    assert excluded == {"rules_infraction_loss": 1, "unterminated_loss": 1}
    assert ("ri", "a") not in rows and ("un", "d") not in rows
    assert {("ri", "b"), ("un", "c"), ("ab", "e"), ("ab", "f")} <= rows.keys()


def test_expected_score_and_residual(spark):
    g = game("g", 0, "w", "b", "1-0")
    g[0]["opponent_rating"] = g[1]["rating"] = 1900
    rows, _ = run(spark, [g])
    w = rows[("g", "w")]
    assert w["expected_score"] == pytest.approx(1 / 11)
    assert w["residual"] == pytest.approx(1 - 1 / 11)


def test_job_reads_parser_fixture(spark, tmp_path):
    """The parser's own Parquet (timestamp micros, dictionary strings, optionals) goes through the job."""
    fixture = REPO / "testdata" / "parquet" / "fixtures"
    df = spark.read.parquet(str(fixture))
    types = {f.name: f.dataType for f in df.schema.fields}
    assert isinstance(types["utc_start"], T.TimestampType | T.TimestampNTZType)
    assert types["clock_start_s"] == T.IntegerType() and types["score"] == T.DoubleType()
    assert df.count() == 22

    summary = sessions.run(spark, str(fixture), str(tmp_path))
    assert summary["rows_read"] == 22
    assert summary["rows_written"] + sum(summary["rows_excluded"].values()) == 22
    assert summary["games_by_speed_class"]["ultrabullet"] == 2  # fixture 16, both rows
    assert json.loads((tmp_path / "summary.json").read_text()) == summary
    out = spark.read.parquet(str(tmp_path / "player_games"))
    assert set(out.columns) == set(sessions.OUTPUT_COLUMNS)
    assert out.count() == summary["rows_written"]


def test_summary_holds_counts_only(spark, tmp_path):
    summary = sessions.run(spark, str(REPO / "testdata" / "parquet" / "fixtures"), str(tmp_path))

    def leaves(v):
        return [x for w in v.values() for x in leaves(w)] if isinstance(v, dict) else [v]

    counts = [x for k, v in summary.items() if k != "session_gap_s" for x in leaves(v)]
    assert counts and all(isinstance(x, int) for x in counts)
