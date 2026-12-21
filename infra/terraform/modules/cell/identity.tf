# Each service gets its own AWS role with only what it uses. A service that is
# not listed here has no AWS access at all.
locals {
  can = {
    core = [
      # It asks Cognito to invite people, and to forget someone who starts over. Nothing else there.
      { actions = ["cognito-idp:AdminCreateUser", "cognito-idp:AdminDeleteUser"], resources = [for p in aws_cognito_user_pool.people : p.arn] },
      { actions = ["s3:PutObject"], resources = ["${aws_s3_bucket.cell["quarantine"].arn}/*"] },
      { actions = ["s3:GetObject"], resources = ["${aws_s3_bucket.cell["documents"].arn}/*"] },
      { actions = ["kms:GenerateDataKey", "kms:Decrypt"], resources = [aws_kms_key.firm.arn] },
    ]
    ingest = [
      # It puts an edited copy of a Word file in quarantine, to be scanned like an upload.
      { actions = ["s3:GetObject", "s3:PutObject", "s3:DeleteObject"], resources = ["${aws_s3_bucket.cell["quarantine"].arn}/*"] },
      { actions = ["s3:GetObject", "s3:PutObject"], resources = ["${aws_s3_bucket.cell["documents"].arn}/*"] },
      # Erasing a deleted matter removes every version, which only these two allow. The
      # malware scan needs the delete too: for an infected file, and for an unlocked copy
      # once it is scanned.
      { actions = ["s3:ListBucketVersions"], resources = [aws_s3_bucket.cell["quarantine"].arn, aws_s3_bucket.cell["documents"].arn] },
      { actions = ["s3:DeleteObject", "s3:DeleteObjectVersion"], resources = ["${aws_s3_bucket.cell["quarantine"].arn}/*", "${aws_s3_bucket.cell["documents"].arn}/*"] },
      { actions = ["kms:GenerateDataKey", "kms:Decrypt"], resources = [aws_kms_key.firm.arn] },
    ]
    docproc = [
      { actions = ["s3:GetObject"], resources = ["${aws_s3_bucket.cell["documents"].arn}/*/original"] },
      { actions = ["s3:PutObject"], resources = ["${aws_s3_bucket.cell["documents"].arn}/*/text.json"] },
      { actions = ["kms:GenerateDataKey", "kms:Decrypt"], resources = [aws_kms_key.firm.arn] },
    ]
    modelgw = length(var.bedrock_resource_arns) == 0 ? [] : [
      { actions = ["bedrock:InvokeModel", "bedrock:InvokeModelWithResponseStream"], resources = var.bedrock_resource_arns },
    ]
  }
}

data "aws_iam_policy_document" "pods" {
  statement {
    actions = ["sts:AssumeRole", "sts:TagSession"]
    principals {
      type        = "Service"
      identifiers = ["pods.eks.amazonaws.com"]
    }
  }
}

data "aws_iam_policy_document" "service" {
  for_each = { for name, rules in local.can : name => rules if length(rules) > 0 }
  dynamic "statement" {
    for_each = each.value
    content {
      actions   = statement.value.actions
      resources = statement.value.resources
    }
  }
}

resource "aws_iam_role" "service" {
  for_each           = data.aws_iam_policy_document.service
  name_prefix        = "${var.name}-${each.key}-"
  assume_role_policy = data.aws_iam_policy_document.pods.json
  tags               = local.tags
}

resource "aws_iam_role_policy" "service" {
  for_each = data.aws_iam_policy_document.service
  name     = "only-what-it-uses"
  role     = aws_iam_role.service[each.key].id
  policy   = each.value.json
}

resource "aws_eks_pod_identity_association" "service" {
  for_each        = data.aws_iam_policy_document.service
  cluster_name    = aws_eks_cluster.cell.name
  namespace       = "legalai"
  service_account = each.key
  role_arn        = aws_iam_role.service[each.key].arn
  tags            = local.tags
}
