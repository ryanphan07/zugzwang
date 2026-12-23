"""The Fargate entry point (D68-D70): fixed local-mode settings, argument handling, S3A."""

import json
import os
import subprocess
import sys

import pytest
from py4j.protocol import Py4JJavaError

from tests.conftest import REPO
from tests.test_family import small
from tests.test_month import MONTH, results, write_month
from zugzwang import fs, task


def test_settings_are_fixed_for_four_cores():
    assert task.MASTER == "local[4]"
    assert task.DRIVER_MEMORY == "24g"
    assert task.SHUFFLE_PARTITIONS % task.CORES == 0
    assert task.spark_conf({"AWS_REGION": "us-east-2"}) == {
        "spark.sql.shuffle.partitions": "64",
        "spark.local.dir": "/scratch/spark",
        "spark.hadoop.fs.s3a.buffer.dir": "/scratch/s3a",
        "spark.hadoop.fs.s3a.aws.credentials.provider": task.CREDENTIALS,
        "spark.hadoop.fs.s3a.endpoint.region": "us-east-2",
    }


def test_settings_without_region_and_with_a_test_scratch_dir():
    conf = task.spark_conf({"ZZ_SPARK_LOCAL_DIR": "/tmp/x"})
    assert "spark.hadoop.fs.s3a.endpoint.region" not in conf
    assert (conf["spark.local.dir"], conf["spark.hadoop.fs.s3a.buffer.dir"]) == ("/tmp/x/spark", "/tmp/x/s3a")


@pytest.mark.parametrize(
    "data,env,message",
    [
        ("s3://zz-data-x", {"AWS_REGION": "us-east-2"}, "use s3a://"),
        ("s3n://zz-data-x", {}, "use s3a://"),
        ("s3a://zz-data-x", {}, "AWS_REGION is not set"),
    ],
)
def test_refused_before_spark_starts(data, env, message, capsys):
    assert task.main(["--month", MONTH, "--data", data], env) == 2
    assert message in capsys.readouterr().err


def test_job_spread_is_accepted_with_its_own_arguments(capsys):
    argv = ["--job", "spread", "--month", MONTH, "--data", "s3://zz-data-x", "--overwrite"]
    assert task.main(argv, {}) == 2  # past the argument parser, stopped at the path check
    assert "use s3a://" in capsys.readouterr().err


def test_preflight_allows_s3a_with_region_and_local_paths():
    assert task.preflight("s3a://zz-data-x", {"AWS_REGION": "us-east-2"}) is None
    assert task.preflight("/tmp/data", {}) is None


def test_entry_point_runs_a_days_run_with_the_task_settings(spark, tmp_path):
    """A separate process, as on Fargate: its own JVM gets local[4], 24g and the scratch directory."""
    write_month(spark, tmp_path)
    scratch = tmp_path / "scratch"
    env = {k: v for k, v in os.environ.items() if not k.startswith(("AWS_", "ZZ_"))}
    env["ZZ_SPARK_LOCAL_DIR"] = str(scratch)
    proc = subprocess.run(
        [sys.executable, "-m", "zugzwang.task", "--month", MONTH, "--data", str(tmp_path), "--days", "1"],
        cwd=REPO / "spark",
        env=env,
        capture_output=True,
        text=True,
        timeout=600,
    )
    assert proc.returncode == 0, proc.stderr[-2000:]
    settings = f"spark: master=local[4] driver_memory=24g shuffle_partitions=64 local_dir={scratch}/spark"
    assert settings in proc.stdout
    assert (scratch / "spark").is_dir()  # Spark's block manager lived on the scratch volume
    out = tmp_path / "results" / "smoke" / f"month={MONTH}" / "days=1"  # D71
    assert (out / "_SUCCESS").exists() and not (out / "estimates.json").exists()
    assert json.loads((out / "summary.json").read_text())["days"] == 1
    for word in ("estimate", "ci_low", "p_holm", "residual", "meaningful"):
        assert word not in proc.stdout


def test_job_family_runs_the_family_with_the_same_settings(spark, tmp_path):
    """--job family reaches family.main in a session with the month job's settings (D70, D73)."""
    small().write(spark, tmp_path)
    scratch = tmp_path / "scratch"
    env = {k: v for k, v in os.environ.items() if not k.startswith(("AWS_", "ZZ_"))}
    env["ZZ_SPARK_LOCAL_DIR"] = str(scratch)
    argv = ["--job", "family", "--month", MONTH, "--data", str(tmp_path)]
    proc = subprocess.run(
        [sys.executable, "-m", "zugzwang.task", *argv],
        cwd=REPO / "spark",
        env=env,
        capture_output=True,
        text=True,
        timeout=600,
    )
    assert proc.returncode == 0, proc.stderr[-2000:]
    settings = f"spark: master=local[4] driver_memory=24g shuffle_partitions=64 local_dir={scratch}/spark"
    assert settings in proc.stdout
    out = json.loads((results(tmp_path) / "loss_type_family.json").read_text())
    assert out["funnel"]["evaluated"] == 6 and (results(tmp_path) / "_FAMILY_SUCCESS").exists()
    assert "_vs_plain" not in proc.stdout


@pytest.mark.parametrize("extra", [["--job", "other"], ["--job", "family", "--days", "1"]])
def test_bad_job_arguments_are_refused_before_spark_starts(extra):
    with pytest.raises(SystemExit):
        task.main([*extra, "--month", MONTH, "--data", "/tmp/data"], {})


def test_s3a_paths_resolve_to_the_s3a_filesystem(spark):
    """In the task image (make spark-task-check, no network) fs.py's helper gets S3AFileSystem for s3a://
    with the task's settings; the spark-check image has no S3A connector, so there it is skipped."""
    jvm = spark.sparkContext._jvm
    try:
        jvm.java.lang.Class.forName("org.apache.hadoop.fs.s3a.S3AFileSystem")
    except Py4JJavaError:
        if os.environ.get("ZZ_REQUIRE_S3A"):
            raise
        pytest.skip("no S3A connector in this image (only the task image has it)")
    hconf = spark.sparkContext._jsc.hadoopConfiguration()
    for key, value in task.spark_conf({"AWS_REGION": "us-east-2", "ZZ_SPARK_LOCAL_DIR": "/tmp"}).items():
        if key.startswith("spark.hadoop."):
            hconf.set(key.removeprefix("spark.hadoop."), value)
    path = fs.join("s3a://zz-data-example", "results", "month=2026-10", "_SUCCESS")
    assert path == "s3a://zz-data-example/results/month=2026-10/_SUCCESS"
    filesystem, p = fs._fs_and_path(spark, path)
    assert filesystem.getClass().getName() == "org.apache.hadoop.fs.s3a.S3AFileSystem"
    assert p.toUri().getScheme() == "s3a" and p.toUri().getHost() == "zz-data-example"
