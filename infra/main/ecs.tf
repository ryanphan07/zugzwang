# The month parse on ECS Fargate (D45, D46): one task per month streams
# Lichess's monthly file through the Go parser and writes Parquet to
# s3://zz-data-*/parquet/month=<MONTH>/. Nothing here runs on its own; the
# run-month workflow starts a task after Ryan approves aws-apply.
#
# Costs (docs/budget.md): the cluster and task definition are free; a running
# task is billed per second for 4 vCPU, 8 GB and its public IPv4 address.
# Ephemeral storage stays at the free 20 GB (the task holds one part at a time).

locals {
  parse_log_group = "/zz/ecs/parse"
}

resource "aws_ecs_cluster" "zz" {
  name = "zz"

  # Container Insights is billed per metric; the task logs its own counts.
  setting {
    name  = "containerInsights"
    value = "disabled"
  }
}

resource "aws_cloudwatch_log_group" "parse" {
  name              = local.parse_log_group
  retention_in_days = 14
}

# Egress only, HTTPS only: Lichess, S3 (through the gateway endpoint), ECR,
# CloudWatch Logs and SSM all answer on 443. No ingress rule at all.
resource "aws_security_group" "parse" {
  name        = "zz-parse"
  description = "Month parse task: HTTPS out, nothing in (D45)."
  vpc_id      = aws_vpc.main.id

  egress {
    description = "HTTPS to Lichess and AWS APIs"
    from_port   = 443
    to_port     = 443
    protocol    = "tcp"
    cidr_blocks = ["0.0.0.0/0"]
  }

  tags = { Name = "zz-parse" }
}

# ---- Roles ------------------------------------------------------------------

data "aws_iam_policy_document" "ecs_tasks_trust" {
  statement {
    actions = ["sts:AssumeRole"]
    principals {
      type        = "Service"
      identifiers = ["ecs-tasks.amazonaws.com"]
    }
    condition {
      test     = "StringEquals"
      variable = "aws:SourceAccount"
      values   = [local.account_id]
    }
  }
}

# Task role: what the parser itself may do. Only the parquet/ prefix of the
# data bucket: list it, write parts, delete a month's earlier output on rerun.
resource "aws_iam_role" "parse" {
  name                 = "zz-parse"
  path                 = "/zz/"
  description          = "Zugzwang month parse task: writes parquet/ in the data bucket (D45)."
  assume_role_policy   = data.aws_iam_policy_document.ecs_tasks_trust.json
  permissions_boundary = local.boundary_arn
}

data "aws_iam_policy_document" "parse" {
  statement {
    sid       = "ListParquet"
    actions   = ["s3:ListBucket"]
    resources = [local.data_arn]
    condition {
      test     = "StringLike"
      variable = "s3:prefix"
      values   = ["parquet/*"]
    }
  }

  # AbortMultipartUpload lets the uploader clean up a part it could not finish.
  statement {
    sid       = "WriteParquet"
    actions   = ["s3:PutObject", "s3:DeleteObject", "s3:AbortMultipartUpload"]
    resources = ["${local.data_arn}/parquet/*"]
  }
}

resource "aws_iam_role_policy" "parse" {
  name   = "zz-parse"
  role   = aws_iam_role.parse.id
  policy = data.aws_iam_policy_document.parse.json
}

# Execution role: what ECS does before the container starts: pull the image,
# create the log stream, read the two secrets.
resource "aws_iam_role" "parse_exec" {
  name                 = "zz-parse-exec"
  path                 = "/zz/"
  description          = "ECS agent for the month parse: image pull, logs, two SSM secrets (D45)."
  assume_role_policy   = data.aws_iam_policy_document.ecs_tasks_trust.json
  permissions_boundary = local.boundary_arn
}

data "aws_iam_policy_document" "parse_exec" {
  # GetAuthorizationToken has no resource-level permissions.
  statement {
    sid       = "EcrAuth"
    actions   = ["ecr:GetAuthorizationToken"]
    resources = ["*"]
  }

  statement {
    sid       = "EcrPull"
    actions   = ["ecr:BatchGetImage", "ecr:GetDownloadUrlForLayer", "ecr:BatchCheckLayerAvailability"]
    resources = [aws_ecr_repository.parser.arn]
  }

  statement {
    sid       = "Logs"
    actions   = ["logs:CreateLogStream", "logs:PutLogEvents"]
    resources = ["${local.logs_arn}:log-group:${local.parse_log_group}:log-stream:*"]
  }

  statement {
    sid       = "Secrets"
    actions   = ["ssm:GetParameters"]
    resources = [for p in aws_ssm_parameter.parse : p.arn]
  }
}

resource "aws_iam_role_policy" "parse_exec" {
  name   = "zz-parse-exec"
  role   = aws_iam_role.parse_exec.id
  policy = data.aws_iam_policy_document.parse_exec.json
}

# ---- Task definition ------------------------------------------------------------

resource "aws_ecs_task_definition" "parse" {
  family                   = "zz-parse"
  requires_compatibilities = ["FARGATE"]
  network_mode             = "awsvpc"
  cpu                      = "4096"
  memory                   = "8192"
  task_role_arn            = aws_iam_role.parse.arn
  execution_role_arn       = aws_iam_role.parse_exec.arn

  runtime_platform {
    operating_system_family = "LINUX"
    cpu_architecture        = "X86_64"
  }

  # The command comes from the run-month workflow (run-task overrides).
  container_definitions = jsonencode([
    {
      name      = "parser"
      image     = "${aws_ecr_repository.parser.repository_url}:${var.parser_image_tag}"
      essential = true
      secrets = [for name in local.parse_secrets : {
        name      = name
        valueFrom = aws_ssm_parameter.parse[name].arn
      }]
      environment = [{ name = "AWS_REGION", value = var.region }]
      logConfiguration = {
        logDriver = "awslogs"
        options = {
          awslogs-group         = aws_cloudwatch_log_group.parse.name
          awslogs-region        = var.region
          awslogs-stream-prefix = "parse"
        }
      }
    }
  ])

  lifecycle {
    # zz-apply may pass only roles under /zz/ to ecs-tasks.amazonaws.com
    # (infra/bootstrap, PassWorkloadRolesToServices). IAM checks PassRole only
    # when a task starts or the definition registers, so fail the plan here.
    precondition {
      condition = alltrue([
        for arn in [aws_iam_role.parse.arn, aws_iam_role.parse_exec.arn] :
        can(regex("^arn:[a-z-]+:iam::[0-9]{12}:role/zz/[A-Za-z0-9+=,.@_-]+$", arn))
      ])
      error_message = "Both parse roles must live under role/zz/, or zz-apply cannot pass them (D37)."
    }
  }
}
