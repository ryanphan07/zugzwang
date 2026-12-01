from pathlib import Path

import pytest

from zugzwang.sessions import session

REPO = Path(__file__).resolve().parents[2]


@pytest.fixture(scope="session")
def spark():
    s = session(driver_memory="1g", master="local[2]")
    s.conf.set("spark.sql.shuffle.partitions", "4")
    s.sparkContext.setLogLevel("ERROR")
    yield s
    s.stop()
