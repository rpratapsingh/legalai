# The only public part of a cell. It knows one target: the API gateway.
resource "aws_security_group" "edge" {
  name_prefix = "${var.name}-edge-"
  description = "HTTPS from the internet, and onward to the gateway only"
  vpc_id      = aws_vpc.cell.id
  ingress {
    description = "HTTPS"
    from_port   = 443
    to_port     = 443
    protocol    = "tcp"
    cidr_blocks = ["0.0.0.0/0"]
  }
  egress {
    description = "API gateway"
    from_port   = 10080
    to_port     = 10080
    protocol    = "tcp"
    cidr_blocks = aws_subnet.private[*].cidr_block
  }
  tags = local.tags
  lifecycle { create_before_destroy = true }
}

resource "aws_vpc_security_group_ingress_rule" "gateway" {
  description                  = "Load balancer to the API gateway"
  security_group_id            = aws_eks_cluster.cell.vpc_config[0].cluster_security_group_id
  referenced_security_group_id = aws_security_group.edge.id
  from_port                    = 10080
  to_port                      = 10080
  ip_protocol                  = "tcp"
}

resource "aws_lb" "edge" {
  name                       = var.name
  load_balancer_type         = "application"
  internal                   = false
  subnets                    = aws_subnet.public[*].id
  security_groups            = [aws_security_group.edge.id]
  drop_invalid_header_fields = true
  enable_deletion_protection = var.environment == "production"
  idle_timeout               = 60 # streams send a heartbeat every 15 seconds
  tags                       = local.tags
}

resource "aws_lb_target_group" "gateway" {
  name        = var.name
  target_type = "ip"
  port        = 10080
  protocol    = "HTTP"
  vpc_id      = aws_vpc.cell.id
  health_check {
    path    = "/api"
    matcher = "404" # the gateway itself answers this, so it proves the gateway is up
  }
  tags = local.tags
}

resource "aws_lb_listener" "https" {
  load_balancer_arn = aws_lb.edge.arn
  port              = 443
  protocol          = "HTTPS"
  ssl_policy        = "ELBSecurityPolicy-TLS13-1-2-2021-06"
  certificate_arn   = var.certificate_arn
  default_action {
    type             = "forward"
    target_group_arn = aws_lb_target_group.gateway.arn
  }
}

resource "aws_wafv2_web_acl" "edge" {
  name  = var.name
  scope = "REGIONAL"
  default_action {
    allow {}
  }
  rule {
    name     = "too-many-requests"
    priority = 1
    action {
      block {}
    }
    statement {
      rate_based_statement {
        limit              = 3000
        aggregate_key_type = "IP"
      }
    }
    visibility_config {
      cloudwatch_metrics_enabled = true
      metric_name                = "too-many-requests"
      sampled_requests_enabled   = false # samples could hold client text
    }
  }
  dynamic "rule" {
    # These count first and block later. A question about a criminal case can look
    # like an attack, and blocking real legal work is worse than a warning.
    for_each = { AWSManagedRulesKnownBadInputsRuleSet = 2, AWSManagedRulesAmazonIpReputationList = 3 }
    content {
      name     = rule.key
      priority = rule.value
      override_action {
        count {}
      }
      statement {
        managed_rule_group_statement {
          name        = rule.key
          vendor_name = "AWS"
        }
      }
      visibility_config {
        cloudwatch_metrics_enabled = true
        metric_name                = rule.key
        sampled_requests_enabled   = false
      }
    }
  }
  visibility_config {
    cloudwatch_metrics_enabled = true
    metric_name                = var.name
    sampled_requests_enabled   = false
  }
  tags = local.tags
}

resource "aws_wafv2_web_acl_association" "edge" {
  resource_arn = aws_lb.edge.arn
  web_acl_arn  = aws_wafv2_web_acl.edge.arn
}
