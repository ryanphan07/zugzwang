# GitHub Actions' OIDC identity provider: workflows exchange a short-lived
# GitHub token for temporary AWS credentials, so no access key is stored in
# GitHub. Free. AWS validates GitHub's certificate itself, so no thumbprint is
# pinned.
resource "aws_iam_openid_connect_provider" "github" {
  url            = "https://token.actions.githubusercontent.com"
  client_id_list = ["sts.amazonaws.com"]
}
