variable "region" {
  description = "AWS region for everything Zugzwang creates (D8)."
  type        = string
  default     = "us-east-2"
}

variable "github_repo" {
  description = "owner/name of the only repository whose workflows may assume the CI roles."
  type        = string
  default     = "ryanphan07/zugzwang"
}

variable "apply_environment" {
  description = "GitHub environment (with Ryan as required reviewer) that zz-apply is limited to."
  type        = string
  default     = "aws-apply"
}
