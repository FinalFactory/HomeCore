ARG GO_VERSION=1.27.4
# Stage 1: Build React Web UI
FROM node:22-alpine AS web-builder
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

# Stage 2: Build Go Core binary
FROM golang:${GO_VERSION}-alpine AS go-builder
WORKDIR /src
COPY sdk/go ./sdk/go
COPY core ./core
WORKDIR /src/core
# Release builds pass --build-arg APP_VERSION=<tag>; without it the version in the source is used.
ARG APP_VERSION=
RUN go mod download && CGO_ENABLED=0 GOOS=linux go build -mod=readonly -trimpath \
    -ldflags="-s -w ${APP_VERSION:+-X github.com/homecore/homecore/core/internal/version.AppVersion=${APP_VERSION}}" \
    -o /out/homecore ./cmd/homecore

# Stage 3: Minimal runtime image (~25 MB)
FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata su-exec
WORKDIR /app
COPY --from=go-builder /out/homecore /app/homecore
COPY --from=web-builder /src/web/dist /app/web/dist
COPY core/entrypoint.sh /app/entrypoint.sh
COPY skins/ /app/skins/
COPY modules/mail/module.yaml /app/modules/mail/module.yaml
COPY modules/calendar/module.yaml /app/modules/calendar/module.yaml
COPY modules/llm-sorter/module.yaml /app/modules/llm-sorter/module.yaml
COPY modules/tailscale/module.yaml /app/modules/tailscale/module.yaml
COPY modules/finance/module.yaml /app/modules/finance/module.yaml
COPY modules/accounting/module.yaml /app/modules/accounting/module.yaml
RUN sed -i 's/\r$//' /app/entrypoint.sh && chmod 0755 /app/entrypoint.sh \
    && addgroup -g 10001 homecore && adduser -D -H -u 10001 -G homecore homecore \
    && mkdir -p /data/nats && chown -R 10001:10001 /data

ENV HOMECORE_ADDR=:8080 \
    HOMECORE_SKINS_DIR=/app/skins \
    HOMECORE_WEB_DIR=/app/web/dist \
    HOMECORE_MODULES_DIR=/app/modules \
    HOMECORE_NATS_DIR=/data/nats

EXPOSE 8080 4222
ENTRYPOINT ["/app/entrypoint.sh"]
