# Lab 04 image: our alwayson binary + pinned stdio MCP servers.
# Reference only for layout: abox alwayson/image at e5ee3968 (not their binary).
#
# Build context MUST be a clean git archive of the exact SOURCE_COMMIT.
# Do not pass the working tree (secrets, untracked files, .git).
# See deploy/lab04/README.md and deploy/lab04/build-image.sh.

FROM --platform=$BUILDPLATFORM golang:1.27.4-alpine AS build
ARG TARGETOS TARGETARCH
ARG SOURCE_COMMIT=unknown
ARG BUILD_DATE=unknown
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath \
    -ldflags="-s -w -X github.com/dstekanov/alwayson-learn/internal/version.Version=lab04 -X github.com/dstekanov/alwayson-learn/internal/version.Commit=${SOURCE_COMMIT} -X github.com/dstekanov/alwayson-learn/internal/version.BuildDate=${BUILD_DATE}" \
    -o /alwayson ./cmd/alwayson

# Verified MCP binaries (index digests resolved 2026-12-09).
FROM ghcr.io/github/github-mcp-server:v2.3.0@sha256:f8ee4dedc7d5c8cb32854ab91cc92a31c55a8a5510708cf8742e9f9427588ca6 AS github
FROM quay.io/containers/kubernetes_mcp_server:v0.1.3@sha256:6347155616c49c78512114500688b50d275ddde7597b6a38cefe6f40a8c42c16 AS kubernetes

FROM alpine:3.21
RUN apk add --no-cache ca-certificates wget \
    && adduser -D -H -u 65532 -g '' alwayson
COPY --from=build /alwayson /usr/local/bin/alwayson
COPY --from=github /server/github-mcp-server /usr/local/bin/github-mcp-server
COPY --from=kubernetes /app/kubernetes-mcp-server /usr/local/bin/kubernetes-mcp-server
# COPY --chmod=0644 into a new path can leave the parent dir mode 0644 (no +x),
# which blocks non-root traversal. Create traversable dirs first.
RUN mkdir -p /etc/alwayson/prompts \
    && chmod 0755 /etc/alwayson /etc/alwayson/prompts
COPY --chmod=0644 deploy/lab04/k8s-mcp.toml /etc/alwayson/k8s-mcp.toml
COPY --chmod=0644 docs/chat-system-prompt.md /etc/alwayson/prompts/chat-system-prompt.md
COPY --chmod=0644 docs/reflection-system-prompt.md /etc/alwayson/prompts/reflection-system-prompt.md
ARG SOURCE_COMMIT=unknown
ARG BUILD_DATE=unknown
LABEL org.opencontainers.image.revision=$SOURCE_COMMIT \
      org.opencontainers.image.created=$BUILD_DATE \
      org.opencontainers.image.title="alwayson-lab04" \
      org.opencontainers.image.description="Lab 04 alwayson Pod image (local kind load only)"
USER 65532:65532
ENV HOME=/tmp
ENTRYPOINT ["/usr/local/bin/alwayson"]
