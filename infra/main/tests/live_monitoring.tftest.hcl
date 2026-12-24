# The live host's monitoring (live_monitoring.tf). Mocked providers and plan only:
# no credentials, no AWS call, nothing created. Run: terraform test
#
# override_during = plan gives computed values their mock at plan time, so the
# container definitions are known and can be read here.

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
  mock_data "aws_partition" {
    defaults = { partition = "aws" }
  }
  mock_resource "aws_iam_role" {
    defaults = { arn = "arn:aws:iam::123456789012:role/zz/mock" }
  }
  mock_resource "aws_instance" {
    defaults = { id = "i-0mock", arn = "arn:aws:ec2:us-east-2:123456789012:instance/i-0mock", private_ip = "10.40.0.10" }
  }
  mock_resource "aws_cloudfront_vpc_origin" {
    defaults = { id = "vo_mock" }
  }
  mock_resource "aws_cloudfront_distribution" {
    defaults = { domain_name = "d111111abcdef8.cloudfront.net" }
  }
  mock_resource "aws_ecs_cluster" {
    defaults = { arn = "arn:aws:ecs:us-east-2:123456789012:cluster/zz" }
  }
  mock_resource "aws_ecs_task_definition" {
    defaults = { arn = "arn:aws:ecs:us-east-2:123456789012:task-definition/mock:1" }
  }
  mock_resource "aws_sns_topic" {
    defaults = { arn = "arn:aws:sns:us-east-2:123456789012:zz-live-alarms" }
  }
  mock_resource "aws_ecr_repository" {
    defaults = {
      arn            = "arn:aws:ecr:us-east-2:123456789012:repository/mock"
      repository_url = "123456789012.dkr.ecr.us-east-2.amazonaws.com/mock"
    }
  }
}

mock_provider "archive" {
  override_during = plan
}

# One ARN per secret, so a test can tell them apart.
override_resource {
  override_during = plan
  target          = aws_ssm_parameter.live["ZZ_TOKEN_KEY"]
  values          = { arn = "arn:aws:ssm:us-east-2:123456789012:parameter/zz/ZZ_TOKEN_KEY" }
}
override_resource {
  override_during = plan
  target          = aws_ssm_parameter.live["ZZ_POSTGRES_PASSWORD"]
  values          = { arn = "arn:aws:ssm:us-east-2:123456789012:parameter/zz/ZZ_POSTGRES_PASSWORD" }
}
override_resource {
  override_during = plan
  target          = aws_ssm_parameter.parse["ZZ_PLAYER_SALT"]
  values          = { arn = "arn:aws:ssm:us-east-2:123456789012:parameter/zz/ZZ_PLAYER_SALT" }
}
override_resource {
  override_during = plan
  target          = aws_ssm_parameter.parse["ZZ_CONTACT_EMAIL"]
  values          = { arn = "arn:aws:ssm:us-east-2:123456789012:parameter/zz/ZZ_CONTACT_EMAIL" }
}

variables {
  alarm_email      = "test@example.com"
  parser_image_tag = "1111111111111111111111111111111111111111"
  engine_image_tag = "0000000000000000000000000000000000000000"
  spark_image_tag  = "0000000000000000000000000000000000000000"
}

# live_host_enabled is not set here, so this also tests its default.
run "off_creates_nothing" {
  command = plan

  assert {
    condition     = length(aws_ecs_service.monitoring) == 0 && length(aws_ecs_task_definition.monitoring) == 0
    error_message = "No monitoring service or task while the switch is off."
  }
  assert {
    condition     = length(aws_sns_topic.alarms) == 0 && length(aws_sns_topic_subscription.alarms_email) == 0 && length(aws_cloudwatch_metric_alarm.live_host) == 0
    error_message = "No topic, subscription or alarm while the switch is off."
  }
  assert {
    condition     = length(aws_iam_role.live_alerts) == 0 && length(aws_iam_role_policy.live_alerts) == 0
    error_message = "No alert role while the switch is off."
  }
}

run "on" {
  command = plan

  variables {
    live_host_enabled = true
  }

  # ---- Services and memory

  assert {
    condition     = toset([for s in aws_ecs_service.monitoring : s.name]) == toset(["zz-live-prometheus", "zz-live-grafana", "zz-live-alertmanager", "zz-live-node-exporter"])
    error_message = "There must be exactly these four monitoring services."
  }
  assert {
    condition = alltrue([for s in aws_ecs_service.monitoring :
      s.desired_count == 1 && s.deployment_minimum_healthy_percent == 0 && s.deployment_maximum_percent == 100 && s.launch_type == "EC2"
    ])
    error_message = "Two copies of a service must never run side by side."
  }
  assert {
    condition = {
      for c in flatten([for t in aws_ecs_task_definition.monitoring : jsondecode(t.container_definitions)]) :
      c.name => [c.memoryReservation, c.memory]
      } == {
      prometheus-owner = [16, 32], prometheus = [128, 256], grafana = [96, 192], alertmanager = [32, 48],
      textfile-owner   = [16, 32], node-exporter = [16, 32]
    }
    error_message = "The memory limits are the agreed ones."
  }
  assert {
    condition = sum(concat(
      [for c in flatten([for t in aws_ecs_task_definition.live : jsondecode(t.container_definitions)]) : c.memoryReservation],
      [for c in flatten([for t in aws_ecs_task_definition.monitoring : jsondecode(t.container_definitions)]) : c.memoryReservation],
      [for c in jsondecode(aws_ecs_task_definition.backup[0].container_definitions) : c.memoryReservation],
    )) < 1500
    error_message = "All soft limits on the host, the daily backup included, must stay under 1500 MiB."
  }
  assert {
    condition     = alltrue([for t in aws_ecs_task_definition.monitoring : length(t.container_definitions) < 60000])
    error_message = "A task definition may be 64 KiB; the files in monitoring/ travel in it."
  }
  assert {
    condition = alltrue([for c in flatten([for t in aws_ecs_task_definition.monitoring : jsondecode(t.container_definitions)]) :
      can(regex("^(prom|grafana)/[a-z-]+:v?[0-9.]+@sha256:[0-9a-f]{64}$", c.image))
    ])
    error_message = "Every image is pinned by digest."
  }

  # ---- 127.0.0.1 only

  assert {
    condition     = alltrue([for t in aws_ecs_task_definition.monitoring : t.network_mode == "host"])
    error_message = "Every task is on the host's network."
  }
  assert {
    condition     = strcontains(jsondecode(aws_ecs_task_definition.monitoring["prometheus"].container_definitions)[1].command[0], "--web.listen-address=127.0.0.1:9090")
    error_message = "Prometheus must listen on 127.0.0.1 only."
  }
  assert {
    condition = one([
      for e in jsondecode(aws_ecs_task_definition.monitoring["grafana"].container_definitions)[0].environment : e.value if e.name == "GF_SERVER_HTTP_ADDR"
    ]) == "127.0.0.1"
    error_message = "Grafana must listen on 127.0.0.1 only."
  }
  assert {
    condition = (
      strcontains(jsondecode(aws_ecs_task_definition.monitoring["alertmanager"].container_definitions)[0].command[0], "--web.listen-address=127.0.0.1:9095") &&
      strcontains(jsondecode(aws_ecs_task_definition.monitoring["alertmanager"].container_definitions)[0].command[0], "--cluster.listen-address=\n")
    )
    error_message = "Alertmanager must listen on 127.0.0.1 only, with its cluster port off."
  }
  assert {
    condition     = contains(jsondecode(aws_ecs_task_definition.monitoring["node-exporter"].container_definitions)[1].command, "--web.listen-address=127.0.0.1:9100")
    error_message = "node_exporter must listen on 127.0.0.1 only."
  }
  assert {
    condition = (
      contains(jsondecode(aws_ecs_task_definition.live["site"].container_definitions)[0].command, "9102") &&
      contains(jsondecode(aws_ecs_task_definition.live["site"].container_definitions)[0].command, "-metrics-port") &&
      alltrue([for p in ["127.0.0.1:9100", "127.0.0.1:9101", "127.0.0.1:9102", "127.0.0.1:9095"] :
        strcontains(file("${path.module}/../../monitoring/prometheus.yml"), p)
      ])
    )
    error_message = "Prometheus must scrape the ports the programs are given."
  }

  # ---- Grafana

  assert {
    condition = {
      for e in jsondecode(aws_ecs_task_definition.monitoring["grafana"].container_definitions)[0].environment : e.name => e.value
      if startswith(e.name, "GF_AUTH_") || e.name == "GF_SECURITY_DISABLE_INITIAL_ADMIN_CREATION"
      } == {
      GF_AUTH_ANONYMOUS_ENABLED                  = "true"
      GF_AUTH_ANONYMOUS_ORG_ROLE                 = "Viewer"
      GF_AUTH_DISABLE_LOGIN_FORM                 = "true"
      GF_AUTH_BASIC_ENABLED                      = "false"
      GF_SECURITY_DISABLE_INITIAL_ADMIN_CREATION = "true"
    }
    error_message = "Grafana lets visitors read, and has no login and no admin account."
  }
  assert {
    condition = one([
      for e in jsondecode(aws_ecs_task_definition.monitoring["grafana"].container_definitions)[0].environment : e.value if e.name == "ZZ_DASHBOARD_JSON"
    ]) == file("${path.module}/../../monitoring/dashboard.json")
    error_message = "Grafana gets the dashboard of monitoring/."
  }

  # ---- Data

  assert {
    condition     = [for v in aws_ecs_task_definition.monitoring["prometheus"].volume : v.host_path] == ["/data/prometheus"]
    error_message = "Prometheus keeps its data on the data disk."
  }
  assert {
    condition     = strcontains(jsondecode(aws_ecs_task_definition.monitoring["prometheus"].container_definitions)[1].command[0], "--storage.tsdb.retention.time=7d --storage.tsdb.retention.size=850MB")
    error_message = "Seven days, and under 1 GB."
  }
  assert {
    condition = {
      for v in aws_ecs_task_definition.monitoring["node-exporter"].volume : v.name => v.host_path
      } == {
      data = "/data/.disk-probe", root = "/var/lib/zz-disk-probe", textfile = "/data/metrics"
    }
    error_message = "node_exporter sees two empty directories and the backup's time, no other file of the host."
  }
  assert {
    condition     = alltrue([for m in jsondecode(aws_ecs_task_definition.monitoring["node-exporter"].container_definitions)[1].mountPoints : m.readOnly])
    error_message = "node_exporter reads only."
  }
  assert {
    condition = one([
      for e in jsondecode(aws_ecs_task_definition.backup[0].container_definitions)[1].environment : e.value if e.name == "ZZ_BACKUP_METRICS_DIR"
    ]) == "/metrics" && contains([for m in jsondecode(aws_ecs_task_definition.backup[0].container_definitions)[1].mountPoints : m.containerPath], "/metrics")
    error_message = "The upload must record its success where node_exporter reads it."
  }

  # ---- Email

  assert {
    condition     = [for t in aws_ecs_task_definition.monitoring : t.family if t.task_role_arn != null] == ["zz-live-alertmanager"]
    error_message = "Only Alertmanager has a task role."
  }
  assert {
    condition     = aws_iam_role.live_alerts[0].permissions_boundary == "arn:aws:iam::123456789012:policy/zz/zz-workload-boundary" && aws_iam_role.live_alerts[0].path == "/zz/"
    error_message = "The alert role must be under /zz/ and carry the workload boundary."
  }
  assert {
    condition = (
      length(data.aws_iam_policy_document.live_alerts[0].statement) == 1 &&
      toset(data.aws_iam_policy_document.live_alerts[0].statement[0].actions) == toset(["sns:Publish"]) &&
      toset(data.aws_iam_policy_document.live_alerts[0].statement[0].resources) == toset(["arn:aws:sns:us-east-2:123456789012:zz-live-alarms"])
    )
    error_message = "The alert role may only publish to the one topic."
  }
  assert {
    condition = strcontains(one([
      for e in jsondecode(aws_ecs_task_definition.monitoring["alertmanager"].container_definitions)[0].environment : e.value
    ]), "topic_arn: arn:aws:sns:us-east-2:123456789012:zz-live-alarms")
    error_message = "Alertmanager must publish to the topic."
  }
  assert {
    condition = (
      aws_sns_topic.alarms[0].name == "zz-live-alarms" && length(aws_sns_topic_subscription.alarms_email) == 1 &&
      aws_sns_topic_subscription.alarms_email[0].protocol == "email" && aws_sns_topic_subscription.alarms_email[0].endpoint == var.alarm_email
    )
    error_message = "One email subscription, to the address of the budget alarms."
  }
  assert {
    condition = (
      aws_cloudwatch_metric_alarm.live_host[0].namespace == "AWS/EC2" &&
      aws_cloudwatch_metric_alarm.live_host[0].metric_name == "StatusCheckFailed" &&
      aws_cloudwatch_metric_alarm.live_host[0].dimensions.InstanceId == aws_instance.live[0].id &&
      aws_cloudwatch_metric_alarm.live_host[0].treat_missing_data == "breaching" &&
      toset(aws_cloudwatch_metric_alarm.live_host[0].alarm_actions) == toset([aws_sns_topic.alarms[0].arn])
    )
    error_message = "A host that fails its status check or says nothing must send to the topic."
  }
}
