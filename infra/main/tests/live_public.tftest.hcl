# The live site's public address (live_public.tf). Mocked providers and plan
# only: no credentials, no AWS call, nothing created. Run: terraform test

mock_provider "aws" {
  override_during = plan

  mock_data "aws_availability_zones" {
    defaults = { names = ["us-east-2a", "us-east-2b"] }
  }
  mock_data "aws_iam_policy_document" {
    defaults = { json = "{}" }
  }
  mock_data "aws_caller_identity" {
    defaults = { account_id = "123456789012" }
  }
  mock_data "aws_partition" {
    defaults = { partition = "aws" }
  }
  mock_resource "aws_iam_role" {
    defaults = { arn = "arn:aws:iam::123456789012:role/zz/mock" }
  }
  mock_resource "aws_ecs_cluster" {
    defaults = { arn = "arn:aws:ecs:us-east-2:123456789012:cluster/zz" }
  }
  mock_resource "aws_ecs_task_definition" {
    defaults = { arn = "arn:aws:ecs:us-east-2:123456789012:task-definition/mock:1" }
  }
  mock_resource "aws_ecr_repository" {
    defaults = {
      arn            = "arn:aws:ecr:us-east-2:123456789012:repository/mock"
      repository_url = "123456789012.dkr.ecr.us-east-2.amazonaws.com/mock"
    }
  }
  mock_resource "aws_ssm_parameter" {
    defaults = { arn = "arn:aws:ssm:us-east-2:123456789012:parameter/zz/mock" }
  }
  mock_resource "aws_instance" {
    defaults = {
      id          = "i-0mock"
      arn         = "arn:aws:ec2:us-east-2:123456789012:instance/i-0mock"
      private_ip  = "10.40.0.10"
      private_dns = "ip-10-40-0-10.us-east-2.compute.internal"
    }
  }
  mock_resource "aws_cloudfront_vpc_origin" {
    defaults = { id = "vo_mock" }
  }
  mock_resource "aws_cloudfront_distribution" {
    defaults = { domain_name = "d111111abcdef8.cloudfront.net" }
  }
  mock_resource "aws_vpc_security_group_ingress_rule" {
    defaults = { id = "sgr-in" }
  }
  mock_resource "aws_vpc_security_group_egress_rule" {
    defaults = { id = "sgr-out" }
  }
}

mock_provider "archive" {
  override_during = plan
}

variables {
  alarm_email      = "test@example.com"
  parser_image_tag = "0000000000000000000000000000000000000000"
  engine_image_tag = "0000000000000000000000000000000000000000"
  spark_image_tag  = "0000000000000000000000000000000000000000"
}

run "off_creates_nothing" {
  command = plan

  variables {
    live_host_enabled = false
    live_domain       = "chess.example.com" # must not matter while the switch is off
  }

  assert {
    condition     = length(aws_cloudfront_distribution.live) == 0 && length(aws_cloudfront_vpc_origin.live) == 0 && length(aws_cloudfront_origin_request_policy.live) == 0
    error_message = "No distribution, VPC origin or policy while the switch is off."
  }
  assert {
    condition     = length(aws_acm_certificate.live) == 0
    error_message = "No certificate while the switch is off."
  }
  assert {
    condition     = length(aws_vpc_security_group_ingress_rule.live_site) == 0
    error_message = "No inbound rule while the switch is off."
  }
  assert {
    condition     = output.live_site_url == null && length(output.live_dns_records) == 0
    error_message = "No address and no DNS records while the switch is off."
  }
}

run "on_without_a_domain" {
  command = plan

  variables {
    live_host_enabled = true
  }

  # ---- Only CloudFront gets in, and only to the site

  assert {
    condition = [for r in aws_vpc_security_group_ingress_rule.live_site :
      [r.ip_protocol, tostring(r.from_port), tostring(r.to_port)]
    ] == [["tcp", "8080", "8080"]]
    error_message = "The one inbound rule is TCP 8080."
  }
  assert {
    condition = alltrue([for r in aws_vpc_security_group_ingress_rule.live_site :
      r.cidr_ipv4 == null && r.cidr_ipv6 == null && r.prefix_list_id == null
    ])
    error_message = "No address range may be let in, not even CloudFront's: other people's distributions use it too."
  }
  assert {
    condition = (
      aws_vpc_security_group_rules_exclusive.live[0].ingress_rule_ids == toset(["sgr-in"])
      && aws_vpc_security_group_rules_exclusive.live[0].egress_rule_ids == toset(["sgr-out"])
    )
    error_message = "Every rule beyond the two written here must be removed."
  }
  # The group exists only after the VPC origin does, so a plan does not know its
  # ID, and the rule's source is read from the file instead.
  assert {
    condition     = can(regex("\\sreferenced_security_group_id\\s+=\\s+data\\.aws_security_group\\.cloudfront\\[0\\]\\.id\n", file("${path.module}/live_public.tf")))
    error_message = "The inbound rule must name CloudFront's group as its source."
  }
  assert {
    condition     = one([for f in data.aws_security_group.cloudfront[0].filter : f.values if f.name == "group-name"]) == toset(["CloudFront-VPCOrigins-Service-SG*"])
    error_message = "The rule must point at the group that CloudFront manages."
  }

  # ---- The way from CloudFront to the site

  assert {
    condition = (
      aws_cloudfront_vpc_origin.live[0].vpc_origin_endpoint_config[0].arn == "arn:aws:ec2:us-east-2:123456789012:instance/i-0mock"
      && aws_cloudfront_vpc_origin.live[0].vpc_origin_endpoint_config[0].http_port == 8080
      && aws_cloudfront_vpc_origin.live[0].vpc_origin_endpoint_config[0].origin_protocol_policy == "http-only"
    )
    error_message = "The VPC origin must be the host's port 8080."
  }
  assert {
    condition = alltrue([for o in aws_cloudfront_distribution.live[0].origin :
      o.vpc_origin_config[0].vpc_origin_id == "vo_mock" && o.vpc_origin_config[0].origin_read_timeout > 90
      && length(o.custom_origin_config) == 0 && o.domain_name == "ip-10-40-0-10.us-east-2.compute.internal"
    ])
    error_message = "The distribution must use the VPC origin and wait longer than the site's own 90 seconds."
  }

  # ---- What visitors get

  assert {
    condition     = aws_cloudfront_distribution.live[0].default_cache_behavior[0].cache_policy_id == "4135ea2d-6df8-44a3-9df3-4b5a84be39ad"
    error_message = "Pages must use CachingDisabled: other policies can hand one visitor's error page and cookie to another."
  }
  assert {
    condition = (
      aws_cloudfront_distribution.live[0].default_cache_behavior[0].viewer_protocol_policy == "redirect-to-https"
      && alltrue([for b in aws_cloudfront_distribution.live[0].ordered_cache_behavior : b.viewer_protocol_policy == "redirect-to-https"])
    )
    error_message = "HTTP must be redirected to HTTPS everywhere."
  }
  assert {
    condition     = contains(aws_cloudfront_distribution.live[0].default_cache_behavior[0].allowed_methods, "POST")
    error_message = "The site's forms need POST."
  }
  assert {
    condition = [for b in aws_cloudfront_distribution.live[0].ordered_cache_behavior :
      [b.path_pattern, b.cache_policy_id, coalesce(b.origin_request_policy_id, "none")]
    ] == [["/static/*", "658327ea-f89d-4fab-a63d-7e88639e58f6", "none"]]
    error_message = "Only /static/* is cached, and it gets no cookies."
  }
  assert {
    condition = (
      aws_cloudfront_origin_request_policy.live[0].cookies_config[0].cookie_behavior == "all"
      && aws_cloudfront_origin_request_policy.live[0].query_strings_config[0].query_string_behavior == "all"
      && aws_cloudfront_origin_request_policy.live[0].headers_config[0].header_behavior == "allViewerAndWhitelistCloudFront"
      && aws_cloudfront_origin_request_policy.live[0].headers_config[0].headers[0].items == toset(["CloudFront-Viewer-Address", "CloudFront-Viewer-TLS"])
    )
    error_message = "Pages need every cookie, query string and header, and CloudFront's word on the visitor."
  }
  assert {
    condition     = aws_cloudfront_distribution.live[0].http_version == "http2and3"
    error_message = "HTTP/2 and HTTP/3 must be on."
  }
  assert {
    condition     = length(aws_cloudfront_distribution.live[0].logging_config) == 0
    error_message = "No access logs: they would hold the callback's authorization code."
  }

  # ---- One address, found without anyone copying it

  assert {
    condition = {
      for e in jsondecode(aws_ecs_task_definition.live["site"].container_definitions)[0].environment : e.name => e.value
      if contains(["ZZ_BASE_URL", "ZZ_LISTEN", "ZZ_BEHIND_CLOUDFRONT"], e.name)
      } == {
      ZZ_BASE_URL          = "https://d111111abcdef8.cloudfront.net"
      ZZ_LISTEN            = "10.40.0.10:8080"
      ZZ_BEHIND_CLOUDFRONT = "true"
    }
    error_message = "The site must take its address from the distribution and listen on the host's private address."
  }
  assert {
    condition     = output.live_site_url == "https://d111111abcdef8.cloudfront.net" && length(output.live_dns_records) == 0
    error_message = "The output is the free address, and there is no DNS to set up."
  }
  assert {
    condition     = length(aws_acm_certificate.live) == 0 && length(aws_cloudfront_distribution.live[0].aliases) == 0 && aws_cloudfront_distribution.live[0].viewer_certificate[0].cloudfront_default_certificate
    error_message = "Without a domain there is no certificate of our own and no alias."
  }
}

run "domain_waits_for_its_certificate" {
  command = plan

  variables {
    live_host_enabled = true
    live_domain       = "chess.example.com"
  }

  override_resource {
    override_during = plan
    target          = aws_acm_certificate.live[0]
    values = {
      status = "PENDING_VALIDATION"
      domain_validation_options = [{
        domain_name           = "chess.example.com"
        resource_record_name  = "_proof.chess.example.com."
        resource_record_type  = "CNAME"
        resource_record_value = "_value.acm-validations.aws."
      }]
    }
  }

  assert {
    condition     = aws_acm_certificate.live[0].region == "us-east-1" && aws_acm_certificate.live[0].validation_method == "DNS" && aws_acm_certificate.live[0].domain_name == "chess.example.com"
    error_message = "The certificate must be in us-east-1 with DNS validation."
  }
  assert {
    condition = [for r in output.live_dns_records : [r.type, r.name, r.value]] == [
      ["CNAME", "_proof.chess.example.com.", "_value.acm-validations.aws."],
      ["CNAME", "chess.example.com", "d111111abcdef8.cloudfront.net"],
    ]
    error_message = "The output must give both DNS records to create."
  }
  assert {
    condition     = length(aws_cloudfront_distribution.live[0].aliases) == 0 && output.live_site_url == "https://d111111abcdef8.cloudfront.net"
    error_message = "The site must stay on the free address until the certificate is issued."
  }
}

run "domain_with_its_certificate" {
  command = plan

  variables {
    live_host_enabled = true
    live_domain       = "chess.example.com"
  }

  override_resource {
    override_during = plan
    target          = aws_acm_certificate.live[0]
    values = {
      arn                       = "arn:aws:acm:us-east-1:123456789012:certificate/mock"
      status                    = "ISSUED"
      domain_validation_options = []
    }
  }

  assert {
    condition = (
      aws_cloudfront_distribution.live[0].aliases == toset(["chess.example.com"])
      && aws_cloudfront_distribution.live[0].viewer_certificate[0].acm_certificate_arn == "arn:aws:acm:us-east-1:123456789012:certificate/mock"
      && aws_cloudfront_distribution.live[0].viewer_certificate[0].ssl_support_method == "sni-only"
      && aws_cloudfront_distribution.live[0].viewer_certificate[0].minimum_protocol_version == "TLSv1.2_2021"
    )
    error_message = "The domain needs its alias, its certificate and TLS 1.2 or newer."
  }
  assert {
    condition = one([
      for e in jsondecode(aws_ecs_task_definition.live["site"].container_definitions)[0].environment : e.value if e.name == "ZZ_BASE_URL"
    ]) == "https://chess.example.com" && output.live_site_url == "https://chess.example.com"
    error_message = "Sign-in must work under the domain once it is ready."
  }
}

run "refuses_a_domain_with_a_scheme" {
  command = plan

  variables {
    live_domain = "https://chess.example.com"
  }

  expect_failures = [var.live_domain]
}
