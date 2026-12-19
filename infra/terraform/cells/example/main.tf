# Shows what one cell's settings look like, and lets CI check the module. Real
# cells live in the separate, restricted settings repository, each with its own
# state. Nothing here is ever applied.
terraform {
  required_version = ">= 1.10"
  required_providers {
    aws = { source = "hashicorp/aws", version = "~> 6.0" }
  }
}

provider "aws" {
  region = "ap-south-1"
}

module "cell" {
  source                = "../../modules/cell"
  name                  = "example"
  environment           = "staging"
  public_url            = "https://example.invalid"
  certificate_arn       = "arn:aws:acm:ap-south-1:000000000000:certificate/00000000-0000-0000-0000-000000000000"
  kubernetes_version    = "1.35"
  database              = { engine_version = "17.5", min_acu = 0.5, max_acu = 8, backup_days = 7 }
  search                = { engine_version = "OpenSearch_2.19", instance_type = "r7g.large.search", disk_gb = 100 }
  cache                 = { engine_version = "8.0", node_type = "cache.t4g.small" }
  bedrock_resource_arns = [] # stays empty until AWS confirms which models run only in India
}
