# Engine image: the labeler (`zugzwang label`) and a pinned Stockfish (D59).
# make engine-image, make label and make engine-check build it from the
# repository root. The same image is the zz-engine Lambda function (D63):
# Terraform's image_config runs `zugzwang lambda` in place of the default
# command. Lambda runs it as its own least-privileged user, so every file
# here is world-readable and the binaries world-executable.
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

# Stockfish 19, the official Linux x86-64 release binary. Release 19 ships one
# "universal" x86-64 binary that picks its instruction set (AVX2, AVX-512, ...)
# at run time; Stockfish's release check requires the same search on every one
# (D59). Pinned by the archive's SHA-256 (GitHub's published digest) and the
# binary's SHA-256; a mismatch fails the build.
FROM debian:bookworm-slim AS stockfish
ADD --checksum=sha256:9defc0d4e55d49c65a6d042f3e571a39fcea499ade6dbe741b53b8c65e03611f \
    https://github.com/official-stockfish/Stockfish/releases/download/sf_19/stockfish-linux-x86-64-universal.tar.gz \
    /tmp/stockfish.tar.gz
RUN tar -xzf /tmp/stockfish.tar.gz -C /tmp stockfish/stockfish-linux-x86-64-universal stockfish/Copying.txt \
    && echo "0f83d24cc46d2c66c60f16001af5444873bc112b7d028594513426894c12da19  /tmp/stockfish/stockfish-linux-x86-64-universal" \
    | sha256sum -c -

# glibc (Stockfish links libc and libm), CA certificates (the Go AWS SDK needs
# them for the S3 reads on Lambda, D63), the two binaries, Stockfish's GPLv3
# licence, and a non-root user.
FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates && rm -rf /var/lib/apt/lists/*
COPY --from=stockfish /tmp/stockfish/stockfish-linux-x86-64-universal /usr/local/bin/stockfish
COPY --from=stockfish /tmp/stockfish/Copying.txt /usr/share/doc/stockfish/Copying.txt
COPY --from=build /out/zugzwang /usr/local/bin/zugzwang
ENV ZZ_STOCKFISH_PATH=/usr/local/bin/stockfish
USER 65532:65532
WORKDIR /tmp
ENTRYPOINT ["/usr/local/bin/zugzwang"]
