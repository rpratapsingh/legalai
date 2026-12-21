output "cluster_name" { value = aws_eks_cluster.cell.name }
output "address" { value = aws_lb.edge.dns_name }
output "gateway_target_group_arn" { value = aws_lb_target_group.gateway.arn }
output "database_endpoint" { value = aws_rds_cluster.cell.endpoint }
output "search_endpoint" { value = aws_opensearch_domain.cell.endpoint }
output "cache_endpoint" { value = aws_elasticache_replication_group.cell.primary_endpoint_address }
output "buckets" { value = { for k, b in aws_s3_bucket.cell : k => b.bucket } }
output "key_arn" { value = aws_kms_key.firm.arn }
output "password_pools" { value = { for k, p in aws_cognito_user_pool.people : k => p.id } }
