"""The month entry point (D53) on small synthetic months written like the parser's S3 prefix."""

import json

import pytest

from tests.test_sessions import SCHEMA, game
from zugzwang import fs, month

MONTH = "2026-10"
PATTERN = ["1-0", "0-1", "0-1", "0-1", "1/2", "1-0", "0-1", "1-0"]  # baseline, H1 and H2 games


def games(day_offset_s=0, players=6, prefix="p"):
    """Each player plays 32 bullet games in a row as white, 5 s between them."""
    out = []
    for p in range(players):
        start = day_offset_s + p * 7200
        for i in range(32):
            res = PATTERN[i % len(PATTERN)]
            out.append(game(f"{prefix}{p}g{i}", start, f"{prefix}{p}", f"{prefix}{p}o{i}", res))
            start += 65
    # One loss excluded by its termination (D28).
    out.append(
        game(f"{prefix}x", day_offset_s, f"{prefix}xw", f"{prefix}xb", "1-0", termination="Rules infraction")
    )
    return out


def write_month(spark, data, m=MONTH, *, stats_delta=0):
    """data/parquet/month=M/ with part files, _parse_stats.json and _SUCCESS, as the parser leaves it.
    Day 1 and day 3 of the month have games, so a --days 1 run keeps only part."""
    all_games = games() + games(day_offset_s=2 * 86400, players=2, prefix="q")
    src = data / "parquet" / f"month={m}"
    spark.createDataFrame([r for g in all_games for r in g], SCHEMA).write.mode("overwrite").parquet(str(src))
    kept = len(all_games)
    stats = {
        "games_read": kept + 5 + stats_delta,
        "rows_written": 2 * (kept + stats_delta),
        "parse_errors": 2,
        "dropped": {"variant": 3},
        "games_read_by_utc_date": {},
    }
    (src / "_parse_stats.json").write_text(json.dumps(stats))
    (src / "_SUCCESS").touch()
    return src


def results(data, m=MONTH):
    return data / "results" / f"month={m}"


def test_guard_refuses_personal_paths(spark, tmp_path):
    data = tmp_path / "data" / "personal" / "lichess"
    write_month(spark, data)
    with pytest.raises(month.CheckFailed, match="D41"):
        month.run(spark, MONTH, str(data))
    assert not (data / "results").exists()
    for path in ["data/personal", "data/personal/chesscom", "s3://b/x/personal/", "./data/personal"]:
        with pytest.raises(month.CheckFailed, match="D41"):
            month.guard(MONTH, path, holdout=False)


def test_guard_refuses_holdout_without_flag(spark, tmp_path):
    write_month(spark, tmp_path, "2026-11")
    with pytest.raises(month.CheckFailed, match="holdout"):
        month.run(spark, "2026-11", str(tmp_path))
    assert not (tmp_path / "results").exists()
    month.guard("2026-11", str(tmp_path), holdout=True)  # Z2-S5's path


def test_missing_success_fails_and_writes_nothing(spark, tmp_path):
    src = write_month(spark, tmp_path)
    (src / "_SUCCESS").unlink()
    with pytest.raises(month.CheckFailed, match="_SUCCESS is missing"):
        month.run(spark, MONTH, str(tmp_path))
    assert not (tmp_path / "results").exists()


@pytest.mark.parametrize("delta", [1, -1])
def test_parquet_and_stats_disagree(spark, tmp_path, delta):
    write_month(spark, tmp_path, stats_delta=delta)
    with pytest.raises(month.CheckFailed, match="Parquet has"):
        month.run(spark, MONTH, str(tmp_path))
    assert not (tmp_path / "results").exists()


def test_stats_rows_must_be_twice_games_kept(spark, tmp_path):
    src = write_month(spark, tmp_path)
    stats = json.loads((src / "_parse_stats.json").read_text())
    stats["parse_errors"] += 1
    (src / "_parse_stats.json").write_text(json.dumps(stats))
    with pytest.raises(month.CheckFailed, match="2 x games kept"):
        month.run(spark, MONTH, str(tmp_path))
    assert not (tmp_path / "results").exists()


def test_full_run_writes_success_last_and_reruns_identically(spark, tmp_path):
    write_month(spark, tmp_path)
    out = results(tmp_path)
    summary = month.run(spark, MONTH, str(tmp_path), replicates=50, log=lambda _: None)

    assert summary["parquet_rows"] == summary["rows_read"] == summary["parse"]["rows_written"]
    assert summary["rows_read"] == summary["rows_written"] + sum(summary["rows_excluded"].values())
    assert summary["rows_excluded"]["rules_infraction_loss"] == 2  # one per games() call
    files = [p for p in out.rglob("*") if p.is_file() and not p.name.endswith(".crc")]
    assert {p.name for p in files} >= {"summary.json", "estimates.json", "_SUCCESS"}
    assert any(p.parent.parent.name == "player_games" for p in files)
    success = (out / "_SUCCESS").stat().st_mtime_ns
    assert all(p.stat().st_mtime_ns <= success for p in files)
    est = json.loads((out / "estimates.json").read_text())
    assert [r["name"] for r in est["primary"]] == ["h1", "h2"]
    assert "loss_types" not in est  # D54: the family waits for the engine types

    first = {n: (out / n).read_text() for n in ("summary.json", "estimates.json")}
    month.run(spark, MONTH, str(tmp_path), replicates=50, log=lambda _: None, overwrite=True)
    assert {n: (out / n).read_text() for n in first} == first


def test_days_run_never_writes_or_prints_an_estimate(spark, tmp_path, capsys):
    write_month(spark, tmp_path)
    assert month.main(["--month", MONTH, "--data", str(tmp_path), "--days", "1"], spark) == 0
    printed = capsys.readouterr().out
    out = tmp_path / "results" / "smoke" / f"month={MONTH}" / "days=1"
    assert not (out / "estimates.json").exists()  # a partial run writes no estimates
    assert (out / "_SUCCESS").exists()
    assert not results(tmp_path).exists()  # the full-month prefix is untouched
    summary = json.loads((out / "summary.json").read_text())
    assert summary["days"] == 1
    assert summary["rows_read"] < summary["parquet_rows"]  # day 3's games are filtered out
    for word in ("estimate", "ci_low", "p_holm", "residual", "meaningful"):
        assert word not in printed


def test_days_out_of_range(spark, tmp_path):
    for days in (0, 31):
        with pytest.raises(month.CheckFailed, match="days must be"):
            month.run(spark, MONTH, str(tmp_path), days=days)


def test_glue_arguments_are_ignored(spark, tmp_path):
    glue_argv = [
        "--JOB_ID", "j_0", "--JOB_RUN_ID", "jr_0", "--JOB_NAME", "zz-month",
        "--job-bookmark-option", "job-bookmark-disable", "--TempDir", "s3://zz-glue-x/tmp/",
        "--month", MONTH, "--data", str(tmp_path), "--days", "2",
    ]  # fmt: skip
    args = month.parse_args(glue_argv)
    assert (args.month, args.data, args.days, args.holdout) == (MONTH, str(tmp_path), 2, False)
    write_month(spark, tmp_path)
    assert month.main(glue_argv, spark) == 0
    assert month.main(["--JOB_NAME", "zz-month", "--month", "2026-11", "--data", str(tmp_path)], spark) == 1


def snapshot(root):
    return {str(p): p.read_bytes() for p in sorted(root.rglob("*")) if p.is_file()}


def test_results_dir(tmp_path):
    d = str(tmp_path)
    assert month.results_dir(d, MONTH, None) == f"{d}/results/month={MONTH}"
    assert month.results_dir(d, MONTH, 3) == f"{d}/results/smoke/month={MONTH}/days=3"
    assert month.results_dir("s3a://b/", MONTH, 1) == f"s3a://b/results/smoke/month={MONTH}/days=1"


def test_full_run_refuses_a_non_empty_prefix_unless_overwrite(spark, tmp_path):
    write_month(spark, tmp_path)
    run = lambda **kw: month.run(spark, MONTH, str(tmp_path), replicates=20, log=lambda _: None, **kw)  # noqa: E731
    run()  # an empty prefix is fine
    before = snapshot(results(tmp_path))
    with pytest.raises(month.CheckFailed, match="--overwrite"):
        run()
    assert snapshot(results(tmp_path)) == before  # nothing deleted or rewritten
    run(overwrite=True)
    assert (results(tmp_path) / "_SUCCESS").exists()


def test_only_temporary_counts_as_empty(spark, tmp_path):
    write_month(spark, tmp_path)
    tmp = results(tmp_path) / "player_games" / "_temporary" / "0"
    tmp.mkdir(parents=True)
    (tmp / "part-x").write_text("debris")
    month.run(spark, MONTH, str(tmp_path), replicates=20, log=lambda _: None)
    assert (results(tmp_path) / "_SUCCESS").exists()


def test_days_run_leaves_a_full_month_byte_identical(spark, tmp_path):
    write_month(spark, tmp_path)
    month.run(spark, MONTH, str(tmp_path), replicates=20, log=lambda _: None)
    before = snapshot(results(tmp_path))
    for _ in range(2):  # a second days run replaces only its own prefix, no flag needed
        month.run(spark, MONTH, str(tmp_path), days=1, replicates=20, log=lambda _: None)
    assert snapshot(results(tmp_path)) == before
    assert (tmp_path / "results" / "smoke" / f"month={MONTH}" / "days=1" / "_SUCCESS").exists()


def test_overwrite_with_days_is_rejected(spark, tmp_path):
    write_month(spark, tmp_path)
    with pytest.raises(month.CheckFailed, match="full month only"):
        month.run(spark, MONTH, str(tmp_path), days=1, overwrite=True, log=lambda _: None)
    assert month.parse_args(["--month", MONTH, "--data", "d", "--overwrite"]).overwrite is True


def test_has_output_missing_path_is_false(spark, tmp_path):
    assert fs.has_output(spark, str(tmp_path / "nope")) is False
