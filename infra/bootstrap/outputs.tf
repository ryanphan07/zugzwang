# Copy these into GitHub (infra/bootstrap/README.md says where). They hold the
# account ID, so they live in GitHub variables, never in the repository.
output "state_bucket" {
  description = "GitHub repository variable ZZ_TF_STATE_BUCKET."
  value       = aws_s3_bucket.state.bucket
}

output "plan_role_arn" {
  description = "GitHub repository variable ZZ_PLAN_ROLE_ARN."
  value       = aws_iam_role.plan.arn
}

output "apply_role_arn" {
  description = "GitHub variable ZZ_APPLY_ROLE_ARN in the aws-apply environment."
  value       = aws_iam_role.apply.arn
}

output "workload_boundary_arn" {
  description = "Permissions boundary every role created by infra/main must carry."
  value       = aws_iam_policy.workload_boundary.arn
}
