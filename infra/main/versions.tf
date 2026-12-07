# Main stack (D38): everything later Z2 sessions build on. Planned on every
# pull request and applied by CI only after Ryan approves the aws-apply
# environment (D39).
terraform {
  required_version = "~> 1.17.2"

  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.74"
    }
    # Zips the zugzwang package for Glue's --extra-py-files (D52).
    archive = {
      source  = "hashicorp/archive"
      version = "~> 2.7"
    }
  }

  # The bucket comes from infra/bootstrap's output, passed at init time
  # (-backend-config="bucket=..."), so no account-specific name is committed.
  # use_lockfile: S3 native locking (a .tflock object), no DynamoDB table.
  backend "s3" {
    key          = "main/terraform.tfstate"
    region       = "us-east-2"
    encrypt      = true
    use_lockfile = true
  }
}

provider "aws" {
  region = var.region

  default_tags {
    tags = {
      Project   = "zugzwang"
      Stack     = "main"
      ManagedBy = "terraform"
    }
  }
}

data "aws_caller_identity" "current" {}
data "aws_partition" "current" {}

locals {
  account_id = data.aws_caller_identity.current.account_id
  partition  = data.aws_partition.current.partition
}
