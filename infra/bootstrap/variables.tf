variable "region" {
  description = "AWS region for everything Zugzwang creates (D8)."
  type        = string
  default     = "us-east-2"
}

variable "github_subject_prefix" {
  description = "Prefix of the GitHub OIDC sub claim. This repository uses immutable subjects (D44): owner@ownerID/repo@repoID. These are public IDs, not secrets. Re-read them with: gh api repos/ryanphan07/zugzwang/actions/oidc/customization/sub (field sub_claim_prefix)."
  type        = string
  default     = "repo:ryanphan07@94889760/zugzwang@1477695487"
}

variable "apply_environment" {
  description = "GitHub environment (with Ryan as required reviewer) that zz-apply is limited to."
  type        = string
  default     = "aws-apply"
}
