# Secrets for the month parse task (D45). Terraform creates the two
# SecureString parameters with a placeholder only; Ryan sets the real values by
# hand with `aws ssm put-parameter --overwrite`. value_wo is write-only: it is
# sent once at creation and never stored in state, and because its version
# never changes, Terraform never overwrites Ryan's value. The placeholder is
# "change-me", which internal/config rejects for both variables, so a task
# started before Ryan's step fails fast instead of hashing with a known salt.
#
# Standard parameters and the AWS managed key aws/ssm are free.

locals {
  parse_secrets = ["ZZ_PLAYER_SALT", "ZZ_CONTACT_EMAIL"]
}

resource "aws_ssm_parameter" "parse" {
  for_each = toset(local.parse_secrets)

  name             = "/zz/${each.value}"
  description      = "Zugzwang parse task secret, set by hand (D45). Placeholder until then."
  type             = "SecureString"
  tier             = "Standard"
  value_wo         = "change-me"
  value_wo_version = 1
}
