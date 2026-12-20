locals {
  buckets = toset(["quarantine", "documents", "exports", "audit"])
}

resource "aws_s3_bucket" "cell" {
  for_each            = local.buckets
  bucket              = "legalai-${var.name}-${each.key}-${data.aws_caller_identity.here.account_id}"
  object_lock_enabled = each.key == "audit"
  tags                = local.tags
  lifecycle { prevent_destroy = true }
}

resource "aws_s3_bucket_public_access_block" "cell" {
  for_each                = local.buckets
  bucket                  = aws_s3_bucket.cell[each.key].id
  block_public_acls       = true
  block_public_policy     = true
  ignore_public_acls      = true
  restrict_public_buckets = true
}

resource "aws_s3_bucket_versioning" "cell" {
  for_each = local.buckets
  bucket   = aws_s3_bucket.cell[each.key].id
  versioning_configuration { status = "Enabled" }
}

resource "aws_s3_bucket_server_side_encryption_configuration" "cell" {
  for_each = local.buckets
  bucket   = aws_s3_bucket.cell[each.key].id
  rule {
    bucket_key_enabled = true
    apply_server_side_encryption_by_default {
      sse_algorithm     = "aws:kms"
      kms_master_key_id = aws_kms_key.firm.arn
    }
  }
}

# Nobody, including our own staff, can change or delete the audit copy early.
resource "aws_s3_bucket_object_lock_configuration" "audit" {
  bucket = aws_s3_bucket.cell["audit"].id
  rule {
    default_retention {
      mode = var.environment == "production" ? "COMPLIANCE" : "GOVERNANCE"
      days = var.environment == "production" ? 365 : 1
    }
  }
  depends_on = [aws_s3_bucket_versioning.cell]
}

resource "aws_s3_bucket_lifecycle_configuration" "cell" {
  for_each = setsubtract(local.buckets, ["audit"])
  bucket   = aws_s3_bucket.cell[each.key].id
  rule {
    id     = "clean-up"
    status = "Enabled"
    filter {}
    noncurrent_version_expiration { noncurrent_days = var.trash_days }
    abort_incomplete_multipart_upload { days_after_initiation = 1 }
    dynamic "expiration" {
      # A file that never passed its checks has no reason to stay.
      for_each = each.key == "quarantine" ? [2] : each.key == "exports" ? [7] : []
      content { days = expiration.value }
    }
  }
  depends_on = [aws_s3_bucket_versioning.cell]
}

data "aws_iam_policy_document" "encrypted_only" {
  for_each = local.buckets
  statement {
    sid       = "EncryptedConnectionsOnly"
    effect    = "Deny"
    actions   = ["s3:*"]
    resources = [aws_s3_bucket.cell[each.key].arn, "${aws_s3_bucket.cell[each.key].arn}/*"]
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
  dynamic "statement" {
    for_each = each.key == "audit" ? [1] : []
    content {
      sid       = "NetworkLogs"
      actions   = ["s3:PutObject"]
      resources = ["${aws_s3_bucket.cell["audit"].arn}/network/*"]
      principals {
        type        = "Service"
        identifiers = ["delivery.logs.amazonaws.com"]
      }
      condition {
        test     = "StringEquals"
        variable = "aws:SourceAccount"
        values   = [data.aws_caller_identity.here.account_id]
      }
    }
  }
}

resource "aws_s3_bucket_policy" "cell" {
  for_each = local.buckets
  bucket   = aws_s3_bucket.cell[each.key].id
  policy   = data.aws_iam_policy_document.encrypted_only[each.key].json
}

# The browser sends files straight to quarantine with a link that works once.
resource "aws_s3_bucket_cors_configuration" "quarantine" {
  bucket = aws_s3_bucket.cell["quarantine"].id
  cors_rule {
    allowed_methods = ["PUT"]
    allowed_origins = [var.public_url]
    allowed_headers = ["content-type", "content-length"]
    max_age_seconds = 600
  }
}

# The viewer reads one file at a time, with a link that lasts a minute.
resource "aws_s3_bucket_cors_configuration" "documents" {
  bucket = aws_s3_bucket.cell["documents"].id
  cors_rule {
    allowed_methods = ["GET"]
    allowed_origins = [var.public_url]
    max_age_seconds = 600
  }
}

variable "public_url" {
  description = "The cell's address, such as https://firm-a.example.com"
  type        = string
  validation {
    condition     = startswith(var.public_url, "https://") && !endswith(var.public_url, "/")
    error_message = "Use https:// and no slash at the end."
  }
}
