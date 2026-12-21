# Email and password for firms without a login of their own. Cognito keeps the
# passwords; we never see one. There are two pools, because only a whole pool can
# insist on a code from an app: a sign-in from the second one proves that it was asked.
locals {
  pools = { password = "OFF", code = "ON" }
}

resource "aws_cognito_user_pool" "people" {
  for_each                 = local.pools
  name                     = "${var.name}-${each.key}"
  username_attributes      = ["email"]
  auto_verified_attributes = ["email"]
  mfa_configuration        = each.value
  deletion_protection      = var.environment == "production" ? "ACTIVE" : "INACTIVE"
  username_configuration { case_sensitive = false }
  admin_create_user_config { allow_admin_create_user_only = true } # nobody signs up by themselves
  dynamic "software_token_mfa_configuration" {
    for_each = each.value == "ON" ? [1] : []
    content { enabled = true }
  }
  password_policy {
    minimum_length                   = 12
    require_lowercase                = true
    require_uppercase                = true
    require_numbers                  = true
    require_symbols                  = false
    temporary_password_validity_days = 3
  }
  account_recovery_setting {
    recovery_mechanism {
      name     = "verified_email"
      priority = 1
    }
  }
  tags = local.tags
}

resource "aws_cognito_user_pool_domain" "people" {
  for_each     = local.pools
  domain       = "legalai-${var.name}-${each.key}"
  user_pool_id = aws_cognito_user_pool.people[each.key].id
}

resource "aws_cognito_user_pool_client" "people" {
  for_each                             = local.pools
  name                                 = "legalai"
  user_pool_id                         = aws_cognito_user_pool.people[each.key].id
  generate_secret                      = true
  allowed_oauth_flows_user_pool_client = true
  allowed_oauth_flows                  = ["code"]
  allowed_oauth_scopes                 = ["openid", "email", "profile"]
  callback_urls                        = ["${var.public_url}/api/core/v1/auth/callback"]
  supported_identity_providers         = ["COGNITO"]
  prevent_user_existence_errors        = "ENABLED" # a wrong address and a wrong password look the same
}
