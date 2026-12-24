# The public address of the live host (host.tf): a CloudFront distribution in
# front of the site. Behind live_host_enabled like the rest.
#
#   visitor --HTTPS--> CloudFront --HTTP, inside AWS--> VPC origin --> host:8080
#
# A VPC origin is a network interface that CloudFront puts into the host's
# subnet, so requests reach the host's private address and the host needs no
# port open to the internet. AWS documents it for private subnets, but its guide
# also moves a running origin first and makes the subnet private afterwards, so
# the public subnet here is not ruled out:
# https://docs.aws.amazon.com/AmazonCloudFront/latest/DeveloperGuide/private-content-vpc-origins.html
#
# No access logs: they would hold query strings, and the sign-in callback
# carries an authorization code there. The site logs routes only.
#
# Costs: free up to CloudFront's monthly allowance; VPC origins and the
# certificate are free. The rows for docs/budget.md are in docs/pending/.

variable "live_domain" {
  description = "A domain of Ryan's for the live site, such as chess.example.com. Empty: the free CloudFront address. When set, the first apply requests a certificate and prints live_dns_records; once those records exist, the next apply moves the site to the domain."
  type        = string
  default     = ""

  validation {
    condition     = var.live_domain == "" || can(regex("^([a-z0-9]([a-z0-9-]*[a-z0-9])?\\.)+[a-z]{2,}$", var.live_domain))
    error_message = "live_domain must be a lowercase host name with no https:// and no path."
  }
}

output "live_site_url" {
  description = "Where players open the site; null while live_host_enabled is false."
  value       = var.live_host_enabled ? local.live_site_url : null
}

output "live_dns_records" {
  description = "The DNS records to create for live_domain, all of them at once. Leave them in place: AWS renews the certificate through the first."
  value = concat(
    flatten([for c in aws_acm_certificate.live : [
      for o in c.domain_validation_options : {
        purpose = "proves the domain is yours, for the certificate"
        type    = o.resource_record_type
        name    = o.resource_record_name
        value   = o.resource_record_value
      }
    ]]),
    [for c in aws_acm_certificate.live : {
      purpose = "sends visitors to the site; without a subdomain, use your DNS provider's ALIAS or flattened CNAME"
      type    = "CNAME"
      name    = var.live_domain
      value   = one(aws_cloudfront_distribution.live[*].domain_name)
    }],
  )
}

locals {
  live_site_port = 8080

  # CloudFront refuses a certificate that is not issued yet, and AWS issues it
  # only after Ryan has created the DNS record. Until then everything stays on
  # the free address.
  live_domain_ready = try(aws_acm_certificate.live[0].status == "ISSUED", false)

  # What cookies and the Lichess redirect are built from, so sign-in works under
  # this one address. join() gives "" while the switch is off.
  live_site_url = (
    var.live_base_url != "" ? var.live_base_url :
    local.live_domain_ready ? "https://${var.live_domain}" :
    "https://${join("", aws_cloudfront_distribution.live[*].domain_name)}"
  )
}

# ---- Way in to the host -------------------------------------------------------

resource "aws_cloudfront_vpc_origin" "live" {
  count = var.live_host_enabled ? 1 : 0

  vpc_origin_endpoint_config {
    name                   = "zz-live-${aws_instance.live[0].id}"
    arn                    = aws_instance.live[0].arn
    http_port              = local.live_site_port
    https_port             = 443 # required, not used
    origin_protocol_policy = "http-only"

    origin_ssl_protocols {
      items    = ["TLSv1.2"]
      quantity = 1
    }
  }

  lifecycle {
    # AWS does not let a VPC origin change while a distribution uses it. So a new
    # machine gets a new one, the distribution moves over, and the old one goes.
    # Terraform then also creates the new machine before it removes the old one;
    # the data disk still moves only after the old machine has stopped.
    create_before_destroy = true
    replace_triggered_by  = [aws_instance.live[count.index].id]
  }
}

# CloudFront makes this group in the VPC with the first VPC origin, and AWS
# reserves the name.
data "aws_security_group" "cloudfront" {
  count = var.live_host_enabled ? 1 : 0

  vpc_id = aws_vpc.main.id
  filter {
    name   = "group-name"
    values = ["CloudFront-VPCOrigins-Service-SG*"]
  }

  depends_on = [aws_cloudfront_vpc_origin.live]
}

# The only way in. Not CloudFront's managed prefix list: that holds the addresses
# of everyone's distributions, and this host has a public address, so a
# stranger's distribution could reach the site and send any visitor address.
resource "aws_vpc_security_group_ingress_rule" "live_site" {
  count = var.live_host_enabled ? 1 : 0

  security_group_id            = aws_security_group.live[0].id
  description                  = "The site, only from CloudFront VPC origins in this account"
  ip_protocol                  = "tcp"
  from_port                    = local.live_site_port
  to_port                      = local.live_site_port
  referenced_security_group_id = data.aws_security_group.cloudfront[0].id
}

# ---- Distribution ---------------------------------------------------------------

# CachingDisabled does more than skip the cache. Under other policies CloudFront
# keeps error pages for 10 seconds even when they say no-store, and may answer
# simultaneous visitors with one response. Both would hand one visitor's page,
# session cookie included, to another:
# https://docs.aws.amazon.com/AmazonCloudFront/latest/DeveloperGuide/HTTPStatusCodes.html
#
# AWS's managed policies have the same IDs in every account:
# https://docs.aws.amazon.com/AmazonCloudFront/latest/DeveloperGuide/using-managed-cache-policies.html
locals {
  caching_disabled  = "4135ea2d-6df8-44a3-9df3-4b5a84be39ad"
  caching_optimized = "658327ea-f89d-4fab-a63d-7e88639e58f6"
}

# Everything the visitor sent, plus two facts only CloudFront knows. AWS's
# managed policy would add the visitor's city and coordinates.
resource "aws_cloudfront_origin_request_policy" "live" {
  count = var.live_host_enabled ? 1 : 0

  name    = "zz-live"
  comment = "All of the request, the visitor's address and TLS version."

  headers_config {
    header_behavior = "allViewerAndWhitelistCloudFront"
    headers {
      items = ["CloudFront-Viewer-Address", "CloudFront-Viewer-TLS"]
    }
  }
  cookies_config {
    cookie_behavior = "all"
  }
  query_strings_config {
    query_string_behavior = "all"
  }
}

resource "aws_cloudfront_distribution" "live" {
  count = var.live_host_enabled ? 1 : 0

  comment         = "zz-live"
  enabled         = true
  is_ipv6_enabled = true
  http_version    = "http2and3"
  price_class     = "PriceClass_100" # North America and Europe; others are served from there
  aliases         = local.live_domain_ready ? [var.live_domain] : []

  origin {
    origin_id   = "site"
    domain_name = aws_instance.live[0].private_dns

    vpc_origin_config {
      vpc_origin_id = aws_cloudfront_vpc_origin.live[0].id
      # Longer than the site's own limit (WriteTimeout in internal/web/serve.go):
      # a sign-in may wait for Lichess, and CloudFront sends a request again when
      # it gives up on the first.
      origin_read_timeout = 100
    }
  }

  # Pages: never cached.
  default_cache_behavior {
    target_origin_id         = "site"
    viewer_protocol_policy   = "redirect-to-https"
    allowed_methods          = ["GET", "HEAD", "OPTIONS", "PUT", "POST", "PATCH", "DELETE"]
    cached_methods           = ["GET", "HEAD"]
    cache_policy_id          = local.caching_disabled
    origin_request_policy_id = aws_cloudfront_origin_request_policy.live[0].id
  }

  # Cached for as long as the site's Cache-Control says. No origin request
  # policy, so no cookie is sent along.
  ordered_cache_behavior {
    path_pattern           = "/static/*"
    target_origin_id       = "site"
    viewer_protocol_policy = "redirect-to-https"
    allowed_methods        = ["GET", "HEAD"]
    cached_methods         = ["GET", "HEAD"]
    cache_policy_id        = local.caching_optimized
    compress               = true
  }

  # On its free address CloudFront always accepts TLS 1.0 and up, whatever is
  # set here. The site refuses anything below 1.2 itself (internal/web).
  viewer_certificate {
    cloudfront_default_certificate = !local.live_domain_ready
    acm_certificate_arn            = local.live_domain_ready ? aws_acm_certificate.live[0].arn : null
    ssl_support_method             = local.live_domain_ready ? "sni-only" : null
    minimum_protocol_version       = local.live_domain_ready ? "TLSv1.2_2021" : "TLSv1"
  }

  restrictions {
    geo_restriction {
      restriction_type = "none"
    }
  }

  tags = { Name = "zz-live" }
}

# ---- Certificate for live_domain ----------------------------------------------------

# There is no aws_acm_certificate_validation on purpose: it would hold the apply
# open until the DNS record exists, and the record is known only after an apply.
resource "aws_acm_certificate" "live" {
  count = var.live_host_enabled && var.live_domain != "" ? 1 : 0

  region            = "us-east-1" # the only region CloudFront takes certificates from
  domain_name       = var.live_domain
  validation_method = "DNS"

  tags = { Name = "zz-live" }

  lifecycle {
    create_before_destroy = true # the distribution uses the old one until then
  }
}
