"""The month, family, spread or confirm job in Spark local mode on one ECS Fargate task (D68-D70, D73, D76).

    python -m zugzwang.task [--job month|family|spread] --month YYYY-MM --data s3a://<zz-data-* bucket> [...]
    python -m zugzwang.task --job confirm --data s3a://<zz-data-* bucket>

Every other argument and everything the job computes are month.py's (D53),
family.py's (D73), spread.py's or confirm.py's (D76); this module only fixes where Spark runs:
local mode on the task's 4 vCPUs, a 24 GB driver heap inside the 30 GB task,
spill on the task's ephemeral storage, and S3A on the task role's credentials.
The settings are constants, not inputs: the discovery and holdout months, and
all jobs, run with the same ones (D70).
"""

import argparse
import os
import sys

from zugzwang import confirm, family, month, sessions, spread

JOBS = {"month": month, "family": family, "spread": spread, "confirm": confirm}

CORES = 4  # the zz-spark task's vCPUs (infra/main/ecs.tf)
MASTER = f"local[{CORES}]"
# Spark local mode runs everything in the driver JVM. 24 GB of the task's
# 30 GB is heap; the rest is JVM off-heap (metaspace, netty buffers), the
# Python driver and the OS. The jobs have no Python UDFs, so no Python workers.
DRIVER_MEMORY = "24g"
# 16 per core: AQE (on by default) coalesces small shuffles, and a month's
# window sorts stay a few hundred MB per partition. Results do not depend on
# it: the bootstrap weights hash (player_key, replicate) and sums are exact
# decimals (D30, D42).
SHUFFLE_PARTITIONS = 16 * CORES
LOCAL_DIR = "/scratch"  # the image's scratch directory, on the task's ephemeral storage
# Fargate hands the task role's credentials to the container through
# AWS_CONTAINER_CREDENTIALS_RELATIVE_URI; nothing else may supply them.
CREDENTIALS = "software.amazon.awssdk.auth.credentials.ContainerCredentialsProvider"


def spark_conf(env) -> dict[str, str]:
    """Spark settings for the task. ZZ_SPARK_LOCAL_DIR moves the scratch directory (tests only)."""
    scratch = env.get("ZZ_SPARK_LOCAL_DIR") or LOCAL_DIR
    conf = {
        "spark.sql.shuffle.partitions": str(SHUFFLE_PARTITIONS),
        "spark.local.dir": f"{scratch}/spark",
        # S3A buffers each upload block on disk before sending it.
        "spark.hadoop.fs.s3a.buffer.dir": f"{scratch}/s3a",
        "spark.hadoop.fs.s3a.aws.credentials.provider": CREDENTIALS,
    }
    if env.get("AWS_REGION"):
        conf["spark.hadoop.fs.s3a.endpoint.region"] = env["AWS_REGION"]
    return conf


def preflight(data: str, env) -> str | None:
    """The reason the run cannot start, or None."""
    if data.startswith(("s3://", "s3n://")):
        return f"use s3a:// for --data ({data}): this image has the S3A connector only (D69)"
    if data.startswith("s3a://") and not env.get("AWS_REGION"):
        return "AWS_REGION is not set; S3A needs the bucket's region (the task definition sets it)"
    return None


def main(argv: list[str] | None = None, env=None) -> int:
    argv = sys.argv[1:] if argv is None else argv
    env = os.environ if env is None else env
    p = argparse.ArgumentParser(add_help=False, allow_abbrev=False)
    p.add_argument("--job", choices=sorted(JOBS), default="month")
    chosen, argv = p.parse_known_args(argv)
    job = JOBS[chosen.job]
    args = job.parse_args(argv)
    problem = preflight(args.data, env)
    if problem:
        print(f"error: {problem}", file=sys.stderr)
        return 2

    spark = sessions.session(driver_memory=DRIVER_MEMORY, master=MASTER, conf=spark_conf(env))
    spark.sparkContext.setLogLevel("WARN")
    try:
        # From the running session, so the log shows what Spark actually took.
        print(
            f"spark: master={spark.sparkContext.master} "
            f"driver_memory={spark.conf.get('spark.driver.memory')} "
            f"shuffle_partitions={spark.conf.get('spark.sql.shuffle.partitions')} "
            f"local_dir={spark.conf.get('spark.local.dir')}"
        )
        return job.main(argv, spark)
    finally:
        spark.stop()


if __name__ == "__main__":
    sys.exit(main())
