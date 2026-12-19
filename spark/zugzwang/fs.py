"""Small file operations through Spark's Hadoop FileSystem (D53).

The same calls work on local paths in tests and on s3:// paths on AWS Glue,
because Hadoop picks the FileSystem from the path's scheme. No Python
dependency beyond pyspark: the calls go through Spark's JVM gateway.
"""

from pyspark.sql import SparkSession


def _fs_and_path(spark: SparkSession, path: str):
    jvm = spark.sparkContext._jvm
    p = jvm.org.apache.hadoop.fs.Path(path)
    return p.getFileSystem(spark.sparkContext._jsc.hadoopConfiguration()), p


def exists(spark: SparkSession, path: str) -> bool:
    fs, p = _fs_and_path(spark, path)
    return bool(fs.exists(p))


def read_text(spark: SparkSession, path: str) -> str:
    fs, p = _fs_and_path(spark, path)
    if fs.getFileStatus(p).getLen() == 0:
        return ""
    stream = fs.open(p)
    try:
        # java.util.Scanner with the start-of-input delimiter reads the whole stream.
        return spark.sparkContext._jvm.java.util.Scanner(stream, "UTF-8").useDelimiter("\\A").next()
    finally:
        stream.close()


def write_text(spark: SparkSession, path: str, text: str) -> None:
    """Creates or replaces one file."""
    fs, p = _fs_and_path(spark, path)
    out = fs.create(p, True)
    try:
        out.write(bytearray(text.encode("utf-8")))
    finally:
        out.close()


def delete(spark: SparkSession, path: str, recursive: bool = False) -> None:
    """Deletes a file (or a directory with recursive=True); a missing path is not an error."""
    fs, p = _fs_and_path(spark, path)
    fs.delete(p, recursive)


def has_output(spark: SparkSession, path: str, ignore: str = "_temporary") -> bool:
    """True if any file under path has no `ignore` directory in its path; a missing path is False.

    A prefix holding only the committer's _temporary debris counts as empty.
    """
    fs, p = _fs_and_path(spark, path)
    if not fs.exists(p):
        return False
    files = fs.listFiles(p, True)
    while files.hasNext():
        parts = files.next().getPath().toString().split("/")
        if ignore not in parts:
            return True
    return False


def list_parts(spark: SparkSession, path: str) -> list[str]:
    """The part-*.parquet files directly under a directory, sorted.

    Reading these instead of the directory keeps S3A from a HEAD on the bare directory
    key, which a role allowed only <prefix>/* may be refused (infra/main/iam.tf).
    """
    fs, p = _fs_and_path(spark, path)
    files = (s.getPath() for s in fs.listStatus(p))
    return sorted(
        f.toString() for f in files if f.getName().startswith("part-") and f.getName().endswith(".parquet")
    )


def join(base: str, *parts: str) -> str:
    """Joins with '/', keeping a scheme such as s3:// intact (pathlib would fold the '//')."""
    return "/".join([base.rstrip("/"), *(x.strip("/") for x in parts)])
