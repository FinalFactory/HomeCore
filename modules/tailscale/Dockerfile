ARG GO_VERSION=1.27.4
FROM golang:${GO_VERSION}-alpine AS builder
WORKDIR /src
COPY sdk/go ./sdk/go
COPY modules/tailscale ./modules/tailscale
WORKDIR /src/modules/tailscale
RUN go mod download && CGO_ENABLED=0 GOOS=linux go build -mod=readonly -trimpath -ldflags="-s -w" -o /out/tailscale-module ./cmd/tailscale-module

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=builder /out/tailscale-module /app/tailscale-module
COPY modules/tailscale/module.yaml /app/module.yaml
RUN mkdir -p /data/tailscale && chown 10001:10001 /data/tailscale
USER 10001
EXPOSE 8084
ENTRYPOINT ["/app/tailscale-module"]
