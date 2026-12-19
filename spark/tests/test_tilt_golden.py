"""The per-game session columns internal/tilt (Go) must reproduce (D80).

sessions.py is the definition. This test keeps testdata/golden/tilt_sessions.json
equal to its output on the committed inputs; the Go parity test compares the Go
port with the same file. `make tilt-golden` sets ZZ_WRITE_TILT_GOLDEN to rewrite it.
"""

import json
import os

from tests.conftest import REPO
from zugzwang import sessions

INPUTS = REPO / "testdata" / "parquet" / "tilt"
GOLDEN = REPO / "testdata" / "golden" / "tilt_sessions.json"
COLUMNS = [
    "game_id",
    "color",
    "player_key",
    "speed_class",
    "session_id",
    "game_index",
    "prior_loss_streak",
    "requeue_gap_s",
    "expected_score",
    "residual",
    "overlap_excluded",
]


def test_golden_is_sessions_output(spark):
    got = {}
    for path in sorted(INPUTS.iterdir()):
        games = sessions.build(spark.read.parquet(str(path)).select(sessions.INPUT_COLUMNS))
        rows = games.orderBy("player_key", "utc_start", "game_id").select(COLUMNS).collect()
        got[path.name] = [r.asDict() for r in rows]
    if os.environ.get("ZZ_WRITE_TILT_GOLDEN"):
        GOLDEN.write_text(json.dumps(got, indent=1) + "\n")
    assert json.loads(GOLDEN.read_text()) == got
