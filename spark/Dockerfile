# Local PySpark matching AWS Glue 6.1: Python 3.14, Java 17, Spark 4.1.3 (D31, D51).
# Two stages, one base:
#   deps  holds only the dependencies; make spark-check and spark-local mount
#         the repository read-only, so code changes need no rebuild.
#   task  is the month job on one ECS Fargate task (D68, D69): deps plus the
#         S3A connector and the job's code, pushed to ECR as zz-spark.
FROM python:3.14-slim-bookworm AS deps

RUN apt-get update \
    && apt-get install -y --no-install-recommends openjdk-17-jre-headless procps \
    && rm -rf /var/lib/apt/lists/*

COPY --from=ghcr.io/astral-sh/uv:0.13.7 /uv /usr/local/bin/uv

ENV UV_PROJECT_ENVIRONMENT=/opt/venv \
    PATH=/opt/venv/bin:$PATH \
    PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    HOME=/tmp

WORKDIR /opt/zugzwang
COPY pyproject.toml uv.lock ./
RUN uv sync --frozen --no-install-project && rm -rf /root/.cache

FROM deps AS task

# S3A for Spark 4.1.3 (D69): pyspark 4.1.3 ships hadoop-client 3.4.2, so
# hadoop-aws must be 3.4.2, with the AWS SDK v2 bundle (2.29.52) and the
# analytics accelerator (1.2.1) its pom names as compile dependencies
# (hadoop-project 3.4.2). From Maven Central, pinned by SHA-256; they land in
# pyspark's own jars directory, so they are on Spark's classpath. --chmod:
# a downloaded file is otherwise 0600, unreadable by the task user.
ARG JARS=/opt/venv/lib/python3.14/site-packages/pyspark/jars
ADD --chmod=644 --checksum=sha256:d2d24e6b715b5656b9d238bf13b6682a07e2004dd36aad74a73aeb854319f4d9 \
    https://repo1.maven.org/maven2/org/apache/hadoop/hadoop-aws/3.4.2/hadoop-aws-3.4.2.jar $JARS/
ADD --chmod=644 --checksum=sha256:62638f33045690c6bc5e496b54b0b2e89a9ad38cbedacdf6e017fea6bc85f55c \
    https://repo1.maven.org/maven2/software/amazon/awssdk/bundle/2.29.52/bundle-2.29.52.jar $JARS/
ADD --chmod=644 --checksum=sha256:11029552e37408e41e689b20150f4b372e0b4f232de321ccafd0fcf443cdfb5a \
    https://repo1.maven.org/maven2/software/amazon/s3/analyticsaccelerator/analyticsaccelerator-s3/1.2.1/analyticsaccelerator-s3-1.2.1.jar $JARS/

# Hadoop refuses a UID with no passwd entry (D31), so the task user has one.
# /scratch is on the task's ephemeral storage: Spark's spill and S3A's upload
# buffers (zugzwang.task).
RUN useradd --uid 10001 --no-create-home --home-dir /tmp --shell /usr/sbin/nologin spark \
    && mkdir /scratch && chown spark /scratch

COPY zugzwang/ ./zugzwang/
USER 10001
ENTRYPOINT ["python", "-m", "zugzwang.task"]
