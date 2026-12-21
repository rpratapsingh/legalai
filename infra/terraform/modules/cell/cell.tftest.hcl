# Checks the rules of a cell against a simulated AWS. No account is needed and
# nothing is created: terraform test
mock_provider "aws" {
  mock_data "aws_region" {
    defaults = { region = "ap-south-1" }
  }
  mock_data "aws_caller_identity" {
    defaults = { account_id = "000000000000" }
  }
  mock_data "aws_availability_zones" {
    defaults = { names = ["ap-south-1a", "ap-south-1b", "ap-south-1c"] }
  }
  mock_data "aws_iam_policy_document" {
    defaults = { json = "{\"Version\":\"2012-10-17\",\"Statement\":[]}" }
  }
}

variables {
  name                  = "example"
  environment           = "production"
  public_url            = "https://example.invalid"
  certificate_arn       = "arn:aws:acm:ap-south-1:000000000000:certificate/00000000-0000-0000-0000-000000000000"
  kubernetes_version    = "1.35"
  database              = { engine_version = "17.5", min_acu = 0.5, max_acu = 8, backup_days = 7 }
  search                = { engine_version = "OpenSearch_2.19", instance_type = "r7g.large.search", disk_gb = 100 }
  cache                 = { engine_version = "8.0", node_type = "cache.t4g.small" }
  bedrock_resource_arns = ["arn:aws:bedrock:ap-south-1:000000000000:inference-profile/example"]
}

run "nothing_private_is_public" {
  command = plan
  assert {
    condition     = !aws_eks_cluster.cell.vpc_config[0].endpoint_public_access
    error_message = "The cluster's control address is public."
  }
  assert {
    condition     = length(aws_route_table.private.route) == 0
    error_message = "The private network has a route out."
  }
  assert {
    condition     = alltrue([for b in aws_s3_bucket_public_access_block.cell : b.block_public_acls && b.block_public_policy && b.ignore_public_acls && b.restrict_public_buckets])
    error_message = "A bucket can be made public."
  }
  assert {
    condition     = !aws_lb.edge.internal && length(aws_subnet.public) == 2
    error_message = "The load balancer is not where it should be."
  }
}

run "one_node_each_and_protected" {
  command = plan
  assert {
    condition     = aws_opensearch_domain.cell.cluster_config[0].instance_count == 1 && aws_elasticache_replication_group.cell.num_cache_clusters == 1
    error_message = "The first cut has one node per database."
  }
  assert {
    condition     = aws_rds_cluster.cell.storage_encrypted && aws_rds_cluster.cell.deletion_protection && aws_opensearch_domain.cell.encrypt_at_rest[0].enabled && aws_kms_key.firm.multi_region && aws_kms_key.firm.enable_key_rotation
    error_message = "Encryption or protection is off."
  }
  assert {
    condition     = aws_s3_bucket_object_lock_configuration.audit.rule[0].default_retention[0].mode == "COMPLIANCE"
    error_message = "The audit copy can be deleted."
  }
}

run "only_four_services_reach_aws" {
  command = plan
  assert {
    condition     = toset(keys(aws_eks_pod_identity_association.service)) == toset(["core", "docproc", "ingest", "modelgw"])
    error_message = "A service has AWS access it should not have."
  }
}

run "no_confirmed_model_means_no_model_access" {
  command = plan
  variables { bedrock_resource_arns = [] }
  assert {
    condition     = !contains(keys(aws_iam_role.service), "modelgw")
    error_message = "The model gateway has a role without a confirmed model."
  }
}

run "a_model_outside_india_is_refused" {
  command = plan
  variables { bedrock_resource_arns = ["arn:aws:bedrock:ap-southeast-1:000000000000:inference-profile/example"] }
  expect_failures = [var.bedrock_resource_arns]
}

run "every_model_at_once_is_refused" {
  command = plan
  variables { bedrock_resource_arns = ["arn:aws:bedrock:ap-south-1::foundation-model/*"] }
  expect_failures = [var.bedrock_resource_arns]
}

run "another_region_is_refused" {
  command = plan
  override_data {
    target = data.aws_region.here
    values = { region = "eu-central-1" }
  }
  expect_failures = [check.mumbai_only]
}

run "passwords_are_guarded" {
  command = plan
  assert {
    condition     = aws_cognito_user_pool.people["code"].mfa_configuration == "ON" && aws_cognito_user_pool.people["password"].mfa_configuration == "OFF"
    error_message = "Only the second pool may stand for a password and a code."
  }
  assert {
    condition     = alltrue([for p in aws_cognito_user_pool.people : p.admin_create_user_config[0].allow_admin_create_user_only && p.password_policy[0].minimum_length >= 12 && p.deletion_protection == "ACTIVE"])
    error_message = "People could sign up by themselves, choose a short password, or the pool could be deleted."
  }
  assert {
    condition     = alltrue([for c in aws_cognito_user_pool_client.people : c.supported_identity_providers == toset(["COGNITO"]) && c.prevent_user_existence_errors == "ENABLED"])
    error_message = "A pool lets another login in, or tells strangers who has an account."
  }
}
