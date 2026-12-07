# D55: Athena over Data Catalog tables that Terraform defines; no crawlers.
# Partitions come from projection, so no partition is ever stored or added.
# The month enum lists only the discovery month: the holdout month cannot be
# queried until Z2-S5 adds it.

locals {
  data_bucket      = aws_s3_bucket.this["data"].bucket
  athena_months    = ["2026-10"]
  speed_classes    = ["ultrabullet", "bullet", "blitz", "rapid", "classical"]
  parquet_input    = "org.apache.hadoop.hive.ql.io.parquet.MapredParquetInputFormat"
  parquet_output   = "org.apache.hadoop.hive.ql.io.parquet.MapredParquetOutputFormat"
  parquet_serde    = "org.apache.hadoop.hive.ql.io.parquet.serde.ParquetHiveSerDe"
  bytes_cutoff_10g = 10 * 1024 * 1024 * 1024

  # internal/features.Row, as the parser writes it (unchanged here).
  parsed_columns = [
    ["game_id", "string"],
    ["utc_start", "timestamp"],
    ["speed", "string"],
    ["base_seconds", "int"],
    ["increment_seconds", "int"],
    ["player_key", "string"],
    ["opponent_key", "string"],
    ["color", "string"],
    ["rating", "int"],
    ["opponent_rating", "int"],
    ["rating_diff", "int"],
    ["score", "double"],
    ["termination", "string"],
    ["eco", "string"],
    ["opening", "string"],
    ["plies", "int"],
    ["clock_start_s", "int"],
    ["clock_end_s", "int"],
    ["min_clock_fraction", "double"],
    ["moves_under_10pct", "int"],
    ["lost_on_time", "boolean"],
    ["mated", "boolean"],
    ["moves_san", "string"],
  ]

  # D32's player_games columns as the sessions job writes them; speed_class is
  # the partition key, so it is not a data column.
  player_games_columns = [
    ["game_id", "string"],
    ["color", "string"],
    ["player_key", "string"],
    ["utc_start", "timestamp"],
    ["rating", "int"],
    ["opponent_rating", "int"],
    ["score", "double"],
    ["expected_score", "double"],
    ["residual", "double"],
    ["est_end", "timestamp"],
    ["requeue_gap_s", "double"],
    ["session_id", "string"],
    ["game_index", "int"],
    ["prior_loss_streak", "int"],
    ["prev_score", "double"],
    ["prev_loss_types", "array<string>"],
    ["loss_types", "array<string>"],
    ["in_baseline", "boolean"],
    ["h1_treated", "boolean"],
    ["h2_treated", "boolean"],
    ["overlap_excluded", "boolean"],
  ]
}

resource "aws_glue_catalog_database" "zz" {
  name        = "zz"
  description = "Zugzwang population tables (D55)."
}

resource "aws_glue_catalog_table" "parsed" {
  name          = "parsed"
  database_name = aws_glue_catalog_database.zz.name
  description   = "The parser's player-game rows, one month per prefix (D45)."
  table_type    = "EXTERNAL_TABLE"

  parameters = {
    EXTERNAL                    = "TRUE"
    classification              = "parquet"
    "projection.enabled"        = "true"
    "projection.month.type"     = "enum"
    "projection.month.values"   = join(",", local.athena_months)
    "storage.location.template" = "s3://${local.data_bucket}/parquet/month=$${month}/"
  }

  partition_keys {
    name = "month"
    type = "string"
  }

  storage_descriptor {
    location      = "s3://${local.data_bucket}/parquet/"
    input_format  = local.parquet_input
    output_format = local.parquet_output

    ser_de_info {
      serialization_library = local.parquet_serde
    }

    dynamic "columns" {
      for_each = local.parsed_columns
      content {
        name = columns.value[0]
        type = columns.value[1]
      }
    }
  }
}

resource "aws_glue_catalog_table" "player_games" {
  name          = "player_games"
  database_name = aws_glue_catalog_database.zz.name
  description   = "The sessions job's per-game analysis table (D32), one month per prefix."
  table_type    = "EXTERNAL_TABLE"

  parameters = {
    EXTERNAL                        = "TRUE"
    classification                  = "parquet"
    "projection.enabled"            = "true"
    "projection.month.type"         = "enum"
    "projection.month.values"       = join(",", local.athena_months)
    "projection.speed_class.type"   = "enum"
    "projection.speed_class.values" = join(",", local.speed_classes)
    "storage.location.template"     = "s3://${local.data_bucket}/results/month=$${month}/player_games/speed_class=$${speed_class}/"
  }

  partition_keys {
    name = "month"
    type = "string"
  }

  partition_keys {
    name = "speed_class"
    type = "string"
  }

  storage_descriptor {
    location      = "s3://${local.data_bucket}/results/"
    input_format  = local.parquet_input
    output_format = local.parquet_output

    ser_de_info {
      serialization_library = local.parquet_serde
    }

    dynamic "columns" {
      for_each = local.player_games_columns
      content {
        name = columns.value[0]
        type = columns.value[1]
      }
    }
  }
}

resource "aws_athena_workgroup" "zz" {
  name          = "zz"
  description   = "Zugzwang queries: engine 3, 10 GB scan cutoff per query (D55)."
  force_destroy = true # Z4 teardown removes the workgroup with its named queries

  configuration {
    enforce_workgroup_configuration    = true
    publish_cloudwatch_metrics_enabled = false
    bytes_scanned_cutoff_per_query     = local.bytes_cutoff_10g

    engine_version {
      selected_engine_version = "Athena engine version 3"
    }

    result_configuration {
      output_location = "s3://${local.glue_bucket}/athena-results/"

      encryption_configuration {
        encryption_option = "SSE_S3"
      }
    }
  }
}

# Reconciliation counts for run-glue.sh (D56). The month is an execution
# parameter, so one query serves every month the tables project.
resource "aws_athena_named_query" "count" {
  for_each = {
    "zz-count-parsed"       = "SELECT count(*) AS n FROM zz.parsed WHERE month = ?"
    "zz-count-player-games" = "SELECT count(*) AS n FROM zz.player_games WHERE month = ?"
  }

  name        = each.key
  workgroup   = aws_athena_workgroup.zz.id
  database    = aws_glue_catalog_database.zz.name
  query       = each.value
  description = "Row count for one month (D56)."
}
