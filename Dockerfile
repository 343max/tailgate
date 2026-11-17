# syntax=docker/dockerfile:1

# ---------------------------------------------------------------------------
# Build stage: compile a fully static Linux binary. CGO_ENABLED=0 means the
# result needs no glibc, libssl or /lib at runtime, which lets us run on a
# minimal distroless base. tsnet does userspace networking, so no NET_ADMIN,
# no /dev/net/tun and no special capabilities are ever required.
#
# Multi-arch: buildx cross-compiles with the same Dockerfile, e.g.
#   docker buildx build --platform linux/amd64,linux/arm64 .
# TARGETOS/TARGETARCH are populated automatically by BuildKit.
# ---------------------------------------------------------------------------
FROM golang:1.27.4-alpine AS build

WORKDIR /src

# Dependencies first so source edits don't refetch the module cache.
# go.mod and go.sum are committed; no `go get` runs at build time.
COPY go.mod go.sum ./
RUN go mod download

COPY . .
ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build \
      -trimpath -ldflags "-s -w" \
      -o /out/tailgate .

# The state dir must be writable by the non-root user of the final image
# (distroless nonroot runs as uid/gid 65532).
RUN mkdir -p /out/var/lib/tailgate && chown 65532:65532 /out/var/lib/tailgate

# ---------------------------------------------------------------------------
# Final stage. gcr.io/distroless/static-debian12:nonroot already ships
# /etc/ssl/certs/ca-certificates.crt (the binary talks TLS to the headscale
# control server and to Let's Encrypt) and runs as the non-root `nonroot`
# user (uid 65532). No shell, no curl/wget, no package manager.
#
# main.go has no `version` package variable, so the version is stamped as a
# label rather than via -ldflags "-X main.version=…". Pass it with:
#   docker build --build-arg VERSION=$(git describe --tags --always --dirty) .
# ---------------------------------------------------------------------------
FROM gcr.io/distroless/static-debian12:nonroot

ARG VERSION=dev
LABEL org.opencontainers.image.version=${VERSION} \
      org.opencontainers.image.title="tailgate" \
      org.opencontainers.image.description="Publish a local upstream as browser-trusted HTTPS on a headscale tailnet"

ENV TAILGATE_STATE_DIR=/var/lib/tailgate

COPY --from=build /out/tailgate /tailgate
COPY --chown=65532:65532 --from=build /out/var/lib/tailgate /var/lib/tailgate

# Mount this as a named volume. It holds <state>/<name>/certs/<domain>.crt|.key
# (the cached Let's Encrypt cert) plus tsnet's profile data — the only state
# worth persisting. Node identity is throwaway (ephemeral preauth key + an
# in-memory store) by design and is not persisted.
VOLUME /var/lib/tailgate

# No EXPOSE on purpose: tailgate publishes nothing on the host or bridge
# network. The only listeners are the tailnet :443 (inside tsnet's userspace
# stack) and the loopback health address.

ENTRYPOINT ["/tailgate"]
