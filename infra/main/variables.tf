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
