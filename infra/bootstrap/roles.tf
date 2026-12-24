# CI roles (D37, D39). IAM roles and policies are free.
#
# zz-plan:  read-only; any workflow run in this repository may assume it
#           (pull requests run `terraform plan`).
# zz-apply: may change infra/main's resources; only a job running in the
#           GitHub environment aws-apply (required reviewer: Ryan) may assume it.

data "aws_caller_identity" "current" {}
data "aws_partition" "current" {}

locals {
  account_id   = data.aws_caller_identity.current.account_id
  partition    = data.aws_partition.current.partition
  oidc_host    = "token.actions.githubusercontent.com"
  workload_iam = "arn:${local.partition}:iam::${local.account_id}:role/zz/*"
}

# ---- zz-plan ----------------------------------------------------------------

data "aws_iam_policy_document" "plan_trust" {
  statement {
    actions = ["sts:AssumeRoleWithWebIdentity"]
    principals {
      type        = "Federated"
      identifiers = [aws_iam_openid_connect_provider.github.arn]
    }
    condition {
      test     = "StringEquals"
      variable = "${local.oidc_host}:aud"
      values   = ["sts.amazonaws.com"]
    }
    # Any ref, pull request or environment of this one repository.
    condition {
      test     = "StringLike"
      variable = "${local.oidc_host}:sub"
      values   = ["${var.github_subject_prefix}:*"]
    }
  }
}

resource "aws_iam_role" "plan" {
  name                 = "zz-plan"
  description          = "Read-only role for terraform plan in GitHub Actions (D39)."
  assume_role_policy   = data.aws_iam_policy_document.plan_trust.json
  max_session_duration = 3600
}

# AWS's managed read-only policy covers every resource type infra/main will
# refresh. It cannot write anything, including the state lock, so CI plans
# with -lock=false. It does not include kms:Decrypt, so it cannot read
# SecureString parameters.
resource "aws_iam_role_policy_attachment" "plan_read_only" {
  role       = aws_iam_role.plan.name
  policy_arn = "arn:${local.partition}:iam::aws:policy/ReadOnlyAccess"
}

# ---- zz-apply ---------------------------------------------------------------

data "aws_iam_policy_document" "apply_trust" {
  statement {
    actions = ["sts:AssumeRoleWithWebIdentity"]
    principals {
      type        = "Federated"
      identifiers = [aws_iam_openid_connect_provider.github.arn]
    }
    condition {
      test     = "StringEquals"
      variable = "${local.oidc_host}:aud"
      values   = ["sts.amazonaws.com"]
    }
    # Exact match: only jobs that declare `environment: aws-apply`, which
    # GitHub runs only after the environment's required reviewer approves.
    condition {
      test     = "StringEquals"
      variable = "${local.oidc_host}:sub"
      values   = ["${var.github_subject_prefix}:environment:${var.apply_environment}"]
    }
  }
}

resource "aws_iam_role" "apply" {
  name                 = "zz-apply"
  description          = "Applies infra/main from GitHub Actions after approval (D39)."
  assume_role_policy   = data.aws_iam_policy_document.apply_trust.json
  max_session_duration = 3600
}

# Every AWS service except IAM, Organizations and account settings. Later Z2
# and Z3 sessions add Glue, Lambda, ECS and EC2 without a new bootstrap run.
# It also covers CloudFront and VPC origins (with the service-linked role AWS
# makes for them), certificates, the zz-backup-* bucket, and zz-* SNS topics,
# alarms and schedules, so none of those has a statement below. The policy:
# https://docs.aws.amazon.com/aws-managed-policy/latest/reference/PowerUserAccess.html
resource "aws_iam_role_policy_attachment" "apply_power_user" {
  role       = aws_iam_role.apply.name
  policy_arn = "arn:${local.partition}:iam::aws:policy/PowerUserAccess"
}

# IAM for zz-apply, narrowed so CI cannot grant itself more than it has:
# it may read IAM, and may write only roles under the path /zz/, and only
# roles that carry the workload boundary below. It cannot touch zz-plan,
# zz-apply, the OIDC provider or the boundary (all outside /zz/ roles).
data "aws_iam_policy_document" "apply_iam" {
  statement {
    sid       = "ReadIam"
    actions   = ["iam:Get*", "iam:List*"]
    resources = ["*"]
  }

  statement {
    sid = "WriteWorkloadRolesWithBoundary"
    actions = [
      "iam:CreateRole",
      "iam:PutRolePolicy",
      "iam:DeleteRolePolicy",
      "iam:AttachRolePolicy",
      "iam:DetachRolePolicy",
      "iam:PutRolePermissionsBoundary",
    ]
    resources = [local.workload_iam]
    condition {
      test     = "StringEquals"
      variable = "iam:PermissionsBoundary"
      values   = [aws_iam_policy.workload_boundary.arn]
    }
  }

  statement {
    sid = "ManageWorkloadRoles"
    actions = [
      "iam:DeleteRole",
      "iam:UpdateRole",
      "iam:UpdateRoleDescription",
      "iam:UpdateAssumeRolePolicy",
      "iam:TagRole",
      "iam:UntagRole",
    ]
    resources = [local.workload_iam]
  }

  statement {
    sid       = "PassWorkloadRolesToServices"
    actions   = ["iam:PassRole"]
    resources = [local.workload_iam]
    condition {
      test     = "StringEquals"
      variable = "iam:PassedToService"
      # scheduler: a zz-* EventBridge schedule runs as a role under /zz/, for
      # example the one that starts the database backup.
      values = ["glue.amazonaws.com", "lambda.amazonaws.com", "ecs-tasks.amazonaws.com", "ec2.amazonaws.com", "scheduler.amazonaws.com"]
    }
  }

  # An EC2 host takes its role through an instance profile. Putting a role in a
  # profile also needs iam:PassRole on that role (the statement above), so only
  # roles under /zz/, which carry the boundary, can end up on a host.
  statement {
    sid = "ManageWorkloadInstanceProfiles"
    actions = [
      "iam:CreateInstanceProfile",
      "iam:DeleteInstanceProfile",
      "iam:TagInstanceProfile",
      "iam:UntagInstanceProfile",
      "iam:AddRoleToInstanceProfile",
      "iam:RemoveRoleFromInstanceProfile",
    ]
    resources = ["arn:${local.partition}:iam::${local.account_id}:instance-profile/zz/*"]
  }

  # PowerUserAccess allows s3:*; the state bucket must survive a bad apply.
  statement {
    sid    = "ProtectStateBucket"
    effect = "Deny"
    actions = [
      "s3:DeleteBucket",
      "s3:DeleteBucketPolicy",
      "s3:PutBucketPolicy",
      "s3:PutBucketVersioning",
      "s3:PutLifecycleConfiguration",
      "s3:DeleteObjectVersion",
    ]
    resources = [aws_s3_bucket.state.arn, "${aws_s3_bucket.state.arn}/*"]
  }
}

resource "aws_iam_role_policy" "apply_iam" {
  name   = "zz-apply-iam"
  role   = aws_iam_role.apply.id
  policy = data.aws_iam_policy_document.apply_iam.json
}

# ---- Workload permissions boundary --------------------------------------------

# The most any role created by CI (Glue job, Lambda, ECS tasks, EC2 host) can ever do,
# whatever policy CI attaches to it: data-plane services, and of IAM only
# handing a /zz/ role, which carries this boundary too, to an ECS task.
data "aws_iam_policy_document" "workload_boundary" {
  statement {
    sid = "WorkloadServices"
    actions = [
      "s3:*",
      "logs:*",
      "glue:*",
      "athena:*",
      "cloudwatch:PutMetricData",
      "ecr:GetAuthorizationToken",
      "ecr:BatchGetImage",
      "ecr:GetDownloadUrlForLayer",
      "ecr:BatchCheckLayerAvailability",
      "ec2:CreateNetworkInterface",
      "ec2:DeleteNetworkInterface",
      "ec2:Describe*",
      "lambda:InvokeFunction",
    ]
    resources = ["*"]
  }

  # D48: the ECS execution role reads the parse task's two secrets. Only
  # parameters under /zz/ in this account and region; never put or delete.
  statement {
    sid       = "ReadWorkloadParameters"
    actions   = ["ssm:GetParameters"]
    resources = ["arn:${local.partition}:ssm:${var.region}:${local.account_id}:parameter/zz/*"]
  }

  # The ECS agent on the live host (D7). From AmazonEC2ContainerServiceforEC2Role:
  # https://docs.aws.amazon.com/aws-managed-policy/latest/reference/AmazonEC2ContainerServiceforEC2Role.html
  # with ecs:Submit* written out. Its ECR, logs and ec2:DescribeTags actions are
  # in WorkloadServices. Left out: ecs:CreateCluster (Terraform owns the
  # cluster), ecs:TagResource and ecs:ListTagsForResource (the agent uses them
  # only for tag propagation and tags in task metadata, both off).
  statement {
    sid = "EcsAgentOnHost"
    actions = [
      "ecs:DiscoverPollEndpoint",
      "ecs:RegisterContainerInstance",
      "ecs:DeregisterContainerInstance",
      "ecs:UpdateContainerInstancesState",
      "ecs:Poll",
      "ecs:StartTelemetrySession",
      "ecs:SubmitAttachmentStateChanges",
      "ecs:SubmitContainerStateChange",
      "ecs:SubmitTaskStateChange",
    ]
    resources = ["*"]
  }

  # Session Manager's minimal instance permissions, without the optional KMS, S3
  # and log delivery. None of these reads a parameter (D48 stays the only way):
  # https://docs.aws.amazon.com/systems-manager/latest/userguide/getting-started-create-iam-instance-profile.html
  statement {
    sid = "SessionManagerOnHost"
    actions = [
      "ssm:UpdateInstanceInformation",
      "ssmmessages:CreateControlChannel",
      "ssmmessages:CreateDataChannel",
      "ssmmessages:OpenControlChannel",
      "ssmmessages:OpenDataChannel",
    ]
    resources = ["*"]
  }

  # A schedule's role starts the backup task: only zz-* tasks, only in cluster zz.
  statement {
    sid       = "ScheduleStartsTasks"
    actions   = ["ecs:RunTask"]
    resources = ["arn:${local.partition}:ecs:${var.region}:${local.account_id}:task-definition/zz-*:*"]
    condition {
      test     = "ArnEquals"
      variable = "ecs:cluster"
      values   = ["arn:${local.partition}:ecs:${var.region}:${local.account_id}:cluster/zz"]
    }
  }

  # ecs:RunTask needs this for the roles named in the task definition.
  statement {
    sid       = "SchedulePassesTaskRoles"
    actions   = ["iam:PassRole"]
    resources = [local.workload_iam]
    condition {
      test     = "StringEquals"
      variable = "iam:PassedToService"
      values   = ["ecs-tasks.amazonaws.com"]
    }
  }

  # A backup or a program on the live host reports a failure to the topic that
  # emails Ryan. Alarms need nothing here: they publish as CloudWatch.
  statement {
    sid       = "PublishAlerts"
    actions   = ["sns:Publish"]
    resources = ["arn:${local.partition}:sns:${var.region}:${local.account_id}:zz-*"]
  }

  statement {
    sid       = "NeverTouchState"
    effect    = "Deny"
    actions   = ["s3:*"]
    resources = [aws_s3_bucket.state.arn, "${aws_s3_bucket.state.arn}/*"]
  }
}

resource "aws_iam_policy" "workload_boundary" {
  name        = "zz-workload-boundary"
  path        = "/zz/"
  description = "Permissions boundary for every role infra/main creates (D37)."
  policy      = data.aws_iam_policy_document.workload_boundary.json
}
