# VPC without a NAT gateway (D4, D7, D38). Everything here is free: VPC,
# subnets, route tables, internet gateway and the S3 gateway endpoint have no
# hourly or data charge. What would cost money is a public IPv4 address
# ($0.005 an hour each) or a NAT gateway; this file creates neither.
#
# Private subnets have no route to the internet at all; they reach S3 through
# the gateway endpoint. Public subnets route to the internet gateway, for the
# Z3 EC2 host, but do not hand out public IPs by default.

data "aws_availability_zones" "available" {
  state = "available"
}

locals {
  vpc_cidr = "10.40.0.0/16"
  azs      = slice(data.aws_availability_zones.available.names, 0, 2)
}

resource "aws_vpc" "main" {
  cidr_block           = local.vpc_cidr
  enable_dns_support   = true
  enable_dns_hostnames = true

  tags = { Name = "zz-vpc" }
}

# The default security group allows all traffic between its members; with no
# rules here, Terraform strips them so nothing can use it by accident.
resource "aws_default_security_group" "main" {
  vpc_id = aws_vpc.main.id
}

resource "aws_subnet" "public" {
  count = length(local.azs)

  vpc_id                  = aws_vpc.main.id
  availability_zone       = local.azs[count.index]
  cidr_block              = cidrsubnet(local.vpc_cidr, 8, count.index)
  map_public_ip_on_launch = false

  tags = { Name = "zz-public-${local.azs[count.index]}" }
}

resource "aws_subnet" "private" {
  count = length(local.azs)

  vpc_id            = aws_vpc.main.id
  availability_zone = local.azs[count.index]
  cidr_block        = cidrsubnet(local.vpc_cidr, 8, count.index + 10)

  tags = { Name = "zz-private-${local.azs[count.index]}" }
}

resource "aws_internet_gateway" "main" {
  vpc_id = aws_vpc.main.id

  tags = { Name = "zz-igw" }
}

# Public route table: the only route to the internet in this VPC.
resource "aws_route_table" "public" {
  vpc_id = aws_vpc.main.id

  route {
    cidr_block = "0.0.0.0/0"
    gateway_id = aws_internet_gateway.main.id
  }

  tags = { Name = "zz-public" }
}

resource "aws_route_table_association" "public" {
  count = length(aws_subnet.public)

  subnet_id      = aws_subnet.public[count.index].id
  route_table_id = aws_route_table.public.id
}

# Private route table: local VPC traffic and the S3 endpoint only.
resource "aws_route_table" "private" {
  vpc_id = aws_vpc.main.id

  tags = { Name = "zz-private" }
}

resource "aws_route_table_association" "private" {
  count = length(aws_subnet.private)

  subnet_id      = aws_subnet.private[count.index].id
  route_table_id = aws_route_table.private.id
}

# S3 gateway endpoint: private subnets reach S3 (data, Glue scripts, ECR's
# image layers) without a NAT gateway. Free. The default endpoint policy
# allows any bucket, because ECR layers live in AWS-owned buckets.
resource "aws_vpc_endpoint" "s3" {
  vpc_id            = aws_vpc.main.id
  service_name      = "com.amazonaws.${var.region}.s3"
  vpc_endpoint_type = "Gateway"
  route_table_ids   = [aws_route_table.private.id, aws_route_table.public.id]

  tags = { Name = "zz-s3" }
}
