FROM golang:1.25-alpine AS builder
WORKDIR /src
COPY sdk/go ./sdk/go
COPY modules/mail ./modules/mail
WORKDIR /src/modules/mail
RUN go mod tidy && CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /out/mail-module ./cmd/mail-module

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=builder /out/mail-module /app/mail-module
COPY modules/mail/module.yaml /app/module.yaml

ENV MAIL_MODULE_ADDR=:8081 \
    MAIL_BLOB_DIR=/data/mail-blobs

EXPOSE 8081
ENTRYPOINT ["/app/mail-module"]
