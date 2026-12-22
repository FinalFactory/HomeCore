ARG GO_VERSION=1.27.4
FROM golang:${GO_VERSION}-alpine AS builder
WORKDIR /src
COPY sdk/go ./sdk/go
COPY modules/accounting ./modules/accounting
WORKDIR /src/modules/accounting
RUN go mod download && CGO_ENABLED=0 GOOS=linux go build -mod=readonly -trimpath -ldflags="-s -w" -o /out/accounting-module ./cmd/accounting-module

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=builder /out/accounting-module /app/accounting-module
COPY modules/accounting/module.yaml /app/module.yaml
RUN mkdir -p /data/accounting-vault && chown 10001 /data/accounting-vault
USER 10001
HEALTHCHECK CMD wget -q -O - http://127.0.0.1:8086/healthz || exit 1
EXPOSE 8086
ENTRYPOINT ["/app/accounting-module"]
