# One data centre does the work. AWS asks for a second one for the cluster, the
# load balancer and Aurora, so it exists and holds nothing.
data "aws_region" "here" {}
data "aws_caller_identity" "here" {}
data "aws_availability_zones" "open" { state = "available" }

locals {
  zones = slice(data.aws_availability_zones.open.names, 0, 2)
  tags  = { cell = var.name, environment = var.environment, managed-by = "terraform" }
}

check "mumbai_only" {
  assert {
    condition     = data.aws_region.here.region == "ap-south-1"
    error_message = "A cell runs only in Mumbai."
  }
}

resource "aws_vpc" "cell" {
  cidr_block           = var.cidr
  enable_dns_support   = true
  enable_dns_hostnames = true
  tags                 = merge(local.tags, { Name = var.name })
}

resource "aws_subnet" "private" {
  count             = 2
  vpc_id            = aws_vpc.cell.id
  availability_zone = local.zones[count.index]
  cidr_block        = cidrsubnet(var.cidr, 3, count.index)
  tags              = merge(local.tags, { Name = "${var.name}-private-${count.index}" })
}

# Holds only the load balancer.
resource "aws_subnet" "public" {
  count             = 2
  vpc_id            = aws_vpc.cell.id
  availability_zone = local.zones[count.index]
  cidr_block        = cidrsubnet(var.cidr, 8, 250 + count.index)
  tags              = merge(local.tags, { Name = "${var.name}-public-${count.index}" })
}

resource "aws_internet_gateway" "cell" {
  vpc_id = aws_vpc.cell.id
  tags   = local.tags
}

resource "aws_route_table" "public" {
  vpc_id = aws_vpc.cell.id
  route {
    cidr_block = "0.0.0.0/0"
    gateway_id = aws_internet_gateway.cell.id
  }
  tags = merge(local.tags, { Name = "${var.name}-public" })
}

resource "aws_route_table_association" "public" {
  count          = 2
  subnet_id      = aws_subnet.public[count.index].id
  route_table_id = aws_route_table.public.id
}

# No route to the internet on purpose. AWS services are reached privately below.
resource "aws_route_table" "private" {
  vpc_id = aws_vpc.cell.id
  route  = []
  tags   = merge(local.tags, { Name = "${var.name}-private" })
}

resource "aws_route_table_association" "private" {
  count          = 2
  subnet_id      = aws_subnet.private[count.index].id
  route_table_id = aws_route_table.private.id
}

resource "aws_security_group" "endpoints" {
  name_prefix = "${var.name}-endpoints-"
  description = "AWS services, from inside the cell only"
  vpc_id      = aws_vpc.cell.id
  ingress {
    description = "HTTPS from the cell"
    from_port   = 443
    to_port     = 443
    protocol    = "tcp"
    cidr_blocks = [var.cidr]
  }
  tags = local.tags
  lifecycle { create_before_destroy = true }
}

resource "aws_vpc_endpoint" "aws" {
  for_each            = toset(["bedrock-runtime", "ec2", "ecr.api", "ecr.dkr", "eks", "eks-auth", "elasticloadbalancing", "kms", "logs", "secretsmanager", "sts"])
  vpc_id              = aws_vpc.cell.id
  service_name        = "com.amazonaws.ap-south-1.${each.key}"
  vpc_endpoint_type   = "Interface"
  private_dns_enabled = true
  subnet_ids          = [aws_subnet.private[0].id]
  security_group_ids  = [aws_security_group.endpoints.id]
  tags                = merge(local.tags, { Name = "${var.name}-${each.key}" })
}

resource "aws_vpc_endpoint" "s3" {
  vpc_id            = aws_vpc.cell.id
  service_name      = "com.amazonaws.ap-south-1.s3"
  vpc_endpoint_type = "Gateway"
  route_table_ids   = [aws_route_table.private.id]
  tags              = merge(local.tags, { Name = "${var.name}-s3" })
}

resource "aws_flow_log" "cell" {
  vpc_id                   = aws_vpc.cell.id
  traffic_type             = "ALL"
  log_destination_type     = "s3"
  log_destination          = "${aws_s3_bucket.cell["audit"].arn}/network/"
  max_aggregation_interval = 600
  tags                     = local.tags
}
