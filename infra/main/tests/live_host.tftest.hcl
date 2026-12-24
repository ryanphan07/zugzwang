# The live host's switch and settings (host.tf). Mocked providers and plan only:
# no credentials, no AWS call, nothing created. Run: terraform test

mock_provider "aws" {
  mock_data "aws_availability_zones" {
    defaults = { names = ["us-east-2a", "us-east-2b"] }
  }
  mock_data "aws_iam_policy_document" {
    defaults = { json = "{}" }
  }
  mock_data "aws_caller_identity" {
    defaults = { account_id = "123456789012" }
  }
  mock_data "aws_partition" {
    defaults = { partition = "aws" }
  }
}

mock_provider "archive" {}

variables {
  alarm_email      = "test@example.com"
  parser_image_tag = "0000000000000000000000000000000000000000"
  engine_image_tag = "0000000000000000000000000000000000000000"
  spark_image_tag  = "0000000000000000000000000000000000000000"
}

run "off_creates_nothing" {
  command = plan

  variables {
    live_host_enabled = false
  }

  assert {
    condition     = length(aws_instance.live) == 0
    error_message = "No instance while the switch is off."
  }
  assert {
    condition     = length(aws_ebs_volume.live_data) == 0 && length(aws_volume_attachment.live_data) == 0
    error_message = "No data volume or attachment while the switch is off."
  }
  assert {
    condition     = length(aws_iam_role.live_host) == 0 && length(aws_iam_role_policy.live_host) == 0 && length(aws_iam_instance_profile.live_host) == 0
    error_message = "No host role, policy or instance profile while the switch is off."
  }
  assert {
    condition     = length(aws_security_group.live) == 0 && length(aws_vpc_security_group_egress_rule.live_https) == 0 && length(aws_vpc_security_group_rules_exclusive.live) == 0
    error_message = "No security group and no rule while the switch is off."
  }
  assert {
    condition     = length(aws_cloudwatch_log_group.live) == 0
    error_message = "No log group while the switch is off."
  }
  assert {
    condition     = output.live_host_instance_id == null
    error_message = "The instance ID output is null while the switch is off."
  }
}

# live_host_enabled is not set here, so this also tests its default.
run "on" {
  command = plan

  assert {
    condition     = aws_instance.live[0].instance_type == "t3.small"
    error_message = "The host is a t3.small, which the free plan can launch."
  }
  assert {
    condition     = aws_instance.live[0].credit_specification[0].cpu_credits == "standard"
    error_message = "CPU credits must be standard; unlimited can bill extra."
  }
  assert {
    condition     = aws_instance.live[0].metadata_options[0].http_tokens == "required" && aws_instance.live[0].metadata_options[0].http_put_response_hop_limit == 1
    error_message = "IMDSv2 must be required, with a hop limit of 1."
  }
  assert {
    condition     = aws_instance.live[0].root_block_device[0].encrypted && aws_instance.live[0].root_block_device[0].volume_type == "gp3"
    error_message = "The root volume must be encrypted gp3."
  }

  # The one rule in is tested in live_public.tftest.hcl.
  assert {
    condition     = [for r in aws_vpc_security_group_egress_rule.live_https : [r.ip_protocol, tostring(r.from_port), tostring(r.to_port)]] == [["tcp", "443", "443"]]
    error_message = "The only egress rule is TCP 443."
  }

  assert {
    condition     = aws_ebs_volume.live_data[0].encrypted && aws_ebs_volume.live_data[0].type == "gp3" && aws_ebs_volume.live_data[0].size == 20
    error_message = "The data volume must be 20 GB of encrypted gp3."
  }
  assert {
    condition     = aws_ebs_volume.live_data[0].availability_zone == aws_subnet.public[0].availability_zone
    error_message = "The data volume must be in the host subnet's zone."
  }
  assert {
    condition     = aws_ebs_volume.live_data[0].final_snapshot
    error_message = "The data volume must take a final snapshot when deleted."
  }

  assert {
    condition     = aws_iam_role.live_host[0].permissions_boundary == "arn:aws:iam::123456789012:policy/zz/zz-workload-boundary"
    error_message = "The host role must carry the workload boundary."
  }
  assert {
    condition     = aws_iam_role.live_host[0].path == "/zz/" && aws_iam_instance_profile.live_host[0].path == "/zz/"
    error_message = "The host role and its instance profile must be under /zz/."
  }
}
