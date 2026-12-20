ARG GO_VERSION=1.27.4
FROM golang:${GO_VERSION}-alpine AS builder
WORKDIR /src
COPY sdk/go ./sdk/go
COPY modules/calendar ./modules/calendar
WORKDIR /src/modules/calendar
RUN go mod download && CGO_ENABLED=0 GOOS=linux go build -mod=readonly -trimpath -ldflags="-s -w" -o /out/calendar-module ./cmd/calendar-module

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=builder /out/calendar-module /app/calendar-module
COPY modules/calendar/module.yaml /app/module.yaml
USER 10001
EXPOSE 8082
ENTRYPOINT ["/app/calendar-module"]
