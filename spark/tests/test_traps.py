import re

from tests.conftest import REPO
from zugzwang.traps import TRAPS, Trap


def plan_table(text: str) -> list[Trap]:
    """The rows of the trap table in docs/analysis-plan.md."""
    lines = text.splitlines()
    start = lines.index("| Name | SAN prefix | Played by |")
    rows = []
    for line in lines[start + 2 :]:
        if not line.startswith("|"):
            break
        cells = [c.strip() for c in line.strip("|").split("|")]
        rows.append(Trap(*cells))
    return rows


def test_trap_list_matches_plan():
    plan = plan_table((REPO / "docs" / "analysis-plan.md").read_text())
    assert plan == list(TRAPS)


def test_prefixes_are_bare_san():
    for t in TRAPS:
        assert t.played_by in ("white", "black")
        assert re.fullmatch(r"[A-Za-z0-9=-]+( [A-Za-z0-9=-]+)*", t.prefix), t.name
