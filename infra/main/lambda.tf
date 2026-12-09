# Stockfish on Lambda (D63): the zz-engine function runs the engine image's
# `zugzwang lambda` entry point. Nothing invokes it on its own; the
# run-engine workflow's dispatcher does, after Ryan approves aws-apply (D64).
#
# Costs (docs/budget.md): billed per GB-second and per request beyond Lambda's
# always-free 400,000 GB-s and 1,000,000 requests a month; the sample is sized
# to stay inside the free allowance (D66). No VPC (S3 and the Lambda API need
# no NAT, D38), no reserved or provisioned concurrency, 512 MB of free
# ephemeral storage.
#
# Off with engine_lambda_enabled = false, like the Glue job (D57): the ECR
# repository stays, the function, its log group and the pull policy go.

locals {
  engine_function  = "zz-engine"
  engine_log_group = "/aws/lambda/zz-engine"
}

resource "aws_cloudwatch_log_group" "engine" {
  count             = var.engine_lambda_enabled ? 1 : 0
  name              = local.engine_log_group
  retention_in_days = 14
}

resource "aws_lambda_function" "engine" {
  count         = var.engine_lambda_enabled ? 1 : 0
  function_name = local.engine_function
  description   = "Zugzwang: Stockfish 19 loss labeler, depth 18, one thread (D59, D63)."
  role          = aws_iam_role.engine.arn
  package_type  = "Image"
  image_uri     = "${aws_ecr_repository.engine.repository_url}:${var.engine_image_tag}"
  # The pinned Stockfish binary is x86-64 (D59); arm64 needs a new decision.
  architectures = ["x86_64"]
  # 1,769 MB is one full vCPU; Threads=1 cannot use more (D63).
  memory_size = 1769
  timeout     = 900

  image_config {
    command = ["lambda"]
  }

  environment {
    variables = {
      ZZ_DATA_BUCKET = aws_s3_bucket.this["data"].bucket
    }
  }

  logging_config {
    log_format = "Text" # the dispatcher parses the plain REPORT line
    log_group  = aws_cloudwatch_log_group.engine[0].name
  }

  depends_on = [aws_iam_role_policy.engine, aws_ecr_repository_policy.engine]
}

# Lambda pulls the image with the repository's policy, limited to this
# function, so it never needs to edit the policy itself.
data "aws_iam_policy_document" "engine_ecr" {
  statement {
    sid     = "LambdaPull"
    actions = ["ecr:BatchGetImage", "ecr:GetDownloadUrlForLayer"]
    principals {
      type        = "Service"
      identifiers = ["lambda.amazonaws.com"]
    }
    condition {
      test     = "StringLike"
      variable = "aws:sourceArn"
      values   = ["arn:${local.partition}:lambda:${var.region}:${local.account_id}:function:${local.engine_function}"]
    }
  }
}

resource "aws_ecr_repository_policy" "engine" {
  count      = var.engine_lambda_enabled ? 1 : 0
  repository = aws_ecr_repository.engine.name
  policy     = data.aws_iam_policy_document.engine_ecr.json
}
