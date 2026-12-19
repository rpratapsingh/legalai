# One node each, as agreed. Adding a reader later is one more instance here and
# one changed setting (DB_READ_URL) in the services.
resource "aws_security_group" "data" {
  for_each    = { postgres = 5432, search = 443, cache = 6379 }
  name_prefix = "${var.name}-${each.key}-"
  description = "${each.key}, from the cluster only"
  vpc_id      = aws_vpc.cell.id
  ingress {
    description     = "From the cluster"
    from_port       = each.value
    to_port         = each.value
    protocol        = "tcp"
    security_groups = [aws_eks_cluster.cell.vpc_config[0].cluster_security_group_id]
  }
  tags = local.tags
  lifecycle { create_before_destroy = true }
}

resource "aws_db_subnet_group" "cell" {
  name_prefix = "${var.name}-"
  subnet_ids  = aws_subnet.private[*].id
  tags        = local.tags
}

resource "aws_rds_cluster" "cell" {
  cluster_identifier                  = var.name
  engine                              = "aurora-postgresql"
  engine_version                      = var.database.engine_version
  database_name                       = "legalai"
  master_username                     = "owner"
  manage_master_user_password         = true
  master_user_secret_kms_key_id       = aws_kms_key.firm.key_id
  iam_database_authentication_enabled = true
  storage_encrypted                   = true
  kms_key_id                          = aws_kms_key.firm.arn
  db_subnet_group_name                = aws_db_subnet_group.cell.name
  vpc_security_group_ids              = [aws_security_group.data["postgres"].id]
  backup_retention_period             = var.database.backup_days
  copy_tags_to_snapshot               = true
  deletion_protection                 = true
  skip_final_snapshot                 = false
  final_snapshot_identifier           = "${var.name}-final"
  enabled_cloudwatch_logs_exports     = ["postgresql"]
  serverlessv2_scaling_configuration {
    min_capacity = var.database.min_acu
    max_capacity = var.database.max_acu
  }
  tags = local.tags
}

resource "aws_rds_cluster_instance" "writer" {
  identifier                      = "${var.name}-1"
  cluster_identifier              = aws_rds_cluster.cell.id
  engine                          = aws_rds_cluster.cell.engine
  engine_version                  = aws_rds_cluster.cell.engine_version
  instance_class                  = "db.serverless"
  availability_zone               = local.zones[0]
  auto_minor_version_upgrade      = false
  performance_insights_enabled    = true
  performance_insights_kms_key_id = aws_kms_key.firm.arn
  tags                            = local.tags
}

resource "aws_opensearch_domain" "cell" {
  domain_name    = var.name
  engine_version = var.search.engine_version
  cluster_config {
    instance_type  = var.search.instance_type
    instance_count = 1
  }
  ebs_options {
    ebs_enabled = true
    volume_type = "gp3"
    volume_size = var.search.disk_gb
  }
  encrypt_at_rest {
    enabled    = true
    kms_key_id = aws_kms_key.firm.arn
  }
  node_to_node_encryption { enabled = true }
  domain_endpoint_options {
    enforce_https       = true
    tls_security_policy = "Policy-Min-TLS-1-2-PFS-2023-10"
  }
  vpc_options {
    subnet_ids         = [aws_subnet.private[0].id]
    security_group_ids = [aws_security_group.data["search"].id]
  }
  tags = local.tags
}

# Holds signals and IDs only. Losing it loses nothing.
resource "aws_elasticache_subnet_group" "cell" {
  name       = var.name
  subnet_ids = [aws_subnet.private[0].id]
  tags       = local.tags
}

resource "aws_elasticache_replication_group" "cell" {
  replication_group_id       = var.name
  description                = "Rate limits and progress signals"
  engine                     = "valkey"
  engine_version             = var.cache.engine_version
  node_type                  = var.cache.node_type
  num_cache_clusters         = 1
  automatic_failover_enabled = false
  at_rest_encryption_enabled = true
  transit_encryption_enabled = true
  kms_key_id                 = aws_kms_key.firm.arn
  subnet_group_name          = aws_elasticache_subnet_group.cell.name
  security_group_ids         = [aws_security_group.data["cache"].id]
  tags                       = local.tags
}
