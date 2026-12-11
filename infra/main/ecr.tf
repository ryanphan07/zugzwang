# Registry for the parser image, which later runs as an ECS task (D7).
# ECR private storage: $0.10 per GB-month; a static Go image is tens of MB,
# so a few images cost about $0.01 a month. Basic scan on push is free.
resource "aws_ecr_repository" "parser" {
  name                 = "zz-parser"
  image_tag_mutability = "IMMUTABLE"

  image_scanning_configuration {
    scan_on_push = true
  }

  encryption_configuration {
    encryption_type = "AES256"
  }
}

# Keep the last 5 tagged images; drop untagged layers after a day.
resource "aws_ecr_lifecycle_policy" "parser" {
  repository = aws_ecr_repository.parser.name
  policy = jsonencode({
    rules = [
      {
        rulePriority = 1
        description  = "Expire untagged images after 1 day"
        selection = {
          tagStatus   = "untagged"
          countType   = "sinceImagePushed"
          countUnit   = "days"
          countNumber = 1
        }
        action = { type = "expire" }
      },
      {
        rulePriority = 2
        description  = "Keep the last 5 images"
        selection = {
          tagStatus   = "any"
          countType   = "imageCountMoreThan"
          countNumber = 5
        }
        action = { type = "expire" }
      },
    ]
  })
}

# Registry for the engine image (D63): the labeler and the pinned Stockfish,
# run by the zz-engine Lambda function. Tagged with the commit that last
# changed the image's sources; terraform.yml's apply job creates this
# repository first, pushes the image, then creates or updates the function.
resource "aws_ecr_repository" "engine" {
  name                 = "zz-engine"
  image_tag_mutability = "IMMUTABLE"

  image_scanning_configuration {
    scan_on_push = true
  }

  encryption_configuration {
    encryption_type = "AES256"
  }
}

# Keep the last 3 images; drop untagged layers after a day.
resource "aws_ecr_lifecycle_policy" "engine" {
  repository = aws_ecr_repository.engine.name
  policy = jsonencode({
    rules = [
      {
        rulePriority = 1
        description  = "Expire untagged images after 1 day"
        selection = {
          tagStatus   = "untagged"
          countType   = "sinceImagePushed"
          countUnit   = "days"
          countNumber = 1
        }
        action = { type = "expire" }
      },
      {
        rulePriority = 2
        description  = "Keep the last 3 images"
        selection = {
          tagStatus   = "any"
          countType   = "imageCountMoreThan"
          countNumber = 3
        }
        action = { type = "expire" }
      },
    ]
  })
}

# Registry for the Spark month image (D69): spark/Dockerfile's task stage,
# run by the zz-spark Fargate task. Tagged with the commit that last changed
# the image's sources; terraform.yml's apply job creates this repository
# first, pushes the image, then applies the task definition that names it.
resource "aws_ecr_repository" "spark" {
  name                 = "zz-spark"
  image_tag_mutability = "IMMUTABLE"

  image_scanning_configuration {
    scan_on_push = true
  }

  encryption_configuration {
    encryption_type = "AES256"
  }
}

# Keep the last 3 images; drop untagged layers after a day.
resource "aws_ecr_lifecycle_policy" "spark" {
  repository = aws_ecr_repository.spark.name
  policy = jsonencode({
    rules = [
      {
        rulePriority = 1
        description  = "Expire untagged images after 1 day"
        selection = {
          tagStatus   = "untagged"
          countType   = "sinceImagePushed"
          countUnit   = "days"
          countNumber = 1
        }
        action = { type = "expire" }
      },
      {
        rulePriority = 2
        description  = "Keep the last 3 images"
        selection = {
          tagStatus   = "any"
          countType   = "imageCountMoreThan"
          countNumber = 3
        }
        action = { type = "expire" }
      },
    ]
  })
}
