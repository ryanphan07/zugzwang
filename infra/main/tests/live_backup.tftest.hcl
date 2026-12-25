# The daily backup (live_backup.tf). Mocked providers and plan
# only: no credentials, no AWS call, nothing created. Run: terraform test

mock_provider "aws" {
  override_during = plan

  mock_data "aws_availability_zones" {
    defaults = { names = ["us-east-2a", "us-east-2b"] }
  }
  mock_data "aws_iam_policy_document" {
    defaults = { json = "{}" }
  }
  mock_data "aws_caller_identity" {
    defaults = { account_id = "123456789012" }
  }
  mock_resource "aws_s3_bucket" {
    defaults = { arn = "arn:aws:s3:::zz-backup-123456789012" }
  }
  mock_data "aws_partition" {
    defaults = { partition = "aws" }
  }
  mock_resource "aws_iam_role" {
    defaults = { arn = "arn:aws:iam::123456789012:role/zz/mock" }
  }
  mock_resource "aws_ecs_cluster" {
    defaults = { arn = "arn:aws:ecs:us-east-2:123456789012:cluster/zz" }
  }
  mock_resource "aws_ecs_task_definition" {
    defaults = { arn = "arn:aws:ecs:us-east-2:123456789012:task-definition/mock:1" }
  }
  mock_resource "aws_ecr_repository" {
    defaults = {
      arn            = "arn:aws:ecr:us-east-2:123456789012:repository/mock"
      repository_url = "123456789012.dkr.ecr.us-east-2.amazonaws.com/mock"
    }
  }
  mock_resource "aws_ssm_parameter" {
    defaults = { arn = "arn:aws:ssm:us-east-2:123456789012:parameter/zz/mock" }
  }
  mock_resource "aws_instance" {
    defaults = {
      id          = "i-0mock"
      arn         = "arn:aws:ec2:us-east-2:123456789012:instance/i-0mock"
      private_ip  = "10.40.0.10"
      private_dns = "ip-10-40-0-10.us-east-2.compute.internal"
    }
  }
  mock_resource "aws_cloudfront_vpc_origin" {
    defaults = { id = "vo_mock" }
  }
  mock_resource "aws_cloudfront_distribution" {
    defaults = { domain_name = "d111111abcdef8.cloudfront.net" }
  }
  mock_resource "aws_vpc_security_group_ingress_rule" {
    defaults = { id = "sgr-in" }
  }
  mock_resource "aws_vpc_security_group_egress_rule" {
    defaults = { id = "sgr-out" }
  }
}

mock_provider "archive" {
  override_during = plan
}

variables {
  alarm_email      = "test@example.com"
  parser_image_tag = "1111111111111111111111111111111111111111"
  engine_image_tag = "0000000000000000000000000000000000000000"
  spark_image_tag  = "0000000000000000000000000000000000000000"
}

run "off_creates_nothing" {
  command = plan

  variables {
    live_host_enabled = false
  }

  assert {
    condition     = length(aws_s3_bucket.backup) == 0 && length(aws_s3_bucket_lifecycle_configuration.backup) == 0
    error_message = "No backup bucket while the switch is off."
  }
  assert {
    condition     = length(aws_scheduler_schedule.backup) == 0 && length(aws_ecs_task_definition.backup) == 0
    error_message = "No schedule and no task while the switch is off."
  }
  assert {
    condition     = length(aws_iam_role.live_backup) == 0 && length(aws_iam_role.backup_schedule) == 0
    error_message = "No backup role while the switch is off."
  }
}

run "on" {
  command = plan

  variables {
    live_host_enabled = true
  }

  # ---- Bucket

  assert {
    condition     = aws_s3_bucket.backup[0].bucket == "zz-backup-123456789012" && aws_s3_bucket.backup[0].force_destroy == false
    error_message = "The backup bucket is zz-backup-<account id> and Terraform never empties it."
  }
  assert {
    condition = (
      one(aws_s3_bucket_lifecycle_configuration.backup[0].rule).status == "Enabled" &&
      one(one(aws_s3_bucket_lifecycle_configuration.backup[0].rule).expiration).days == 7
    )
    error_message = "Every backup expires after 7 days; the About page says so."
  }
  assert {
    condition     = !strcontains(file("${path.module}/live_backup.tf"), "resource \"aws_s3_bucket_versioning\"")
    error_message = "A versioned bucket would keep expired backups."
  }
  assert {
    condition = (
      aws_s3_bucket_public_access_block.backup[0].block_public_acls && aws_s3_bucket_public_access_block.backup[0].block_public_policy &&
      aws_s3_bucket_public_access_block.backup[0].ignore_public_acls && aws_s3_bucket_public_access_block.backup[0].restrict_public_buckets
    )
    error_message = "All four public access blocks must be on."
  }
  assert {
    condition     = one(one(aws_s3_bucket_server_side_encryption_configuration.backup[0].rule).apply_server_side_encryption_by_default).sse_algorithm == "AES256"
    error_message = "Backups are encrypted."
  }

  # ---- Schedule

  assert {
    condition = (
      aws_scheduler_schedule.backup[0].schedule_expression == "cron(0 10 * * ? *)" &&
      aws_scheduler_schedule.backup[0].schedule_expression_timezone == "UTC"
    )
    error_message = "The backup runs daily at 10:00 UTC."
  }
  assert {
    condition = (
      one(aws_scheduler_schedule.backup[0].target).arn == aws_ecs_cluster.zz.arn &&
      one(one(aws_scheduler_schedule.backup[0].target).ecs_parameters).task_definition_arn == aws_ecs_task_definition.backup[0].arn &&
      one(one(aws_scheduler_schedule.backup[0].target).ecs_parameters).launch_type == "EC2"
    )
    error_message = "The schedule starts the backup task on the host."
  }

  # ---- Roles

  assert {
    condition = alltrue([for r in [aws_iam_role.live_backup[0], aws_iam_role.backup_schedule[0]] :
      r.path == "/zz/" && r.permissions_boundary == "arn:aws:iam::123456789012:policy/zz/zz-workload-boundary"
    ])
    error_message = "Both roles must be under /zz/ and carry the workload boundary."
  }
  assert {
    condition = (
      length(data.aws_iam_policy_document.live_backup[0].statement) == 1 &&
      toset(data.aws_iam_policy_document.live_backup[0].statement[0].actions) == toset(["s3:PutObject"]) &&
      toset(data.aws_iam_policy_document.live_backup[0].statement[0].resources) == toset(["arn:aws:s3:::zz-backup-123456789012/db/*"])
    )
    error_message = "The task role may only put objects under the backup bucket."
  }
  assert {
    condition     = toset(flatten([for s in data.aws_iam_policy_document.backup_schedule[0].statement : s.actions])) == toset(["ecs:RunTask", "iam:PassRole"])
    error_message = "The schedule's role only starts the task."
  }

  # ---- Task

  assert {
    condition = aws_ecs_task_definition.backup[0].network_mode == "host" && {
      for v in aws_ecs_task_definition.backup[0].volume : v.name => coalesce(v.host_path, "-")
    } == { backup = "-", metrics = "/data/metrics" }
    error_message = "The task reaches Postgres on 127.0.0.1 and keeps the dump on a volume of its own; only the time of the backup stays on the host."
  }
  assert {
    condition = [for c in jsondecode(aws_ecs_task_definition.backup[0].container_definitions) : c.name] == ["dump", "upload"] && (
      startswith(jsondecode(aws_ecs_task_definition.backup[0].container_definitions)[0].image, "postgres:17@sha256:") &&
      endswith(jsondecode(aws_ecs_task_definition.backup[0].container_definitions)[1].image, ":1111111111111111111111111111111111111111") &&
      jsondecode(aws_ecs_task_definition.backup[0].container_definitions)[1].dependsOn[0].condition == "SUCCESS"
    )
    error_message = "The postgres image dumps, then the zugzwang image uploads, only if the dump succeeded."
  }
  assert {
    condition = length(flatten([for c in jsondecode(aws_ecs_task_definition.backup[0].container_definitions) : [
      for e in c.environment : e.name if can(regex("PASSWORD|KEY|SALT", e.name))
    ]])) == 0
    error_message = "No password in a plain environment value."
  }
}
