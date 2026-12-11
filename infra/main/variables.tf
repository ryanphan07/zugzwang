variable "region" {
  description = "AWS region (D8)."
  type        = string
  default     = "us-east-2"
}

variable "alarm_email" {
  description = "Address the budget alarms email. Set as TF_VAR_alarm_email from the GitHub secret ZZ_ALARM_EMAIL; never committed."
  type        = string
  sensitive   = true

  validation {
    condition     = can(regex("^[^@\\s]+@[^@\\s]+\\.[^@\\s]+$", var.alarm_email))
    error_message = "alarm_email must be an email address."
  }
}

variable "credit_usd" {
  description = "Free-plan credits the alarms are measured against: the USD 100 every new account gets (D38). Raise it if earned credits are added."
  type        = number
  default     = 100
}

variable "parser_image_tag" {
  description = "Tag of the zz-parser image the parse task runs: the commit SHA that last changed the parser's sources, computed and pushed by terraform.yml (D45)."
  type        = string

  validation {
    condition     = can(regex("^[0-9a-f]{40}$", var.parser_image_tag))
    error_message = "parser_image_tag must be a full git commit SHA."
  }
}

variable "glue_job_enabled" {
  description = "Create the Glue job zz-month. False because AWS denies Glue CreateJob for this account (AccessDeniedException, support case 179661965000557; D57). Set true when AWS lifts the denial."
  type        = bool
  default     = false
}

variable "engine_image_tag" {
  description = "Tag of the zz-engine image the Lambda function runs: the commit SHA that last changed the engine image's sources, computed and pushed by terraform.yml (D63)."
  type        = string

  validation {
    condition     = can(regex("^[0-9a-f]{40}$", var.engine_image_tag))
    error_message = "engine_image_tag must be a full git commit SHA."
  }
}

variable "engine_lambda_enabled" {
  description = "Create the zz-engine Lambda function and its log group (D63). Set false if AWS denies Lambda CreateFunction for this account, as it denied Glue jobs (D57)."
  type        = bool
  default     = true
}

variable "spark_image_tag" {
  description = "Tag of the zz-spark image the Spark month task runs: the commit SHA that last changed the image's sources, computed and pushed by terraform.yml (D69)."
  type        = string

  validation {
    condition     = can(regex("^[0-9a-f]{40}$", var.spark_image_tag))
    error_message = "spark_image_tag must be a full git commit SHA."
  }
}

variable "spark_task_enabled" {
  description = "Create the zz-spark task definition and its log group (D68). The ECR repository and the roles stay either way."
  type        = bool
  default     = true
}
