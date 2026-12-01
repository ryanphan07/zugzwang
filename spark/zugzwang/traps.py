"""The pre-registered trap-opening list (D26).

It must equal the table in docs/analysis-plan.md; tests/test_traps.py fails if
they differ. A loss gets the cheeky type from this list only when the opponent
is the side that plays the trap.
"""

from typing import NamedTuple

from pyspark.sql import Column
from pyspark.sql import functions as F


class Trap(NamedTuple):
    name: str
    prefix: str  # space-separated SAN, without + and #
    played_by: str  # "white" or "black"


TRAPS: tuple[Trap, ...] = (
    Trap("Stafford Gambit", "e4 e5 Nf3 Nf6 Nxe5 Nc6", "black"),
    Trap("Englund Gambit", "d4 e5", "black"),
    Trap("Halloween Gambit", "e4 e5 Nf3 Nc6 Nc3 Nf6 Nxe5", "white"),
    Trap("Fried Liver Attack", "e4 e5 Nf3 Nc6 Bc4 Nf6 Ng5 d5 exd5 Nxd5 Nxf7", "white"),
    Trap("Wayward Queen Attack", "e4 e5 Qh5", "white"),
    Trap("Blackburne Shilling Gambit", "e4 e5 Nf3 Nc6 Bc4 Nd4", "black"),
    Trap("Jerome Gambit", "e4 e5 Nf3 Nc6 Bc4 Bc5 Bxf7", "white"),
    Trap("Latvian Gambit", "e4 e5 Nf3 f5", "black"),
    Trap("Elephant Gambit", "e4 e5 Nf3 d5", "black"),
    Trap("Fishing Pole", "e4 e5 Nf3 Nc6 Bb5 Nf6 O-O Ng4", "black"),
    Trap("Bongcloud", "e4 e5 Ke2", "white"),
)


def played_by_opponent(moves_san: Column, color: Column) -> Column:
    """True when the game opens with a listed trap played by the side opposite `color`.

    The match is an exact prefix of whole moves: "d4 e5" matches "d4 e5 dxe5"
    but not "d4 e6".
    """
    moves = F.regexp_replace(moves_san, "[+#]", "")
    opponent = F.when(color == "white", "black").otherwise("white")
    hit = F.lit(False)
    for t in TRAPS:
        opens = (moves == t.prefix) | moves.startswith(t.prefix + " ")
        hit = hit | ((opponent == t.played_by) & opens)
    return hit
