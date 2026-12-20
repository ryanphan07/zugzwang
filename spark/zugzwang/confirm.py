"""Which discovery results the holdout month confirms (D25, D76).

    python -m zugzwang.confirm --data <dir or s3a://bucket>

Reads both months' finished results (estimates.json from zugzwang.month,
loss_type_family.json from zugzwang.family) and applies estimate.confirmed to
each one by name: meaningful in 2026-10 and again in 2026-11, in the same
direction. Nothing is re-estimated and no threshold is added. Output is
results/confirmation.json, with the two months' numbers side by side:

    primary      H1 and H2
    loss_types   the four family comparisons
    secondary    H1 and H2 per player, by speed class and by rating band. The plan
                 calls these exploratory: they carry no Holm p and no verdict, so
                 they are never confirmed.

A result that is missing or not estimable in a month has null numbers there and is
never confirmed. Both months must hold _SUCCESS and _FAMILY_SUCCESS, else nothing is
written. A rerun replaces the file with identical bytes. stdout carries counts and
paths, never an estimate or a verdict (D53).
"""

import argparse
import json
import sys
import time

from pyspark.sql import SparkSession

from zugzwang import estimate, fs, month, sessions
from zugzwang.month import CheckFailed

DISCOVERY_MONTH = "2026-10"  # D23
CONFIRMATION_JSON = "confirmation.json"
FIELDS = ("estimate", "ci_low", "ci_high", "p_holm", "meaningful")


def read_month(spark: SparkSession, data: str, m: str) -> dict[str, dict[str, dict]]:
    """A finished month's results as {group: {name: row}}."""
    src = month.results_dir(data, m, None)
    for marker in (month.SUCCESS, month.FAMILY_SUCCESS):
        if not fs.exists(spark, fs.join(src, marker)):
            raise CheckFailed(f"{src}/{marker} is missing: {m} is not finished (D76)")
    bodies = [json.loads(fs.read_text(spark, fs.join(src, f))) for f in ("estimates.json", month.FAMILY_JSON)]
    for body in bodies:
        if body["month"] != m:
            raise CheckFailed(f"{src} holds a result for month {body['month']}")
    estimates, family = bodies
    groups = {
        "primary": estimates["primary"],
        "loss_types": family["loss_types"],
        "secondary": estimates["secondary"],
    }
    return {g: {row["name"]: row for row in rows} for g, rows in groups.items()}


def compare(name: str, discovery: dict | None, holdout: dict | None) -> dict:
    """One result in both months; a side that is missing or not estimable is null."""
    sides = [r if r and r.get("estimable", True) else None for r in (discovery, holdout)]
    both = all(sides)
    return {
        "name": name,
        "discovery": {f: sides[0][f] if sides[0] else None for f in FIELDS},
        "holdout": {f: sides[1][f] if sides[1] else None for f in FIELDS},
        "confirmed": both and estimate.confirmed(*(estimate.FamilyResult(**r) for r in sides)),
    }


def run(spark: SparkSession, data: str, log=print) -> dict:
    """Writes results/confirmation.json and returns its content; raises CheckFailed on a failed check."""
    month.guard(month.HOLDOUT_MONTH, data, holdout=True)  # D41's personal-data refusal
    discovery = read_month(spark, data, DISCOVERY_MONTH)
    holdout = read_month(spark, data, month.HOLDOUT_MONTH)
    names = {
        "primary": ["h1", "h2"],
        "loss_types": [f"{t}_vs_plain" for t in estimate.LOSS_TYPES],
        "secondary": sorted(discovery["secondary"].keys() | holdout["secondary"].keys()),
    }
    out: dict = {"discovery_month": DISCOVERY_MONTH, "holdout_month": month.HOLDOUT_MONTH}
    for group, wanted in names.items():
        out[group] = [compare(n, discovery[group].get(n), holdout[group].get(n)) for n in wanted]
    path = fs.join(data, "results", CONFIRMATION_JSON)
    fs.write_text(spark, path, json.dumps(out, indent=2, sort_keys=True, allow_nan=False) + "\n")
    log("confirmation counts: " + " ".join(f"{g}={len(out[g])}" for g in names))
    log(f"wrote {path}")
    return out


def parse_args(argv: list[str]) -> argparse.Namespace:
    p = argparse.ArgumentParser(description=__doc__.splitlines()[0], allow_abbrev=False)
    p.add_argument("--data", required=True, help="directory or s3a://bucket holding results/")
    return p.parse_args(argv)


def main(argv: list[str] | None = None, spark: SparkSession | None = None) -> int:
    args = parse_args(sys.argv[1:] if argv is None else argv)
    start = time.monotonic()
    own = spark is None
    if own:
        spark = sessions.session(driver_memory=None, master=None)
        spark.sparkContext.setLogLevel("WARN")
    try:
        run(spark, args.data)
    except CheckFailed as e:
        print(f"error: {e}", file=sys.stderr)
        return 1
    finally:
        if own:
            spark.stop()
    print(f"wall_time_s={time.monotonic() - start:.1f}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
