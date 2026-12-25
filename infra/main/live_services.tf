# What runs on the live host (host.tf): Postgres, Kafka, the site and the
# session tracker, each as its own ECS service with one task, so a crash or a
# deploy of one leaves the others running and ECS starts it again. All of it is
# behind live_host_enabled. Only the two secrets below exist while that is off,
# so that Ryan can set them before he turns it on.
#
# Every task is on the host's network. The site listens on the host's private
# address, where only CloudFront can reach it (live_public.tf). Every other
# program listens on 127.0.0.1 only, so no other machine can reach it. The cost
# of the host network is described at metadata_options in host.tf.
#
# Costs: none beyond the host's (standard SSM parameters and ECS on EC2 are
# free). The logs go to /zz/live, which is in the host's estimate.

variable "live_base_url" {
  description = "Origin the live site is opened at, with no path; cookies and the Lichess redirect are built from it. Empty, the normal case: live_domain once its certificate is issued, otherwise the distribution's own address."
  type        = string
  default     = ""

  validation {
    condition     = var.live_base_url == "" || can(regex("^https?://[^/?#]+$", var.live_base_url))
    error_message = "live_base_url must be empty or http(s)://host[:port] with no path, as ZZ_BASE_URL requires."
  }
}

# ---- Secrets ------------------------------------------------------------------

# Made like the two in ssm.tf: a write-only placeholder, never in state, never
# overwritten. The site refuses the placeholder as a token key, and Postgres's
# entry command below refuses it as a password.
resource "aws_ssm_parameter" "live" {
  for_each = toset(["ZZ_TOKEN_KEY", "ZZ_POSTGRES_PASSWORD"])

  name             = "/zz/${each.value}"
  description      = "Zugzwang live host secret, set by hand. Placeholder until then."
  type             = "SecureString"
  tier             = "Standard"
  value_wo         = "change-me"
  value_wo_version = 1
}

# ---- Tasks --------------------------------------------------------------------

locals {
  live_zugzwang_image = "${aws_ecr_repository.parser.repository_url}:${var.parser_image_tag}"
  live_kafka_image    = "apache/kafka:4.3.2@sha256:852a0d49fc4e656b022e7f23785411802c9a088c78a7c5e39f33969de9c227a7" # as in compose.yaml

  live_secret_arns = {
    contact_email = aws_ssm_parameter.parse["ZZ_CONTACT_EMAIL"].arn
    player_salt   = aws_ssm_parameter.parse["ZZ_PLAYER_SALT"].arn
    password      = aws_ssm_parameter.live["ZZ_POSTGRES_PASSWORD"].arn
    token_key     = aws_ssm_parameter.live["ZZ_TOKEN_KEY"].arn
  }

  # The site and the tracker. pgx reads the password from PGPASSWORD when the
  # URL has none, so the secret exists once and the URL can be plain text.
  live_go_environment = [
    { name = "ZZ_DATABASE_URL", value = "postgres://zugzwang@127.0.0.1:5432/zugzwang?sslmode=disable" },
    { name = "ZZ_KAFKA_BROKERS", value = "127.0.0.1:9092" },
  ]
  live_go_secrets = [
    { name = "PGPASSWORD", valueFrom = local.live_secret_arns.password },
    { name = "ZZ_PLAYER_SALT", valueFrom = local.live_secret_arns.player_salt },
  ]

  # One entry per service. In containers, memoryReservation is the soft limit
  # and memory the hard one, in MiB. The limits are starting values that nobody
  # has measured on the host. Monitoring's are in live_monitoring.tf.
  #
  # portMappings publish nothing on the host network. They make ECS reserve the
  # port until the old task has stopped, so a second copy cannot start on the
  # same data directory.
  live_tasks = {
    postgres = {
      volumes = { data = "/data/postgres" }
      containers = [{
        name      = "postgres"
        image     = "postgres:17@sha256:00bac32e99d4924150fa2a55aa5ae7ef0cea493b04f9484af55219ca20152a57"
        essential = true
        # The password is stored in the database when it is first created, so a
        # start with the placeholder must stop before that.
        entryPoint = ["sh", "-c"]
        command = [<<-EOT
          if [ "$POSTGRES_PASSWORD" = change-me ]; then
            echo "/zz/ZZ_POSTGRES_PASSWORD is still the placeholder; set it first" >&2
            exit 1
          fi
          exec docker-entrypoint.sh postgres -c listen_addresses=127.0.0.1
        EOT
        ]
        environment = [
          { name = "POSTGRES_USER", value = "zugzwang" },
          { name = "POSTGRES_DB", value = "zugzwang" },
          # A subdirectory, so Postgres owns it and the mount stays root's.
          { name = "PGDATA", value = "/var/lib/postgresql/data/pgdata" },
          # Otherwise the image trusts every connection from 127.0.0.1.
          { name = "POSTGRES_INITDB_ARGS", value = "--auth-host=scram-sha-256" },
        ]
        secrets           = [{ name = "POSTGRES_PASSWORD", valueFrom = local.live_secret_arns.password }]
        mountPoints       = [{ sourceVolume = "data", containerPath = "/var/lib/postgresql/data", readOnly = false }]
        portMappings      = [{ containerPort = 5432, hostPort = 5432, protocol = "tcp" }]
        memoryReservation = 256
        memory            = 512
        stopTimeout       = 60
        healthCheck = {
          command  = ["CMD", "pg_isready", "-U", "zugzwang", "-h", "127.0.0.1"]
          interval = 10
          timeout  = 5
          retries  = 3
          # Failures do not count during recovery from a crash.
          startPeriod = 300
        }
      }]
    }

    # One broker in KRaft mode (D4), set up as in compose.yaml.
    kafka = {
      volumes = { data = "/data/kafka" }
      containers = [
        {
          # /data/kafka is root's (live_host.sh.tftpl), and the Kafka image runs
          # as appuser, 1000. Unlike Postgres's, it does not take ownership.
          name              = "kafka-owner"
          image             = local.live_kafka_image
          essential         = false
          user              = "0"
          entryPoint        = ["chown"]
          command           = ["-R", "1000:1000", "/var/lib/kafka/data"]
          mountPoints       = [{ sourceVolume = "data", containerPath = "/var/lib/kafka/data", readOnly = false }]
          memoryReservation = 32
          memory            = 64
        },
        {
          name      = "kafka"
          image     = local.live_kafka_image
          essential = true
          dependsOn = [{ containerName = "kafka-owner", condition = "SUCCESS" }]
          environment = [
            { name = "KAFKA_NODE_ID", value = "1" },
            { name = "KAFKA_PROCESS_ROLES", value = "broker,controller" },
            { name = "KAFKA_LISTENERS", value = "PLAINTEXT://127.0.0.1:9092,CONTROLLER://127.0.0.1:9093" },
            { name = "KAFKA_ADVERTISED_LISTENERS", value = "PLAINTEXT://127.0.0.1:9092" },
            { name = "KAFKA_CONTROLLER_LISTENER_NAMES", value = "CONTROLLER" },
            { name = "KAFKA_LISTENER_SECURITY_PROTOCOL_MAP", value = "PLAINTEXT:PLAINTEXT,CONTROLLER:PLAINTEXT" },
            { name = "KAFKA_CONTROLLER_QUORUM_VOTERS", value = "1@127.0.0.1:9093" },
            { name = "KAFKA_LOG_DIRS", value = "/var/lib/kafka/data" },
            { name = "KAFKA_OFFSETS_TOPIC_REPLICATION_FACTOR", value = "1" },
            { name = "KAFKA_TRANSACTION_STATE_LOG_REPLICATION_FACTOR", value = "1" },
            { name = "KAFKA_TRANSACTION_STATE_LOG_MIN_ISR", value = "1" },
            { name = "KAFKA_AUTO_CREATE_TOPICS_ENABLE", value = "false" },
            { name = "KAFKA_GROUP_INITIAL_REBALANCE_DELAY_MS", value = "0" },
            { name = "KAFKA_HEAP_OPTS", value = "-Xms256m -Xmx384m" },
            # When this is empty the start script turns on Java's management agent,
            # which opens a random port on every address. This value leaves it off.
            { name = "KAFKA_JMX_OPTS", value = "-Djava.rmi.server.hostname=127.0.0.1" },
          ]
          mountPoints = [{ sourceVolume = "data", containerPath = "/var/lib/kafka/data", readOnly = false }]
          portMappings = [
            { containerPort = 9092, hostPort = 9092, protocol = "tcp" },
            { containerPort = 9093, hostPort = 9093, protocol = "tcp" },
          ]
          memoryReservation = 512
          memory            = 768
          stopTimeout       = 60
          healthCheck = {
            # The port opens only once the broker has left recovery.
            command     = ["CMD", "nc", "-z", "127.0.0.1", "9092"]
            interval    = 10
            timeout     = 5
            retries     = 3
            startPeriod = 300
          }
        },
      ]
    }

    # The site and the tracker exit when Postgres is not up yet, and ECS starts
    # them again. That is the start order; nothing waits.
    site = {
      volumes = {}
      containers = [{
        name      = "site"
        image     = local.live_zugzwang_image
        essential = true
        command   = ["serve", "-metrics-port", "9102"] # on 127.0.0.1 only; Prometheus scrapes it
        environment = concat(local.live_go_environment, [
          { name = "ZZ_LISTEN", value = "${join("", aws_instance.live[*].private_ip)}:${local.live_site_port}" },
          { name = "ZZ_BASE_URL", value = local.live_site_url },
          # True because the security group lets nothing else in.
          { name = "ZZ_BEHIND_CLOUDFRONT", value = "true" },
          { name = "ZZ_DATA_DIR", value = "/tmp/zugzwang" },
          { name = "GOMEMLIMIT", value = "300MiB" },
        ])
        secrets = concat(local.live_go_secrets, [
          { name = "ZZ_TOKEN_KEY", valueFrom = local.live_secret_arns.token_key },
          { name = "ZZ_CONTACT_EMAIL", valueFrom = local.live_secret_arns.contact_email },
        ])
        portMappings = [
          { containerPort = local.live_site_port, hostPort = local.live_site_port, protocol = "tcp" },
          { containerPort = 9102, hostPort = 9102, protocol = "tcp" },
        ]
        memoryReservation = 128
        memory            = 384
        stopTimeout       = 30
      }]
    }

    tracker = {
      volumes = {}
      containers = [{
        name              = "tracker"
        image             = local.live_zugzwang_image
        essential         = true
        command           = ["tracker", "-metrics-port", "9101"]
        environment       = concat(local.live_go_environment, [{ name = "GOMEMLIMIT", value = "200MiB" }])
        secrets           = local.live_go_secrets
        portMappings      = [{ containerPort = 9101, hostPort = 9101, protocol = "tcp" }]
        memoryReservation = 96
        memory            = 256
        stopTimeout       = 30
      }]
    }
  }

  live_services = toset(var.live_host_enabled ? keys(local.live_tasks) : [])
}

resource "aws_ecs_task_definition" "live" {
  for_each = local.live_services

  family                   = "zz-live-${each.key}"
  requires_compatibilities = ["EC2"]
  network_mode             = "host"
  execution_role_arn       = aws_iam_role.live_exec[0].arn
  # No task_role_arn: no container of these calls AWS.

  container_definitions = jsonencode([
    for c in local.live_tasks[each.key].containers : merge(c, {
      logConfiguration = {
        logDriver = "awslogs"
        options = {
          awslogs-group         = aws_cloudwatch_log_group.live[0].name
          awslogs-region        = var.region
          awslogs-stream-prefix = "live"
        }
      }
    })
  ])

  dynamic "volume" {
    for_each = local.live_tasks[each.key].volumes
    content {
      name      = volume.key
      host_path = volume.value
    }
  }

  lifecycle {
    # zz-apply may pass only roles under /zz/ to ECS tasks (D37).
    precondition {
      condition     = can(regex("^arn:[a-z-]+:iam::[0-9]{12}:role/zz/[A-Za-z0-9+=,.@_-]+$", aws_iam_role.live_exec[0].arn))
      error_message = "The live execution role must live under role/zz/, or zz-apply cannot pass it (D37)."
    }
  }
}

resource "aws_ecs_service" "live" {
  for_each = local.live_services

  name            = "zz-live-${each.key}"
  cluster         = aws_ecs_cluster.zz.arn
  task_definition = aws_ecs_task_definition.live[each.key].arn
  launch_type     = "EC2"
  desired_count   = 1

  # Stop the old copy, then start the new one: the ports are fixed and there is
  # one data directory. A deploy is therefore a short outage of that service.
  deployment_minimum_healthy_percent = 0
  deployment_maximum_percent         = 100
  # ECS refuses a maximum of 100 percent while rebalancing is on.
  availability_zone_rebalancing = "DISABLED"

  # Mostly for the way down: Terraform then stops the tasks while the host, its
  # disk and the role they need are still there.
  depends_on = [aws_iam_role_policy.live_exec, aws_volume_attachment.live_data]
}

# ---- Execution role -------------------------------------------------------------

# What ECS does before a container starts: pull the zz-parser image, create the
# log stream, read the secrets. Postgres and Kafka come from Docker Hub, which
# needs no permission.
resource "aws_iam_role" "live_exec" {
  count = var.live_host_enabled ? 1 : 0

  name                 = "zz-live-exec"
  path                 = "/zz/"
  description          = "ECS agent for the live services: image pull, logs, four SSM secrets."
  assume_role_policy   = data.aws_iam_policy_document.ecs_tasks_trust.json
  permissions_boundary = local.boundary_arn
}

data "aws_iam_policy_document" "live_exec" {
  count = var.live_host_enabled ? 1 : 0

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
    resources = ["${local.logs_arn}:log-group:${local.live_log_group}:log-stream:*"]
  }

  statement {
    sid       = "Secrets"
    actions   = ["ssm:GetParameters"]
    resources = values(local.live_secret_arns)
  }
}

resource "aws_iam_role_policy" "live_exec" {
  count = var.live_host_enabled ? 1 : 0

  name   = "zz-live-exec"
  role   = aws_iam_role.live_exec[0].id
  policy = data.aws_iam_policy_document.live_exec[0].json
}
