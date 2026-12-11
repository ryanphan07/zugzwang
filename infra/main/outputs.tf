# Names, not ARNs: ARNs carry the account ID, and plan output is public on
# this repository's Actions pages.
output "data_bucket" {
  value = aws_s3_bucket.this["data"].bucket
}

output "glue_bucket" {
  value = aws_s3_bucket.this["glue"].bucket
}

output "parser_repository" {
  value = aws_ecr_repository.parser.name
}

output "vpc_id" {
  value = aws_vpc.main.id
}

output "private_subnet_ids" {
  value = aws_subnet.private[*].id
}

output "public_subnet_ids" {
  value = aws_subnet.public[*].id
}

output "glue_role_name" {
  value = aws_iam_role.glue.name
}

output "engine_role_name" {
  value = aws_iam_role.engine.name
}

output "engine_repository" {
  value = aws_ecr_repository.engine.name
}

output "engine_function_name" {
  value = one(aws_lambda_function.engine[*].function_name)
}

output "ecs_cluster" {
  value = aws_ecs_cluster.zz.name
}

output "parse_task_family" {
  value = aws_ecs_task_definition.parse.family
}

output "spark_repository" {
  value = aws_ecr_repository.spark.name
}

output "spark_task_family" {
  value = one(aws_ecs_task_definition.spark[*].family)
}

output "spark_role_name" {
  value = aws_iam_role.spark.name
}

output "parse_security_group_id" {
  value = aws_security_group.parse.id
}

output "parse_secret_parameters" {
  value = [for p in aws_ssm_parameter.parse : p.name]
}

output "glue_job_name" {
  value = one(aws_glue_job.month[*].name)
}

output "glue_database" {
  value = aws_glue_catalog_database.zz.name
}

output "athena_workgroup" {
  value = aws_athena_workgroup.zz.name
}
