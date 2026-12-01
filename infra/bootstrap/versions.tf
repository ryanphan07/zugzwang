# Bootstrap root (D37): the one stack Ryan applies by hand, with his own
# credentials and local state. It creates what CI needs before CI can run
# Terraform: the state bucket, the GitHub OIDC provider and the two CI roles.
terraform {
  # 1.17.x: S3 native state locking (use_lockfile) has been GA since 1.11.
  required_version = "~> 1.17.2"

  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.74"
    }
  }
}

provider "aws" {
  region = var.region

  default_tags {
    tags = {
      Project   = "zugzwang"
      Stack     = "bootstrap"
      ManagedBy = "terraform"
    }
  }
}
