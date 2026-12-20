ARG GO_VERSION=1.27.4
FROM golang:${GO_VERSION}-alpine AS builder
WORKDIR /src
COPY sdk/go ./sdk/go
COPY modules/mail ./modules/mail
WORKDIR /src/modules/mail
RUN go mod download && CGO_ENABLED=0 GOOS=linux go build -mod=readonly -trimpath -ldflags="-s -w" -o /out/mail-module ./cmd/mail-module

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=builder /out/mail-module /app/mail-module
COPY modules/mail/module.yaml /app/module.yaml

ENV MAIL_MODULE_ADDR=:8081 \
    MAIL_BLOB_DIR=/data/mail-blobs

RUN mkdir -p /data/mail-blobs && chown 10001:10001 /data/mail-blobs
USER 10001
EXPOSE 8081
ENTRYPOINT ["/app/mail-module"]
