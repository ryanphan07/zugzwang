# The live host (D7): one EC2 machine in the ECS cluster zz for Kafka, Postgres,
# monitoring and the Go services. Everything here is behind live_host_enabled,
# which is off, so this file creates nothing until it is switched on. What runs
# on the machine is in live_services.tf, and its public address in live_public.tf.
#
# Costs while on (docs/budget.md): the instance, two gp3 volumes, one public
# IPv4 address and logs. The switch stays off until those rows are there.
#
# Needs infra/bootstrap applied first (its README, "Before the live host").

variable "live_host_enabled" {
  description = "Create the live EC2 host, its disks, role and security group (D7). Setting it true starts hourly costs: the instance, a public IPv4 address and two EBS volumes. docs/budget.md must list them first."
  type        = bool
  default     = false
}

output "live_host_instance_id" {
  description = "Instance ID for `aws ssm start-session --target`; null while live_host_enabled is false."
  value       = one(aws_instance.live[*].id)
}

locals {
  live_log_group = "/zz/live"
}

# ---- Network ------------------------------------------------------------------

# In: only CloudFront, to the site's port (live_public.tf). A shell comes through
# Session Manager, which the host dials out to. HTTPS out covers Lichess, ECR,
# ECS, SSM and Logs. Security groups do not filter the VPC's own DNS and time
# servers, so those need no rule.
#
# The rules are resources of their own because the one for CloudFront needs the
# host to exist first.
resource "aws_security_group" "live" {
  count = var.live_host_enabled ? 1 : 0

  name        = "zz-live"
  description = "Live host: HTTPS out, the site from CloudFront in (D7)."
  vpc_id      = aws_vpc.main.id

  tags = { Name = "zz-live" }
}

resource "aws_vpc_security_group_egress_rule" "live_https" {
  count = var.live_host_enabled ? 1 : 0

  security_group_id = aws_security_group.live[0].id
  description       = "HTTPS to Lichess and AWS APIs"
  ip_protocol       = "tcp"
  from_port         = 443
  to_port           = 443
  cidr_ipv4         = "0.0.0.0/0"
}

# Removes any rule that someone added by hand.
resource "aws_vpc_security_group_rules_exclusive" "live" {
  count = var.live_host_enabled ? 1 : 0

  security_group_id = aws_security_group.live[0].id
  ingress_rule_ids  = [aws_vpc_security_group_ingress_rule.live_site[0].id]
  egress_rule_ids   = [aws_vpc_security_group_egress_rule.live_https[0].id]
}

# ---- Role ---------------------------------------------------------------------

data "aws_iam_policy_document" "live_host_trust" {
  count = var.live_host_enabled ? 1 : 0

  statement {
    actions = ["sts:AssumeRole"]
    principals {
      type        = "Service"
      identifiers = ["ec2.amazonaws.com"]
    }
  }
}

resource "aws_iam_role" "live_host" {
  count = var.live_host_enabled ? 1 : 0

  name                 = "zz-live-host"
  path                 = "/zz/"
  description          = "Live EC2 host: ECS agent, image pulls, logs, Session Manager (D7)."
  assume_role_policy   = data.aws_iam_policy_document.live_host_trust[0].json
  permissions_boundary = local.boundary_arn
}

# What the machine needs, not what the services need: ECS starts those with
# zz-live-exec (live_services.tf). The sources of both action lists are in infra/bootstrap/roles.tf.
data "aws_iam_policy_document" "live_host" {
  count = var.live_host_enabled ? 1 : 0

  # Neither action supports resource-level permissions.
  statement {
    sid       = "AgentAndEcrLogin"
    actions   = ["ecs:DiscoverPollEndpoint", "ecr:GetAuthorizationToken"]
    resources = ["*"]
  }

  statement {
    sid = "JoinCluster"
    actions = [
      "ecs:RegisterContainerInstance",
      "ecs:DeregisterContainerInstance",
      "ecs:SubmitAttachmentStateChanges",
      "ecs:SubmitContainerStateChange",
      "ecs:SubmitTaskStateChange",
    ]
    resources = [aws_ecs_cluster.zz.arn]
  }

  statement {
    sid = "RunTasks"
    actions = [
      "ecs:Poll",
      "ecs:StartTelemetrySession",
      "ecs:UpdateContainerInstancesState",
    ]
    resources = ["arn:${local.partition}:ecs:${var.region}:${local.account_id}:container-instance/${aws_ecs_cluster.zz.name}/*"]
  }

  statement {
    sid       = "EcrPull"
    actions   = ["ecr:BatchGetImage", "ecr:GetDownloadUrlForLayer", "ecr:BatchCheckLayerAvailability"]
    resources = ["arn:${local.partition}:ecr:${var.region}:${local.account_id}:repository/zz-*"]
  }

  statement {
    sid       = "Logs"
    actions   = ["logs:CreateLogStream", "logs:PutLogEvents"]
    resources = ["${local.logs_arn}:log-group:${local.live_log_group}:log-stream:*"]
  }

  # AWS lists these with no narrower resource for Session Manager.
  statement {
    sid = "SessionManager"
    actions = [
      "ssm:UpdateInstanceInformation",
      "ssmmessages:CreateControlChannel",
      "ssmmessages:CreateDataChannel",
      "ssmmessages:OpenControlChannel",
      "ssmmessages:OpenDataChannel",
    ]
    resources = ["*"]
  }
}

resource "aws_iam_role_policy" "live_host" {
  count = var.live_host_enabled ? 1 : 0

  name   = "zz-live-host"
  role   = aws_iam_role.live_host[0].id
  policy = data.aws_iam_policy_document.live_host[0].json
}

resource "aws_iam_instance_profile" "live_host" {
  count = var.live_host_enabled ? 1 : 0

  name = "zz-live-host"
  path = "/zz/"
  role = aws_iam_role.live_host[0].name
}

# ---- Machine --------------------------------------------------------------------

# AWS's current ECS-optimized Amazon Linux 2023 image for x86_64 (arm64 has its
# own path):
# https://docs.aws.amazon.com/AmazonECS/latest/developerguide/retrieve-ecs-optimized_AMI.html
data "aws_ssm_parameter" "ecs_ami" {
  count = var.live_host_enabled ? 1 : 0

  name = "/aws/service/ecs/optimized-ami/amazon-linux-2023/recommended/image_id"
}

resource "aws_instance" "live" {
  count = var.live_host_enabled ? 1 : 0

  ami                         = data.aws_ssm_parameter.ecs_ami[0].insecure_value
  instance_type               = "t3.small"
  subnet_id                   = aws_subnet.public[0].id
  associate_public_ip_address = true
  vpc_security_group_ids      = [aws_security_group.live[0].id]
  iam_instance_profile        = aws_iam_instance_profile.live_host[0].name
  disable_api_termination     = false

  # T3 defaults to unlimited, which bills for CPU above the baseline.
  credit_specification {
    cpu_credits = "standard"
  }

  # IMDSv2 only. One hop keeps a container behind Docker's bridge from the
  # host's credentials. It does not stop the live services: they are on the
  # host's network (live_services.tf), so a program taken over in one of them
  # could use the role above: pull zz images, write to /zz/live and act as this
  # host's ECS agent, which receives the credentials of zz-live-exec.
  metadata_options {
    http_endpoint               = "enabled"
    http_tokens                 = "required"
    http_put_response_hop_limit = 1
  }

  # 30 GB is the size the image ships with; it cannot be smaller.
  root_block_device {
    volume_type = "gp3"
    volume_size = 30
    encrypted   = true
  }

  # cloud-init runs this on a machine's first boot only, so a changed script
  # needs a new machine to take effect. The data volume stays.
  user_data_replace_on_change = true
  user_data = templatefile("${path.module}/live_host.sh.tftpl", {
    volume_id = aws_ebs_volume.live_data[0].id
    cluster   = aws_ecs_cluster.zz.name
  })

  tags = { Name = "zz-live" }

  lifecycle {
    # AWS moves the parameter to a new image often; without this, any merge
    # could replace the host. To take a new image: terraform's -replace.
    ignore_changes = [ami]
  }

  # The agent registers and Session Manager connects in the first minutes, so
  # the permissions and the way out must exist before the machine boots.
  depends_on = [
    aws_iam_role_policy.live_host,
    aws_route_table_association.public,
    aws_vpc_security_group_egress_rule.live_https,
  ]
}

# ---- Data disk --------------------------------------------------------------------

# Postgres and Kafka data. Its own volume, so replacing the machine keeps it.
resource "aws_ebs_volume" "live_data" {
  count = var.live_host_enabled ? 1 : 0

  availability_zone = aws_subnet.public[0].availability_zone
  type              = "gp3"
  size              = 20
  encrypted         = true
  final_snapshot    = true

  tags = { Name = "zz-live-data" }
}

resource "aws_volume_attachment" "live_data" {
  count = var.live_host_enabled ? 1 : 0

  # Required by the API; the kernel names the disk differently, which is why
  # the user data looks it up by volume ID.
  device_name = "/dev/sdf"
  volume_id   = aws_ebs_volume.live_data[0].id
  instance_id = aws_instance.live[0].id

  # Shut the machine down before pulling the disk, so Postgres and the
  # filesystem close cleanly when the host is replaced.
  stop_instance_before_detaching = true
}

# ---- Logs -----------------------------------------------------------------------

resource "aws_cloudwatch_log_group" "live" {
  count = var.live_host_enabled ? 1 : 0

  name              = local.live_log_group
  retention_in_days = 14
}
