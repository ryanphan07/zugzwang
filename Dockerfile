# Parser image for the month parse on ECS Fargate (D45). CI builds and pushes it
# to ECR zz-parser on main; the task definition runs `zugzwang parse ...`.
FROM golang:1.27.5-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
COPY docs/embed.go docs/findings.md docs/
COPY docs/img/findings.svg docs/img/
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags "-s -w -X github.com/ryanphan07/zugzwang/internal/version.Version=${VERSION}" \
    -o /out/zugzwang ./cmd/zugzwang

# Static binary, CA certificates, /tmp, a non-root user and nothing else.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/zugzwang /zugzwang
WORKDIR /tmp
ENTRYPOINT ["/zugzwang"]
