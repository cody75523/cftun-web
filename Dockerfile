# syntax=docker/dockerfile:1

# 1) Build Vue 3 frontend on native build host
FROM --platform=$BUILDPLATFORM node:22-alpine AS web-builder
WORKDIR /src/web
RUN npm install -g pnpm@10
COPY web/package.json web/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm build

# 2) Cross-compile Go single binary for the exact target architecture
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS go-builder
ARG TARGETOS
ARG TARGETARCH
ARG TARGETVARIANT
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY main.go web_embed.go ./
COPY internal/ ./internal/
COPY --from=web-builder /src/web/dist ./web/dist
RUN echo "Building cf-panel for TARGETOS=${TARGETOS} TARGETARCH=${TARGETARCH} TARGETVARIANT=${TARGETVARIANT}" && \
    test -n "$TARGETOS" && test -n "$TARGETARCH" && \
    CGO_ENABLED=0 GOOS="$TARGETOS" GOARCH="$TARGETARCH" GOARM="${TARGETVARIANT#v}" \
    go build -ldflags="-s -w" -o /out/cf-panel .

# 3) Pull matching-architecture official cloudflared binary
FROM --platform=$TARGETPLATFORM cloudflare/cloudflared:latest AS cloudflared-src

# 4) Minimal runtime image for target architecture
FROM --platform=$TARGETPLATFORM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app

COPY --from=go-builder /out/cf-panel /usr/local/bin/cf-panel
COPY --from=cloudflared-src /usr/local/bin/cloudflared /usr/local/bin/cloudflared

# Verify both binaries execute cleanly on the target architecture during CI build
RUN /usr/local/bin/cf-panel -version && /usr/local/bin/cloudflared --version

ENV CF_PANEL_ADDR=0.0.0.0:18787 \
    CF_PANEL_DATA=/app/data \
    TZ=Asia/Shanghai

VOLUME ["/app/data"]
EXPOSE 18787

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD wget -qO- http://127.0.0.1:18787/api/healthz >/dev/null 2>&1 || exit 1

ENTRYPOINT ["/usr/local/bin/cf-panel"]
