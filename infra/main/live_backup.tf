# The live database's daily backup: a bucket, one ECS task on the host and the
# schedule that starts it. The task's first container dumps Postgres
# (internal/backup/dump.sh) onto a volume of the task, the second uploads the
# files (`zugzwang backup-upload`) and exits. Restoring: scripts/restore.sh.
# All of it is behind live_host_enabled.
#
# Nearly everything in the database belongs to a player, so a copy keeps a
# deleted player's data until it expires. The About page says for how long:
# change both together.
#
# Costs (docs/budget.md): S3 storage and requests for seven or eight small
# dumps; the schedule and the task are free. The logs go to /zz/live.

locals {
  # The postgres image runs as root and hands the files to the user of the
  # zugzwang image (distroless "nonroot"), which uploads and removes them.
  backup_uid = "65532:65532"

  backup_containers = [
    {
      name       = "dump"
      image      = local.live_tasks.postgres.containers[0].image
      essential  = false
      user       = "0"
      entryPoint = ["sh", "-c"]
      command    = [file("${path.module}/../../internal/backup/dump.sh")]
      environment = [
        local.live_go_environment[0], # ZZ_DATABASE_URL
        { name = "ZZ_CHECKSUM_SQL", value = file("${path.module}/../../internal/backup/checksum.sql") },
        { name = "ZZ_BACKUP_DIR", value = "/backup" },
        { name = "ZZ_BACKUP_OWNER", value = local.backup_uid },
      ]
      secrets           = [{ name = "PGPASSWORD", valueFrom = local.live_secret_arns.password }]
      mountPoints       = [{ sourceVolume = "backup", containerPath = "/backup", readOnly = false }]
      memoryReservation = 64
      memory            = 256
    },
    {
      name      = "upload"
      image     = local.live_zugzwang_image
      essential = true
      command   = ["backup-upload"]
      dependsOn = [{ containerName = "dump", condition = "SUCCESS" }]
      environment = [
        { name = "ZZ_BACKUP_DIR", value = "/backup" },
        { name = "ZZ_BACKUP_BUCKET", value = join("", aws_s3_bucket.backup[*].bucket) },
        # For the alarm on a missing backup (live_monitoring.tf).
        { name = "ZZ_BACKUP_METRICS_DIR", value = "/metrics" },
        { name = "AWS_REGION", value = var.region },
        { name = "GOMEMLIMIT", value = "100MiB" },
      ]
      mountPoints = [
        { sourceVolume = "backup", containerPath = "/backup", readOnly = false },
        { sourceVolume = "metrics", containerPath = "/metrics", readOnly = false },
      ]
      memoryReservation = 64
      memory            = 128
    },
  ]
}

# ---- Bucket -------------------------------------------------------------------

# Its own bucket, not versioned: the data bucket is versioned, so a deleted or
# expired object would live on there. force_destroy stays false, so turning the
# switch off cannot delete backups that are still in it.
resource "aws_s3_bucket" "backup" {
  count = var.live_host_enabled ? 1 : 0

  bucket        = "zz-backup-${local.account_id}"
  force_destroy = false
}

resource "aws_s3_bucket_server_side_encryption_configuration" "backup" {
  count = var.live_host_enabled ? 1 : 0

  bucket = aws_s3_bucket.backup[0].id
  rule {
    apply_server_side_encryption_by_default {
      sse_algorithm = "AES256"
    }
  }
}

resource "aws_s3_bucket_public_access_block" "backup" {
  count = var.live_host_enabled ? 1 : 0

  bucket                  = aws_s3_bucket.backup[0].id
  block_public_acls       = true
  block_public_policy     = true
  ignore_public_acls      = true
  restrict_public_buckets = true
}

resource "aws_s3_bucket_ownership_controls" "backup" {
  count = var.live_host_enabled ? 1 : 0

  bucket = aws_s3_bucket.backup[0].id
  rule {
    object_ownership = "BucketOwnerEnforced"
  }
}

data "aws_iam_policy_document" "backup_tls_only" {
  count = var.live_host_enabled ? 1 : 0

  statement {
    sid       = "DenyInsecureTransport"
    effect    = "Deny"
    actions   = ["s3:*"]
    resources = [aws_s3_bucket.backup[0].arn, "${aws_s3_bucket.backup[0].arn}/*"]
    principals {
      type        = "*"
      identifiers = ["*"]
    }
    condition {
      test     = "Bool"
      variable = "aws:SecureTransport"
      values   = ["false"]
    }
  }
}

resource "aws_s3_bucket_policy" "backup" {
  count = var.live_host_enabled ? 1 : 0

  bucket = aws_s3_bucket.backup[0].id
  policy = data.aws_iam_policy_document.backup_tls_only[0].json

  depends_on = [aws_s3_bucket_public_access_block.backup]
}

# S3 removes an object at the first midnight UTC after it is this old, so a copy
# made at 10:00 lives a little over seven days.
resource "aws_s3_bucket_lifecycle_configuration" "backup" {
  count = var.live_host_enabled ? 1 : 0

  bucket = aws_s3_bucket.backup[0].id

  rule {
    id     = "expire-backups"
    status = "Enabled"
    filter {}
    expiration {
      days = 7
    }
    abort_incomplete_multipart_upload {
      days_after_initiation = 1
    }
  }
}

# ---- Task ---------------------------------------------------------------------

# What the upload container may do: put objects, nothing else. It cannot read,
# list or delete a backup.
resource "aws_iam_role" "live_backup" {
  count = var.live_host_enabled ? 1 : 0

  name                 = "zz-live-backup"
  path                 = "/zz/"
  description          = "Backup task: puts dumps into zz-backup-*, nothing else."
  assume_role_policy   = data.aws_iam_policy_document.ecs_tasks_trust.json
  permissions_boundary = local.boundary_arn
}

data "aws_iam_policy_document" "live_backup" {
  count = var.live_host_enabled ? 1 : 0

  statement {
    sid       = "PutBackups"
    actions   = ["s3:PutObject"]
    resources = ["${aws_s3_bucket.backup[0].arn}/db/*"]
  }
}

resource "aws_iam_role_policy" "live_backup" {
  count = var.live_host_enabled ? 1 : 0

  name   = "zz-live-backup"
  role   = aws_iam_role.live_backup[0].id
  policy = data.aws_iam_policy_document.live_backup[0].json
}

# On the host's network like the services, to reach Postgres on 127.0.0.1. The
# execution role is theirs: the same images, log group and database password.
resource "aws_ecs_task_definition" "backup" {
  count = var.live_host_enabled ? 1 : 0

  family                   = "zz-live-backup"
  requires_compatibilities = ["EC2"]
  network_mode             = "host"
  execution_role_arn       = aws_iam_role.live_exec[0].arn
  task_role_arn            = aws_iam_role.live_backup[0].arn

  container_definitions = jsonencode([
    for c in local.backup_containers : merge(c, {
      logConfiguration = {
        logDriver = "awslogs"
        options = {
          awslogs-group         = aws_cloudwatch_log_group.live[0].name
          awslogs-region        = var.region
          awslogs-stream-prefix = "backup"
        }
      }
    })
  ])

  # Docker's own volume, gone with the stopped task.
  volume {
    name = "backup"
  }

  # Only the time of the last success goes here, for node_exporter.
  volume {
    name      = "metrics"
    host_path = local.backup_metrics_path
  }
}

# ---- Schedule -------------------------------------------------------------------

data "aws_iam_policy_document" "backup_schedule_trust" {
  count = var.live_host_enabled ? 1 : 0

  statement {
    actions = ["sts:AssumeRole"]
    principals {
      type        = "Service"
      identifiers = ["scheduler.amazonaws.com"]
    }
    condition {
      test     = "StringEquals"
      variable = "aws:SourceAccount"
      values   = [local.account_id]
    }
  }
}

resource "aws_iam_role" "backup_schedule" {
  count = var.live_host_enabled ? 1 : 0

  name                 = "zz-live-backup-schedule"
  path                 = "/zz/"
  description          = "EventBridge Scheduler: starts the backup task in cluster zz."
  assume_role_policy   = data.aws_iam_policy_document.backup_schedule_trust[0].json
  permissions_boundary = local.boundary_arn
}

data "aws_iam_policy_document" "backup_schedule" {
  count = var.live_host_enabled ? 1 : 0

  statement {
    sid       = "RunBackup"
    actions   = ["ecs:RunTask"]
    resources = [aws_ecs_task_definition.backup[0].arn]
    condition {
      test     = "ArnEquals"
      variable = "ecs:cluster"
      values   = [aws_ecs_cluster.zz.arn]
    }
  }

  statement {
    sid       = "PassTaskRoles"
    actions   = ["iam:PassRole"]
    resources = [aws_iam_role.live_exec[0].arn, aws_iam_role.live_backup[0].arn]
    condition {
      test     = "StringEquals"
      variable = "iam:PassedToService"
      values   = ["ecs-tasks.amazonaws.com"]
    }
  }
}

resource "aws_iam_role_policy" "backup_schedule" {
  count = var.live_host_enabled ? 1 : 0

  name   = "zz-live-backup-schedule"
  role   = aws_iam_role.backup_schedule[0].id
  policy = data.aws_iam_policy_document.backup_schedule[0].json
}

resource "aws_scheduler_schedule" "backup" {
  count = var.live_host_enabled ? 1 : 0

  name                         = "zz-live-backup"
  description                  = "Daily database backup of the live host."
  schedule_expression          = "cron(0 10 * * ? *)"
  schedule_expression_timezone = "UTC"

  flexible_time_window {
    mode = "OFF"
  }

  target {
    arn      = aws_ecs_cluster.zz.arn
    role_arn = aws_iam_role.backup_schedule[0].arn

    ecs_parameters {
      task_definition_arn = aws_ecs_task_definition.backup[0].arn
      launch_type         = "EC2"
      task_count          = 1
    }

    # A refused start (no memory, host away) is tried again for an hour. A task
    # that starts and then fails is not.
    retry_policy {
      maximum_event_age_in_seconds = 3600
      maximum_retry_attempts       = 5
    }
  }

  depends_on = [aws_iam_role_policy.backup_schedule, aws_iam_role_policy.live_backup]
}
