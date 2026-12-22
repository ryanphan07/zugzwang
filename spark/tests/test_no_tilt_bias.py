"""What H1 and H2 report when the truth is known: players without tilt, with tilt, and with good and bad days.

The suite runs a small season. The full report (no real data; every number is an assumption at work):

    docker run --rm -e ZZ_SIM_REPORT=1 -v "$PWD":/repo:ro -w /repo/spark zugzwang-spark \
        python -m pytest -q -s tests/test_no_tilt_bias.py -k report
"""

import os

import pytest

from tests.no_tilt_sim import MEAN_SESSIONS, RATING_STEP, SEED, World, parsed_rows
from zugzwang import estimate as est
from zugzwang.sessions import build

REPLICATES = 200
# Large enough for H1's standard error to be about a fifth of the bias the full report finds.
SUITE_PLAYERS = 4_000
REPORT_PLAYERS = 20_000
WORLDS = [
    World("no tilt"),
    World("no tilt, ratings never move", rating_step=0.0),
    World("true drop of 0.01", drop=0.01),
    World("no tilt, form sd 25", form_sd=25.0),
    World("no tilt, form sd 50", form_sd=50.0),
    # Ten times the games per player: what is left is not caused by short histories.
    World("no tilt, long season", mean_sessions=240),
    World("no tilt, long season, ratings never move", mean_sessions=240, rating_step=0.0),
]


def measure(spark, world, players, path):
    """H1, H2 and their per-player versions, by name, from this repository's own sessions and estimators."""
    rows, treated = parsed_rows(spark, world, players, str(path))
    games = build(rows).cache()
    # The simulator drops the score in exactly the games the sessions code treats.
    assert games.filter("h1_treated or h2_treated").count() == treated
    results = est.estimate(games, replicates=REPLICATES)
    games.unpersist()
    return {r.name: r for rs in results.values() for r in rs}


def test_h1_is_not_centered_on_zero_without_tilt(spark, tmp_path):
    h1 = measure(spark, World("no tilt"), SUITE_PLAYERS, tmp_path / "games.csv")["h1"]
    assert h1.ci_low > 0  # players of unchanged strength look better after losses


@pytest.mark.skipif(not os.environ.get("ZZ_SIM_REPORT"), reason="the full simulation, run by hand")
def test_report(spark, tmp_path):
    print(f"\nsimulation, not data: players={REPORT_PLAYERS} replicates={REPLICATES} seed={SEED}")
    print(f"rating change for a loss to an equal opponent={RATING_STEP / 2}")
    for world in WORLDS:
        players = REPORT_PLAYERS * MEAN_SESSIONS // world.mean_sessions  # about the same games in every world
        res = measure(spark, world, players, tmp_path / "games.csv")
        for name in ("h1", "h2", "pp:h1", "pp:h2"):
            r = res[name]
            counts = f"games {r.games} | players {r.players}"
            print(f"{world.name} | {name} | {r.estimate:+.4f} | se {r.se:.4f} | {counts}", flush=True)
