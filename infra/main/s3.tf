# Two buckets (D38). Both: SSE-S3 encryption (free), public access blocked,
# bucket-owner-enforced ownership, TLS only. The data bucket is versioned (D72,
# amends D38) so an overwrite or delete of results/ is recoverable for 7 days;
# the glue bucket holds scratch that expires, so it stays unversioned.
# S3 Standard in us-east-2: $0.023 per GB-month, $0.005 per 1,000 PUTs,
# $0.0004 per 1,000 GETs; empty buckets cost $0.00 (docs/budget.md).

locals {
  buckets = {
    # Lichess raw files (raw/), parser Parquet (parquet/), Spark results
    # (results/), engine labels (engine/), scratch (tmp/).
    data = "zz-data-"
    # Glue scripts (scripts/), Glue temp and Spark UI logs (tmp/, spark-logs/),
    # Athena query results (athena-results/).
    glue = "zz-glue-"
  }
}

resource "aws_s3_bucket" "this" {
  for_each = local.buckets

  # A unique name without the account ID in the repository.
  bucket_prefix = each.value
}

resource "aws_s3_bucket_server_side_encryption_configuration" "this" {
  for_each = aws_s3_bucket.this

  bucket = each.value.id
  rule {
    apply_server_side_encryption_by_default {
      sse_algorithm = "AES256"
    }
  }
}

resource "aws_s3_bucket_public_access_block" "this" {
  for_each = aws_s3_bucket.this

  bucket                  = each.value.id
  block_public_acls       = true
  block_public_policy     = true
  ignore_public_acls      = true
  restrict_public_buckets = true
}

resource "aws_s3_bucket_ownership_controls" "this" {
  for_each = aws_s3_bucket.this

  bucket = each.value.id
  rule {
    object_ownership = "BucketOwnerEnforced"
  }
}

data "aws_iam_policy_document" "tls_only" {
  for_each = aws_s3_bucket.this

  statement {
    sid       = "DenyInsecureTransport"
    effect    = "Deny"
    actions   = ["s3:*"]
    resources = [each.value.arn, "${each.value.arn}/*"]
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

resource "aws_s3_bucket_policy" "this" {
  for_each = aws_s3_bucket.this

  bucket = each.value.id
  policy = data.aws_iam_policy_document.tls_only[each.key].json

  depends_on = [aws_s3_bucket_public_access_block.this]
}

resource "aws_s3_bucket_versioning" "data" {
  bucket = aws_s3_bucket.this["data"].id
  versioning_configuration {
    status = "Enabled"
  }
}

# Temporary prefixes expire so forgotten scratch output never accrues cost.
resource "aws_s3_bucket_lifecycle_configuration" "data" {
  bucket = aws_s3_bucket.this["data"].id

  depends_on = [aws_s3_bucket_versioning.data]

  rule {
    id     = "expire-tmp"
    status = "Enabled"
    filter {
      prefix = "tmp/"
    }
    expiration {
      days = 7
    }
  }

  rule {
    id     = "expire-smoke-results"
    status = "Enabled"
    filter {
      prefix = "results/smoke/"
    }
    expiration {
      days = 14
    }
  }

  rule {
    id     = "expire-noncurrent-versions"
    status = "Enabled"
    filter {}
    noncurrent_version_expiration {
      noncurrent_days = 7
    }
    expiration {
      expired_object_delete_marker = true
    }
  }

  rule {
    id     = "abort-incomplete-uploads"
    status = "Enabled"
    filter {}
    abort_incomplete_multipart_upload {
      days_after_initiation = 1
    }
  }
}

resource "aws_s3_bucket_lifecycle_configuration" "glue" {
  bucket = aws_s3_bucket.this["glue"].id

  dynamic "rule" {
    for_each = { tmp = 7, "spark-logs" = 14, "athena-results" = 7 }
    content {
      id     = "expire-${rule.key}"
      status = "Enabled"
      filter {
        prefix = "${rule.key}/"
      }
      expiration {
        days = rule.value
      }
    }
  }

  rule {
    id     = "abort-incomplete-uploads"
    status = "Enabled"
    filter {}
    abort_incomplete_multipart_upload {
      days_after_initiation = 1
    }
  }
}
