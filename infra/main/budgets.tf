# Budget alarms (D8, D38). AWS Budgets cannot alarm on the free plan's credit
# balance, and credits are a charge type a cost budget can include or exclude
# (IncludeCredit, default true, which would net usage to about $0). So this
# budget excludes credits and refunds: it measures gross usage, which is what
# the credits pay for, against the credit amount. Budgets with notifications
# only (no actions) are free.
#
# Limits: a budget resets every month and the provider offers no custom
# six-month period, so this catches a month that burns 25/50/75% of all
# credits, not a slow burn across months; AWS's own credit-balance emails and
# the Billing console's credits page cover that. Forecast alarms need about
# five weeks of history before they can fire.
resource "aws_budgets_budget" "credits" {
  name         = "zz-credits-monthly"
  budget_type  = "COST"
  limit_amount = format("%.2f", var.credit_usd)
  limit_unit   = "USD"
  time_unit    = "MONTHLY"

  cost_types {
    include_credit = false
    include_refund = false
  }

  dynamic "notification" {
    for_each = [25, 50, 75]
    content {
      comparison_operator        = "GREATER_THAN"
      threshold                  = notification.value
      threshold_type             = "PERCENTAGE"
      notification_type          = "ACTUAL"
      subscriber_email_addresses = [var.alarm_email]
    }
  }

  # The hard alarm: this month's usage is forecast to exceed all credits.
  notification {
    comparison_operator        = "GREATER_THAN"
    threshold                  = 100
    threshold_type             = "PERCENTAGE"
    notification_type          = "FORECASTED"
    subscriber_email_addresses = [var.alarm_email]
  }
}
