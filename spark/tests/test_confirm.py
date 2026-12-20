"""The holdout confirmation (D25, D76) on synthetic month results."""

import json

import pytest

from tests.test_month import results
from zugzwang import confirm, estimate, month, task

DISCOVERY, HOLDOUT = confirm.DISCOVERY_MONTH, month.HOLDOUT_MONTH
FAMILY = [f"{t}_vs_plain" for t in estimate.LOSS_TYPES]
NULLS = dict.fromkeys(confirm.FIELDS)


def row(name, est, p_holm=0.001, **kw):
    """A result as month.result_row writes it, with D25's verdict recomputed from est and p_holm."""
    reject = p_holm <= estimate.ALPHA
    r = estimate.Result(name, est, est - 0.001, est + 0.001, 0.0005, p_holm / 2, 100, 50, p_holm, reject,
                        reject and abs(est) >= estimate.EFFECT_FLOOR)  # fmt: skip
    return {**month.result_row(r), **kw}


def not_estimable(name):
    blank = dict.fromkeys(("estimate", "ci_low", "ci_high", "se", "p"))
    return row(name, 0.0, 1.0, estimable=False, dropped_replicates=0, **blank)


def secondary(name, est):
    return {**row(name, est), "p_holm": None, "reject": None, "meaningful": None}


def write(data, m, primary=None, family=None, extra=()):
    """One finished month; names not given get a small, not meaningful result."""
    out = results(data, m)
    out.mkdir(parents=True)
    h = [(primary or {}).get(n) or row(n, -0.002) for n in ("h1", "h2")]
    t = [(family or {}).get(n) or row(n, 0.002, 1.0, estimable=True, dropped_replicates=0) for n in FAMILY]
    (out / "estimates.json").write_text(json.dumps({"month": m, "primary": h, "secondary": list(extra)}))
    (out / month.FAMILY_JSON).write_text(json.dumps({"month": m, "loss_types": t}))
    (out / month.SUCCESS).touch()
    (out / month.FAMILY_SUCCESS).touch()
    return out


def run(spark, data):
    out = confirm.run(spark, str(data), log=lambda _: None)
    assert json.loads((data / "results" / "confirmation.json").read_text()) == out
    return {r["name"]: r for g in ("primary", "loss_types", "secondary") for r in out[g]}


def test_each_verdict(spark, tmp_path):
    blunder, time_trouble, cheeky, humiliation = FAMILY

    def typed(name, est, p_holm=0.001):
        return row(name, est, p_holm, estimable=True, dropped_replicates=2)

    write(
        tmp_path,
        DISCOVERY,
        {"h1": row("h1", -0.02), "h2": row("h2", -0.02)},
        {
            blunder: typed(blunder, 0.02),
            time_trouble: typed(time_trouble, -0.03),
            cheeky: typed(cheeky, -0.03),
            humiliation: typed(humiliation, -0.05),
        },
    )
    write(
        tmp_path,
        HOLDOUT,
        {"h1": row("h1", -0.015), "h2": row("h2", 0.02)},
        {
            blunder: typed(blunder, 0.0099),
            time_trouble: typed(time_trouble, -0.03, 0.06),
            cheeky: typed(cheeky, -0.01),
            humiliation: not_estimable(humiliation),
        },
    )
    got = run(spark, tmp_path)
    assert {n: r["confirmed"] for n, r in got.items()} == {
        "h1": True,  # meaningful twice, same direction
        "h2": False,  # opposite signs
        blunder: False,  # below the 0.01 floor in the holdout month
        time_trouble: False,  # Holm p above 0.05 in the holdout month
        cheeky: True,  # at the floor exactly
        humiliation: False,  # not estimable in the holdout month
    }
    assert got["h1"]["discovery"] == {
        "estimate": -0.02, "ci_low": -0.021, "ci_high": -0.019, "p_holm": 0.001, "meaningful": True,
    }  # fmt: skip
    assert got["h1"]["holdout"]["estimate"] == -0.015
    assert got[blunder]["holdout"]["meaningful"] is False
    assert got[humiliation]["holdout"] == NULLS and got[humiliation]["discovery"]["estimate"] == -0.05


def test_meaningful_in_the_holdout_only_is_not_confirmed(spark, tmp_path):
    write(tmp_path, DISCOVERY)
    write(tmp_path, HOLDOUT, {"h1": row("h1", -0.02)})
    got = run(spark, tmp_path)["h1"]
    assert (got["discovery"]["meaningful"], got["holdout"]["meaningful"]) == (False, True)
    assert got["confirmed"] is False


def test_secondaries_are_reported_and_never_confirmed(spark, tmp_path):
    """The plan calls them exploratory; a band seen in one month only has nulls in the other."""
    write(tmp_path, DISCOVERY, extra=[secondary("pp:h1", -0.05), secondary("h1|band=2800", -0.2)])
    write(tmp_path, HOLDOUT, extra=[secondary("pp:h1", -0.05), secondary("h1|speed=blitz", -0.2)])
    got = run(spark, tmp_path)
    assert got["pp:h1"]["discovery"]["estimate"] == got["pp:h1"]["holdout"]["estimate"] == -0.05
    assert got["h1|band=2800"]["holdout"] == NULLS and got["h1|speed=blitz"]["discovery"] == NULLS
    assert not any(got[n]["confirmed"] for n in ("pp:h1", "h1|band=2800", "h1|speed=blitz"))


@pytest.mark.parametrize("m", [DISCOVERY, HOLDOUT])
@pytest.mark.parametrize("marker", [month.SUCCESS, month.FAMILY_SUCCESS])
def test_refuses_an_unfinished_month(spark, tmp_path, m, marker):
    for each in (DISCOVERY, HOLDOUT):
        write(tmp_path, each)
    (results(tmp_path, m) / marker).unlink()
    with pytest.raises(month.CheckFailed, match=f"month={m}/{marker} is missing"):
        confirm.run(spark, str(tmp_path), log=lambda _: None)
    assert not (tmp_path / "results" / "confirmation.json").exists()


def test_refuses_a_result_from_another_month_and_personal_data(spark, tmp_path):
    write(tmp_path, DISCOVERY)
    out = write(tmp_path, HOLDOUT)
    (out / "estimates.json").write_text((results(tmp_path, DISCOVERY) / "estimates.json").read_text())
    with pytest.raises(month.CheckFailed, match="holds a result for month 2026-10"):
        confirm.run(spark, str(tmp_path), log=lambda _: None)
    with pytest.raises(month.CheckFailed, match="personal"):
        confirm.run(spark, "data/personal/lichess", log=lambda _: None)


def test_rerun_is_byte_identical_and_stdout_has_no_verdict(spark, tmp_path, capsys):
    for m in (DISCOVERY, HOLDOUT):
        write(tmp_path, m, {"h1": row("h1", -0.02)}, extra=[secondary("pp:h2", -0.01)])
    path = tmp_path / "results" / "confirmation.json"
    assert confirm.main(["--data", str(tmp_path)], spark) == 0
    first = path.read_bytes()
    assert confirm.main(["--data", str(tmp_path)], spark) == 0
    assert path.read_bytes() == first
    said = capsys.readouterr().out
    assert "primary=2 loss_types=4 secondary=1" in said
    for word in ("estimate", "confirmed", "meaningful", "-0.02", "h1"):
        assert word not in said


def test_main_exits_1_on_a_failed_check(spark, tmp_path, capsys):
    assert confirm.main(["--data", str(tmp_path)], spark) == 1
    assert "_SUCCESS is missing" in capsys.readouterr().err


def test_task_job_confirm_takes_data_only():
    """--job confirm (D73's switch) reaches this module; the months are constants, not inputs."""
    assert task.JOBS["confirm"] is confirm
    with pytest.raises(SystemExit):
        task.main(["--job", "confirm", "--month", HOLDOUT, "--data", "/tmp/data"], {})
