# Roles for later Z2 sessions, created now and unused (D38). IAM is free.
# Both live under the path /zz/ and carry the zz-workload-boundary policy from
# infra/bootstrap: zz-apply may create roles only that way (D37), and the
# boundary caps what any policy attached here could ever grant.

locals {
  boundary_arn = "arn:${local.partition}:iam::${local.account_id}:policy/zz/zz-workload-boundary"
  data_arn     = aws_s3_bucket.this["data"].arn
  glue_arn     = aws_s3_bucket.this["glue"].arn
  logs_arn     = "arn:${local.partition}:logs:${var.region}:${local.account_id}"
  glue_cat_arn = "arn:${local.partition}:glue:${var.region}:${local.account_id}"
  glue_db      = "zz"
}

# ---- Glue job role (discovery and holdout months, Z2) -------------------------

data "aws_iam_policy_document" "glue_trust" {
  statement {
    actions = ["sts:AssumeRole"]
    principals {
      type        = "Service"
      identifiers = ["glue.amazonaws.com"]
    }
  }
}

resource "aws_iam_role" "glue" {
  name                 = "zz-glue"
  path                 = "/zz/"
  description          = "Zugzwang Spark job on Glue: reads parser Parquet, writes results (D5)."
  assume_role_policy   = data.aws_iam_policy_document.glue_trust.json
  permissions_boundary = local.boundary_arn
}

data "aws_iam_policy_document" "glue" {
  statement {
    sid       = "ListBuckets"
    actions   = ["s3:ListBucket"]
    resources = [local.data_arn, local.glue_arn]
  }

  statement {
    sid     = "ReadInputs"
    actions = ["s3:GetObject"]
    resources = [
      "${local.data_arn}/parquet/*",
      "${local.data_arn}/engine/*",
      "${local.glue_arn}/scripts/*",
    ]
  }

  statement {
    sid     = "WriteOutputs"
    actions = ["s3:GetObject", "s3:PutObject", "s3:DeleteObject"]
    resources = [
      "${local.data_arn}/results/*",
      "${local.data_arn}/engine/input/*",
      "${local.data_arn}/tmp/*",
      "${local.glue_arn}/tmp/*",
      "${local.glue_arn}/spark-logs/*",
    ]
  }

  statement {
    sid       = "Logs"
    actions   = ["logs:CreateLogGroup", "logs:CreateLogStream", "logs:PutLogEvents"]
    resources = ["${local.logs_arn}:log-group:/aws-glue/*"]
  }

  # Athena tables over the results live in one Glue database.
  statement {
    sid = "Catalog"
    actions = [
      "glue:GetDatabase",
      "glue:GetTable",
      "glue:GetTables",
      "glue:CreateTable",
      "glue:UpdateTable",
      "glue:GetPartition",
      "glue:GetPartitions",
      "glue:BatchGetPartition",
      "glue:CreatePartition",
      "glue:BatchCreatePartition",
    ]
    resources = [
      "${local.glue_cat_arn}:catalog",
      "${local.glue_cat_arn}:database/${local.glue_db}",
      "${local.glue_cat_arn}:table/${local.glue_db}/*",
    ]
  }

  statement {
    sid       = "JobMetrics"
    actions   = ["cloudwatch:PutMetricData"]
    resources = ["*"]
    condition {
      test     = "StringEquals"
      variable = "cloudwatch:namespace"
      values   = ["Glue"]
    }
  }
}

resource "aws_iam_role_policy" "glue" {
  name   = "zz-glue"
  role   = aws_iam_role.glue.id
  policy = data.aws_iam_policy_document.glue.json
}

# ---- Lambda role (Stockfish engine checks, Z2) --------------------------------

data "aws_iam_policy_document" "lambda_trust" {
  statement {
    actions = ["sts:AssumeRole"]
    principals {
      type        = "Service"
      identifiers = ["lambda.amazonaws.com"]
    }
  }
}

resource "aws_iam_role" "engine" {
  name                 = "zz-engine"
  path                 = "/zz/"
  description          = "Zugzwang Stockfish checks on Lambda: reads parsed parts (D6, D63)."
  assume_role_policy   = data.aws_iam_policy_document.lambda_trust.json
  permissions_boundary = local.boundary_arn
}

data "aws_iam_policy_document" "engine" {
  # The function reads parsed parts only (D64); the dispatcher writes
  # engine/ through the workflow role.
  statement {
    sid       = "ReadParts"
    actions   = ["s3:GetObject"]
    resources = ["${local.data_arn}/parquet/month=*/*"]
  }

  # Same account, so the execution role alone may grant the image pull
  # (Lambda's container image docs); the boundary allows these two actions.
  statement {
    sid       = "EnginePull"
    actions   = ["ecr:BatchGetImage", "ecr:GetDownloadUrlForLayer"]
    resources = [aws_ecr_repository.engine.arn]
  }

  # Terraform creates the log group (14-day retention); the function only
  # writes to it.
  statement {
    sid       = "Logs"
    actions   = ["logs:CreateLogStream", "logs:PutLogEvents"]
    resources = ["${local.logs_arn}:log-group:/aws/lambda/zz-engine:*"]
  }
}

resource "aws_iam_role_policy" "engine" {
  name   = "zz-engine"
  role   = aws_iam_role.engine.id
  policy = data.aws_iam_policy_document.engine.json
}

# ---- Spark month task roles (Fargate, D68) ------------------------------------
# The zz-glue statements for the data bucket, narrowed to what month.py
# touches: read parquet/, write results/ and tmp/. The trust policy is
# ecs.tf's ecs_tasks_trust; the boundary is unchanged.

resource "aws_iam_role" "spark" {
  name                 = "zz-spark"
  path                 = "/zz/"
  description          = "Zugzwang Spark month task: reads parquet/, writes results/ and tmp/ (D68)."
  assume_role_policy   = data.aws_iam_policy_document.ecs_tasks_trust.json
  permissions_boundary = local.boundary_arn
}

data "aws_iam_policy_document" "spark" {
  # S3A lists prefixes to tell files from directories, as zz-glue does.
  statement {
    sid       = "ListData"
    actions   = ["s3:ListBucket"]
    resources = [local.data_arn]
  }

  statement {
    sid       = "ReadParquet"
    actions   = ["s3:GetObject"]
    resources = ["${local.data_arn}/parquet/*"]
  }

  # The family job (D73) reads the engine sample's labels and stats, not the
  # selection, the shards or the probe. It opens the labels' files by name, so
  # it needs no HEAD on the bare "labels" key (fs.list_parts).
  statement {
    sid     = "ReadEngineLabels"
    actions = ["s3:GetObject"]
    resources = [
      "${local.data_arn}/engine/month=*/labels/*",
      "${local.data_arn}/engine/month=*/sample/_engine_stats.json",
    ]
  }

  # The bare "results" and "tmp" keys too: S3A's mkdirs checks that no parent
  # path is a file with a HEAD, and a HEAD the role may not make is a 403,
  # which S3A reports as an error, not as a missing key.
  # AbortMultipartUpload lets S3A clean up an upload it could not finish.
  statement {
    sid     = "WriteResults"
    actions = ["s3:GetObject", "s3:PutObject", "s3:DeleteObject", "s3:AbortMultipartUpload"]
    resources = [
      "${local.data_arn}/results",
      "${local.data_arn}/results/*",
      "${local.data_arn}/tmp",
      "${local.data_arn}/tmp/*",
    ]
  }
}

resource "aws_iam_role_policy" "spark" {
  name   = "zz-spark"
  role   = aws_iam_role.spark.id
  policy = data.aws_iam_policy_document.spark.json
}

# Execution role: what ECS does before the container starts: pull the image
# and create the log stream. No secrets: the Spark job needs none.
resource "aws_iam_role" "spark_exec" {
  name                 = "zz-spark-exec"
  path                 = "/zz/"
  description          = "ECS agent for the Spark month task: image pull and logs (D68)."
  assume_role_policy   = data.aws_iam_policy_document.ecs_tasks_trust.json
  permissions_boundary = local.boundary_arn
}

data "aws_iam_policy_document" "spark_exec" {
  # GetAuthorizationToken has no resource-level permissions.
  statement {
    sid       = "EcrAuth"
    actions   = ["ecr:GetAuthorizationToken"]
    resources = ["*"]
  }

  statement {
    sid       = "EcrPull"
    actions   = ["ecr:BatchGetImage", "ecr:GetDownloadUrlForLayer", "ecr:BatchCheckLayerAvailability"]
    resources = [aws_ecr_repository.spark.arn]
  }

  statement {
    sid       = "Logs"
    actions   = ["logs:CreateLogStream", "logs:PutLogEvents"]
    resources = ["${local.logs_arn}:log-group:${local.spark_log_group}:log-stream:*"]
  }
}

resource "aws_iam_role_policy" "spark_exec" {
  name   = "zz-spark-exec"
  role   = aws_iam_role.spark_exec.id
  policy = data.aws_iam_policy_document.spark_exec.json
}
