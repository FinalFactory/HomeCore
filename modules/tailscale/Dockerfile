FROM golang:1.27-alpine AS builder
WORKDIR /src
COPY sdk/go ./sdk/go
COPY modules/tailscale ./modules/tailscale
WORKDIR /src/modules/tailscale
RUN CGO_ENABLED=0 GOOS=linux go build -mod=readonly -ldflags="-s -w" -o /out/tailscale-module ./cmd/tailscale-module

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=builder /out/tailscale-module /app/tailscale-module
COPY modules/tailscale/module.yaml /app/module.yaml
EXPOSE 8084
ENTRYPOINT ["/app/tailscale-module"]
