# syntax=docker/dockerfile:1

# 1) Build Vue 3 frontend
FROM --platform=$BUILDPLATFORM node:22-alpine AS web-builder
WORKDIR /src/web
RUN corepack enable
COPY web/package.json web/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm build

# 2) Build Go single binary with embedded frontend (supports linux/amd64, linux/arm64, etc.)
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS go-builder
ARG TARGETOS=linux
ARG TARGETARCH=amd64
WORKDIR /src
COPY go.mod ./
COPY main.go web_embed.go ./
COPY internal/ ./internal/
COPY --from=web-builder /src/web/dist ./web/dist
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -ldflags="-s -w" -o /out/cf-panel .

# 3) Pull matching-architecture official cloudflared binary
FROM cloudflare/cloudflared:latest AS cloudflared-src

# 4) Minimal runtime image
FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app

COPY --from=go-builder /out/cf-panel /usr/local/bin/cf-panel
COPY --from=cloudflared-src /usr/local/bin/cloudflared /usr/local/bin/cloudflared

ENV CF_PANEL_ADDR=0.0.0.0:18787 \
    CF_PANEL_DATA=/app/data \
    TZ=Asia/Shanghai

VOLUME ["/app/data"]
EXPOSE 18787

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD wget -qO- http://127.0.0.1:18787/api/system/overview >/dev/null 2>&1 || exit 1

ENTRYPOINT ["/usr/local/bin/cf-panel"]
