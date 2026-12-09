# D51, D52: one Glue 6.1 job per month, zz-month, on 10 fixed x86 G.1X workers.
# Graviton (G.1X.GRAVITON) waits for the AWS provider to accept it (D52).
# The script and the zugzwang package are uploaded by the same apply, so the
# code Glue runs is the code on main. Runs start only from run-glue.yml (D56).

locals {
  glue_bucket = aws_s3_bucket.this["glue"].bucket
  spark_dir   = "${path.module}/../../spark"
}

# The package as one zip for --extra-py-files, which takes files, not
# directories. Each module is listed by content, so the zip changes only when
# a module does.
data "archive_file" "zugzwang" {
  type             = "zip"
  output_path      = "${path.module}/.build/zugzwang.zip"
  output_file_mode = "0644"

  dynamic "source" {
    for_each = sort(fileset(local.spark_dir, "zugzwang/*.py"))
    content {
      filename = source.value
      content  = file("${local.spark_dir}/${source.value}")
    }
  }
}

resource "aws_s3_object" "glue_package" {
  bucket = local.glue_bucket
  key    = "scripts/zugzwang.zip"
  source = data.archive_file.zugzwang.output_path
  etag   = data.archive_file.zugzwang.output_md5
}

resource "aws_s3_object" "glue_script" {
  bucket = local.glue_bucket
  key    = "scripts/glue_month.py"
  source = "${local.spark_dir}/glue_month.py"
  etag   = filemd5("${local.spark_dir}/glue_month.py")
}

# Off while AWS denies Glue jobs for this account (D57).
resource "aws_glue_job" "month" {
  count             = var.glue_job_enabled ? 1 : 0
  name              = "zz-month"
  description       = "Zugzwang: sessions job and H1/H2 estimators over one month (D52, D53)."
  role_arn          = aws_iam_role.glue.arn
  glue_version      = "6.1"
  worker_type       = "G.1X"
  number_of_workers = 10
  timeout           = 180 # minutes; with 10 workers this is the cost cap (docs/budget.md)
  max_retries       = 0
  execution_class   = "STANDARD"

  command {
    name            = "glueetl"
    script_location = "s3://${local.glue_bucket}/${aws_s3_object.glue_script.key}"
    python_version  = "3"
  }

  execution_property {
    max_concurrent_runs = 1
  }

  default_arguments = {
    "--job-language"    = "python"
    "--extra-py-files"  = "s3://${local.glue_bucket}/${aws_s3_object.glue_package.key}"
    "--TempDir"         = "s3://${local.glue_bucket}/tmp/"
    "--enable-spark-ui" = "true"
    # Spark event logs; spark-logs/ expires after 14 days (D38).
    "--spark-event-logs-path" = "s3://${local.glue_bucket}/spark-logs/"
    # Glue 6.1 turns the managed scaling profile on by default; fixed workers
    # are the cost cap, so turn it off explicitly (removing it does not).
    "--scaling-profile" = "disabled"
  }
}
