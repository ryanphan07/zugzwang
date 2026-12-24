# The load test's image: the site and the seeder, built like the root Dockerfile.
# The build context is the repository root, so the root .dockerignore applies.
FROM golang:1.27.5-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/ ./cmd/zugzwang ./cmd/siteseed

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/zugzwang /out/siteseed /
WORKDIR /tmp
ENTRYPOINT ["/zugzwang"]
