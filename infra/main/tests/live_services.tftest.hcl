# The live host's services (live_services.tf). Mocked providers and plan only:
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
    defaults = { arn = "arn:aws:ec2:us-east-2:123456789012:instance/i-0mock", private_ip = "10.40.0.10" }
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
run "off_by_default" {
  command = plan

  assert {
    condition     = length(aws_ecs_service.live) == 0 && length(aws_ecs_task_definition.live) == 0
    error_message = "No service and no task definition while the switch is off."
  }
  assert {
    condition     = length(aws_iam_role.live_exec) == 0 && length(aws_iam_role_policy.live_exec) == 0
    error_message = "No execution role while the switch is off."
  }
  assert {
    condition     = toset([for p in aws_ssm_parameter.live : p.name]) == toset(["/zz/ZZ_TOKEN_KEY", "/zz/ZZ_POSTGRES_PASSWORD"])
    error_message = "Both secrets must exist while the switch is off, so they can be set first."
  }
  assert {
    condition     = alltrue([for p in aws_ssm_parameter.live : p.type == "SecureString" && p.tier == "Standard"])
    error_message = "The secrets must be SecureString in the free standard tier."
  }
}

run "on" {
  command = plan

  variables {
    live_host_enabled = true
  }

  # ---- Services

  assert {
    condition     = toset([for s in aws_ecs_service.live : s.name]) == toset(["zz-live-postgres", "zz-live-kafka", "zz-live-site", "zz-live-tracker"])
    error_message = "There must be exactly four services."
  }
  assert {
    condition = alltrue([for s in aws_ecs_service.live :
      s.desired_count == 1 && s.deployment_minimum_healthy_percent == 0 && s.deployment_maximum_percent == 100
      && s.launch_type == "EC2" && s.availability_zone_rebalancing == "DISABLED"
    ])
    error_message = "Two copies of a service must never run side by side."
  }

  # ---- Tasks

  assert {
    condition     = alltrue([for t in aws_ecs_task_definition.live : t.network_mode == "host" && t.task_role_arn == null])
    error_message = "Every task uses host networking and has no task role."
  }
  assert {
    condition = alltrue(flatten([for t in aws_ecs_task_definition.live : [
      for c in jsondecode(t.container_definitions) : try(c.memoryReservation > 0 && c.memory > c.memoryReservation, false)
    ]]))
    error_message = "Every container needs a soft and a hard memory limit."
  }
  assert {
    condition = sum(flatten([for t in aws_ecs_task_definition.live : [
      for c in jsondecode(t.container_definitions) : c.memoryReservation
    ]])) <= 1100
    error_message = "The soft limits must leave room for monitoring on a 2 GB host."
  }
  assert {
    condition = length(flatten([for t in aws_ecs_task_definition.live : [
      for c in jsondecode(t.container_definitions) : [
        for e in try(c.environment, []) : e.name if can(regex("PASSWORD|KEY|SALT", e.name))
      ]
    ]])) == 0
    error_message = "A secret must come from SSM, not from a plain environment value."
  }
  assert {
    condition = alltrue(flatten([for t in aws_ecs_task_definition.live : [
      for c in jsondecode(t.container_definitions) : [
        for p in try(c.portMappings, []) : p.hostPort == p.containerPort
      ]
    ]]))
    error_message = "On the host network ECS accepts only a host port equal to the container port."
  }
  assert {
    condition = alltrue(flatten([for t in aws_ecs_task_definition.live : [
      for c in jsondecode(t.container_definitions) :
      endswith(c.image, ":1111111111111111111111111111111111111111") || can(regex("@sha256:[0-9a-f]{64}$", c.image))
    ]]))
    error_message = "Every image is pinned: ours by commit, the others by digest."
  }

  # ---- 127.0.0.1 only, except the site

  assert {
    condition     = strcontains(jsondecode(aws_ecs_task_definition.live["postgres"].container_definitions)[0].command[0], "-c listen_addresses=127.0.0.1")
    error_message = "Postgres must listen on 127.0.0.1 only."
  }
  assert {
    condition = one([
      for e in jsondecode(aws_ecs_task_definition.live["kafka"].container_definitions)[1].environment : e.value if e.name == "KAFKA_LISTENERS"
    ]) == "PLAINTEXT://127.0.0.1:9092,CONTROLLER://127.0.0.1:9093"
    error_message = "Both Kafka listeners must be on 127.0.0.1 only."
  }
  assert {
    condition = one([
      for e in jsondecode(aws_ecs_task_definition.live["kafka"].container_definitions)[1].environment : !strcontains(e.value, "jmxremote") if e.name == "KAFKA_JMX_OPTS"
    ])
    error_message = "KAFKA_JMX_OPTS must be set and must not turn on JMX, which listens on every address."
  }
  assert {
    condition = one([
      for e in jsondecode(aws_ecs_task_definition.live["site"].container_definitions)[0].environment : e.value if e.name == "ZZ_LISTEN"
    ]) == "10.40.0.10:8080"
    error_message = "The site must listen on the host's private address, where CloudFront reaches it."
  }
  assert {
    condition     = contains(jsondecode(aws_ecs_task_definition.live["tracker"].container_definitions)[0].command, "-metrics-port")
    error_message = "The tracker's metrics take a port only; the program binds it to 127.0.0.1 (D94)."
  }

  # ---- Data and secrets

  assert {
    condition = {
      for k, t in aws_ecs_task_definition.live : k => [for v in t.volume : v.host_path]
      } == {
      postgres = ["/data/postgres"], kafka = ["/data/kafka"], site = [], tracker = []
    }
    error_message = "Postgres and Kafka must keep their data on the data disk."
  }
  assert {
    condition = {
      for s in jsondecode(aws_ecs_task_definition.live["site"].container_definitions)[0].secrets : s.name => reverse(split("/", s.valueFrom))[0]
      } == {
      PGPASSWORD       = "ZZ_POSTGRES_PASSWORD"
      ZZ_CONTACT_EMAIL = "ZZ_CONTACT_EMAIL"
      ZZ_PLAYER_SALT   = "ZZ_PLAYER_SALT"
      ZZ_TOKEN_KEY     = "ZZ_TOKEN_KEY"
    }
    error_message = "The site must get each secret from its own parameter."
  }

  # ---- Execution role

  assert {
    condition     = aws_iam_role.live_exec[0].permissions_boundary == "arn:aws:iam::123456789012:policy/zz/zz-workload-boundary" && aws_iam_role.live_exec[0].path == "/zz/"
    error_message = "The execution role must be under /zz/ and carry the workload boundary."
  }
  assert {
    condition = toset(one([for s in data.aws_iam_policy_document.live_exec[0].statement : s.resources if s.sid == "Secrets"])) == toset([
      for n in ["ZZ_TOKEN_KEY", "ZZ_POSTGRES_PASSWORD", "ZZ_PLAYER_SALT", "ZZ_CONTACT_EMAIL"] : "arn:aws:ssm:us-east-2:123456789012:parameter/zz/${n}"
    ])
    error_message = "The execution role reads exactly the four secrets."
  }
}
