# What the CI and workload roles may do (roles.tf). Mocked provider and plan
# only: no credentials, no AWS call, nothing created. Run: terraform test

mock_provider "aws" {
  override_during = plan

  mock_data "aws_caller_identity" {
    defaults = { account_id = "123456789012" }
  }
  mock_data "aws_partition" {
    defaults = { partition = "aws" }
  }
  mock_data "aws_iam_policy_document" {
    defaults = { json = "{}" }
  }
  mock_resource "aws_iam_policy" {
    defaults = { arn = "arn:aws:iam::123456789012:policy/zz/zz-workload-boundary" }
  }
}

run "permissions" {
  command = plan

  assert {
    condition = toset(flatten([
      for s in data.aws_iam_policy_document.apply_iam.statement : [for c in s.condition : c.values] if contains(s.actions, "iam:PassRole")
    ])) == toset(["glue.amazonaws.com", "lambda.amazonaws.com", "ecs-tasks.amazonaws.com", "ec2.amazonaws.com", "scheduler.amazonaws.com"])
    error_message = "zz-apply may hand roles to these five services only."
  }
  assert {
    condition = alltrue([
      for s in concat(data.aws_iam_policy_document.apply_iam.statement, data.aws_iam_policy_document.workload_boundary.statement) :
      s.resources == toset(["arn:aws:iam::123456789012:role/zz/*"]) && length(s.condition) == 1 if contains(s.actions, "iam:PassRole")
    ])
    error_message = "Only roles under /zz/ may be passed, and only to named services."
  }

  # ---- The workload boundary

  assert {
    condition = toset(flatten([
      for s in data.aws_iam_policy_document.workload_boundary.statement : [for a in s.actions : a if startswith(a, "iam:")]
    ])) == toset(["iam:PassRole"])
    error_message = "A workload may never do anything in IAM but pass a role."
  }
  assert {
    condition = {
      for s in data.aws_iam_policy_document.workload_boundary.statement : s.sid => [s.actions, s.resources, flatten([for c in s.condition : c.values])]
      if contains(["ScheduleStartsTasks", "SchedulePassesTaskRoles", "PublishAlerts"], s.sid)
      } == {
      ScheduleStartsTasks = [
        toset(["ecs:RunTask"]),
        toset(["arn:aws:ecs:us-east-2:123456789012:task-definition/zz-*:*"]),
        ["arn:aws:ecs:us-east-2:123456789012:cluster/zz"],
      ]
      SchedulePassesTaskRoles = [
        toset(["iam:PassRole"]),
        toset(["arn:aws:iam::123456789012:role/zz/*"]),
        ["ecs-tasks.amazonaws.com"],
      ]
      PublishAlerts = [
        toset(["sns:Publish"]),
        toset(["arn:aws:sns:us-east-2:123456789012:zz-*"]),
        [],
      ]
    }
    error_message = "The schedule and alert permissions must stay limited to zz-* names in this account and region."
  }
}
