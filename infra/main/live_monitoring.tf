# Monitoring on the live host (host.tf): Prometheus, Grafana, Alertmanager and
# node_exporter, each an ECS service of its own like those of live_services.tf,
# and the two ways an alarm reaches Ryan by email. All of it is behind
# live_host_enabled.
#
#   tracker, site, node_exporter --> Prometheus --> Alertmanager --> SNS --> email
#   the machine itself is gone   --> CloudWatch alarm -------------> SNS --> email
#
# Everything listens on 127.0.0.1. The files in monitoring/ travel inside the
# task definitions as environment variables, and each container writes them to
# its /tmp before it starts its program: no image of our own, no repository.
# A changed file is therefore a new task definition and a restart.
#
# Grafana has no password: it is reached only through a Session Manager port
# forward, visitors can read and not change, and there is no login to guess.
#
# Costs (docs/budget.md): the containers are free. SNS email and one CloudWatch
# alarm are in the rows in docs/pending/.

locals {
  monitoring_dir = "${path.module}/../../monitoring"

  monitoring_images = {
    prometheus = "prom/prometheus:v3.17.0@sha256:a6f2ddb4d32d78318cb4b13444db5bc15121785be19b74599ae1067a9a20761c" # as in monitoring/check.sh
    # The 12.4 line: 13 starts a program for each of its 16 built-in data sources
    # and did not fit in the 192 MiB below.
    grafana       = "grafana/grafana:12.4.18@sha256:89a5cff883122647a8e6bedd628d747264cc657c0bdedc04e9e281388bff8dcc"
    alertmanager  = "prom/alertmanager:v0.35.1@sha256:4e3d029e69c7f61dd53a2b31a3dc427a2b81736cffca185c0854075e07969e36" # as in monitoring/check.sh
    node_exporter = "prom/node-exporter:v1.13.1@sha256:7296504d4ada44b7d7ab4431e27e9f9900d8488f8d55842f4b12ae2704e16dfe"
  }

  # Where node_exporter reads the time of the last backup, which the backup
  # task writes (live_backup.tf).
  backup_metrics_path = "/data/metrics"

  # As in local.live_tasks: memoryReservation is the soft limit and memory the
  # hard one, in MiB. A "-owner" container hands a root-owned directory of the
  # host to the user its neighbour runs as, then exits.
  monitoring_tasks = {
    prometheus = {
      volumes = { data = "/data/prometheus" }
      containers = [
        {
          name              = "prometheus-owner"
          image             = local.monitoring_images.prometheus
          essential         = false
          user              = "0"
          entryPoint        = ["chown"]
          command           = ["-R", "65534:65534", "/prometheus"]
          mountPoints       = [{ sourceVolume = "data", containerPath = "/prometheus", readOnly = false }]
          memoryReservation = 16
          memory            = 32
        },
        {
          name       = "prometheus"
          image      = local.monitoring_images.prometheus
          essential  = true
          dependsOn  = [{ containerName = "prometheus-owner", condition = "SUCCESS" }]
          entryPoint = ["sh", "-c"]
          # The size limit is under the 1 GB the data may take, because a
          # compaction needs room for a moment.
          command = [<<-EOT
            set -e
            printf '%s\n' "$ZZ_PROMETHEUS_YML" >/tmp/prometheus.yml
            printf '%s\n' "$ZZ_RULES_YML" >/tmp/rules.yml
            exec /bin/prometheus --config.file=/tmp/prometheus.yml \
              --storage.tsdb.path=/prometheus \
              --storage.tsdb.retention.time=30d --storage.tsdb.retention.size=850MB \
              --web.listen-address=127.0.0.1:9090
          EOT
          ]
          environment = [
            { name = "ZZ_PROMETHEUS_YML", value = file("${local.monitoring_dir}/prometheus.yml") },
            { name = "ZZ_RULES_YML", value = file("${local.monitoring_dir}/rules.yml") },
          ]
          mountPoints       = [{ sourceVolume = "data", containerPath = "/prometheus", readOnly = false }]
          portMappings      = [{ containerPort = 9090, hostPort = 9090, protocol = "tcp" }]
          memoryReservation = 128
          memory            = 256
          stopTimeout       = 30
        },
      ]
    }

    grafana = {
      volumes = {}
      containers = [{
        name       = "grafana"
        image      = local.monitoring_images.grafana
        essential  = true
        entryPoint = ["sh", "-c"]
        command = [<<-EOT
          set -e
          p=/tmp/provisioning
          mkdir -p $p/datasources $p/dashboards $p/plugins $p/alerting /tmp/dashboards
          printf '%s\n' "$ZZ_DATASOURCE_YML" >$p/datasources/prometheus.yml
          printf '%s\n' "$ZZ_DASHBOARDS_YML" >$p/dashboards/zugzwang.yml
          printf '%s\n' "$ZZ_DASHBOARD_JSON" >/tmp/dashboards/zugzwang.json
          exec /run.sh
        EOT
        ]
        environment = [
          { name = "ZZ_DATASOURCE_YML", value = file("${local.monitoring_dir}/grafana/datasource.yml") },
          { name = "ZZ_DASHBOARDS_YML", value = file("${local.monitoring_dir}/grafana/dashboards.yml") },
          { name = "ZZ_DASHBOARD_JSON", value = file("${local.monitoring_dir}/dashboard.json") },
          { name = "GF_SERVER_HTTP_ADDR", value = "127.0.0.1" },
          { name = "GF_SERVER_HTTP_PORT", value = "3000" },
          { name = "GF_PATHS_PROVISIONING", value = "/tmp/provisioning" },
          { name = "GF_DASHBOARDS_DEFAULT_HOME_DASHBOARD_PATH", value = "/tmp/dashboards/zugzwang.json" },
          # Read-only visitors, no login and no admin account.
          { name = "GF_AUTH_ANONYMOUS_ENABLED", value = "true" },
          { name = "GF_AUTH_ANONYMOUS_ORG_ROLE", value = "Viewer" },
          { name = "GF_AUTH_DISABLE_LOGIN_FORM", value = "true" },
          { name = "GF_AUTH_BASIC_ENABLED", value = "false" },
          { name = "GF_SECURITY_DISABLE_INITIAL_ADMIN_CREATION", value = "true" },
          # Nothing it would fetch or send: the host lets only HTTPS out.
          { name = "GF_ANALYTICS_REPORTING_ENABLED", value = "false" },
          { name = "GF_ANALYTICS_CHECK_FOR_UPDATES", value = "false" },
          { name = "GF_ANALYTICS_CHECK_FOR_PLUGIN_UPDATES", value = "false" },
          { name = "GF_PLUGINS_PREINSTALL_DISABLED", value = "true" },
          # Alarms are Prometheus's and Alertmanager's.
          { name = "GF_UNIFIED_ALERTING_ENABLED", value = "false" },
          { name = "GF_LOG_LEVEL", value = "warn" },
          { name = "GOMEMLIMIT", value = "150MiB" },
        ]
        portMappings      = [{ containerPort = 3000, hostPort = 3000, protocol = "tcp" }]
        memoryReservation = 96
        memory            = 192
        stopTimeout       = 30
      }]
    }

    # 9093 and 9094, its usual ports, are Kafka's and its own cluster's. There
    # is one of it, so the cluster stays off.
    alertmanager = {
      volumes = {}
      containers = [{
        name       = "alertmanager"
        image      = local.monitoring_images.alertmanager
        essential  = true
        entryPoint = ["sh", "-c"]
        command = [<<-EOT
          set -e
          printf '%s\n' "$ZZ_ALERTMANAGER_YML" >/tmp/alertmanager.yml
          exec /bin/alertmanager --config.file=/tmp/alertmanager.yml --storage.path=/tmp/alertmanager \
            --web.listen-address=127.0.0.1:9095 --cluster.listen-address=
        EOT
        ]
        environment = [{
          name = "ZZ_ALERTMANAGER_YML"
          value = templatefile("${local.monitoring_dir}/alertmanager.yml.tftpl", {
            topic_arn = join("", aws_sns_topic.alarms[*].arn)
            region    = var.region
          })
        }]
        portMappings      = [{ containerPort = 9095, hostPort = 9095, protocol = "tcp" }]
        memoryReservation = 32
        memory            = 48
        stopTimeout       = 30
      }]
    }

    # It sees two empty directories, one on each disk, which is enough to say how
    # full the disk is, and no file of the host's. Memory, swap and CPU in /proc
    # are the whole machine's in any container.
    node-exporter = {
      volumes = {
        data     = "/data/.disk-probe"
        root     = "/var/lib/zz-disk-probe"
        textfile = local.backup_metrics_path
      }
      containers = [
        {
          name              = "textfile-owner"
          image             = local.monitoring_images.node_exporter
          essential         = false
          user              = "0"
          entryPoint        = ["chown"]
          command           = ["65532:65532", "/textfile"] # the backup upload's user (live_backup.tf)
          mountPoints       = [{ sourceVolume = "textfile", containerPath = "/textfile", readOnly = false }]
          memoryReservation = 16
          memory            = 32
        },
        {
          name      = "node-exporter"
          image     = local.monitoring_images.node_exporter
          essential = true
          dependsOn = [{ containerName = "textfile-owner", condition = "SUCCESS" }]
          command = [
            "--web.listen-address=127.0.0.1:9100",
            "--web.disable-exporter-metrics",
            "--collector.disable-defaults",
            "--collector.cpu",
            "--collector.meminfo",
            "--collector.filesystem",
            "--collector.filesystem.mount-points-include=^/disk/",
            "--collector.textfile",
            "--collector.textfile.directory=/textfile",
          ]
          mountPoints = [
            { sourceVolume = "data", containerPath = "/disk/data", readOnly = true },
            { sourceVolume = "root", containerPath = "/disk/root", readOnly = true },
            { sourceVolume = "textfile", containerPath = "/textfile", readOnly = true },
          ]
          portMappings      = [{ containerPort = 9100, hostPort = 9100, protocol = "tcp" }]
          memoryReservation = 16
          memory            = 32
          stopTimeout       = 10
        },
      ]
    }
  }

  monitoring_services = toset(var.live_host_enabled ? keys(local.monitoring_tasks) : [])
}

resource "aws_ecs_task_definition" "monitoring" {
  for_each = local.monitoring_services

  family                   = "zz-live-${each.key}"
  requires_compatibilities = ["EC2"]
  network_mode             = "host"
  execution_role_arn       = aws_iam_role.live_exec[0].arn
  # Only Alertmanager calls AWS.
  task_role_arn = each.key == "alertmanager" ? aws_iam_role.live_alerts[0].arn : null

  container_definitions = jsonencode([
    for c in local.monitoring_tasks[each.key].containers : merge(c, {
      logConfiguration = {
        logDriver = "awslogs"
        options = {
          awslogs-group         = aws_cloudwatch_log_group.live[0].name
          awslogs-region        = var.region
          awslogs-stream-prefix = "monitoring"
        }
      }
    })
  ])

  dynamic "volume" {
    for_each = local.monitoring_tasks[each.key].volumes
    content {
      name      = volume.key
      host_path = volume.value
    }
  }
}

resource "aws_ecs_service" "monitoring" {
  for_each = local.monitoring_services

  name            = "zz-live-${each.key}"
  cluster         = aws_ecs_cluster.zz.arn
  task_definition = aws_ecs_task_definition.monitoring[each.key].arn
  launch_type     = "EC2"
  desired_count   = 1

  # As in live_services.tf: the ports are fixed, so the old copy stops first.
  deployment_minimum_healthy_percent = 0
  deployment_maximum_percent         = 100
  availability_zone_rebalancing      = "DISABLED"

  depends_on = [aws_iam_role_policy.live_exec, aws_iam_role_policy.live_alerts, aws_volume_attachment.live_data]
}

# ---- Email --------------------------------------------------------------------

# Not encrypted with AWS's key for SNS: CloudWatch could not publish to it then.
# A message holds an alarm's name and text, nothing of a player.
resource "aws_sns_topic" "alarms" {
  count = var.live_host_enabled ? 1 : 0

  name = "zz-live-alarms"
}

# The address budgets.tf uses. AWS sends it a confirmation link first; nothing
# arrives until Ryan has clicked it.
resource "aws_sns_topic_subscription" "alarms_email" {
  count = var.live_host_enabled ? 1 : 0

  topic_arn = aws_sns_topic.alarms[0].arn
  protocol  = "email"
  endpoint  = var.alarm_email
}

# What Alertmanager may do: publish to the one topic.
resource "aws_iam_role" "live_alerts" {
  count = var.live_host_enabled ? 1 : 0

  name                 = "zz-live-alerts"
  path                 = "/zz/"
  description          = "Alertmanager: publishes to the zz-live-alarms topic, nothing else."
  assume_role_policy   = data.aws_iam_policy_document.ecs_tasks_trust.json
  permissions_boundary = local.boundary_arn
}

data "aws_iam_policy_document" "live_alerts" {
  count = var.live_host_enabled ? 1 : 0

  statement {
    sid       = "PublishAlarms"
    actions   = ["sns:Publish"]
    resources = [aws_sns_topic.alarms[0].arn]
  }
}

resource "aws_iam_role_policy" "live_alerts" {
  count = var.live_host_enabled ? 1 : 0

  name   = "zz-live-alerts"
  role   = aws_iam_role.live_alerts[0].id
  policy = data.aws_iam_policy_document.live_alerts[0].json
}

# ---- The machine itself ---------------------------------------------------------

# A dead host sends no email, so this one is watched from outside: EC2's status
# check of the instance and its hardware. A stopped or missing instance reports
# nothing, which counts as failed.
resource "aws_cloudwatch_metric_alarm" "live_host" {
  count = var.live_host_enabled ? 1 : 0

  alarm_name          = "zz-live-host-gone"
  alarm_description   = "The live host fails its status check or reports nothing. Look at the instance zz-live in the EC2 console (us-east-2)."
  namespace           = "AWS/EC2"
  metric_name         = "StatusCheckFailed"
  dimensions          = { InstanceId = aws_instance.live[0].id }
  statistic           = "Maximum"
  comparison_operator = "GreaterThanThreshold"
  threshold           = 0
  period              = 60
  evaluation_periods  = 5
  treat_missing_data  = "breaching"
  alarm_actions       = [aws_sns_topic.alarms[0].arn]
  ok_actions          = [aws_sns_topic.alarms[0].arn]
}
