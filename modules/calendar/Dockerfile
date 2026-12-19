FROM golang:1.25-alpine AS builder
WORKDIR /src
COPY sdk/go ./sdk/go
COPY modules/calendar ./modules/calendar
WORKDIR /src/modules/calendar
RUN CGO_ENABLED=0 GOOS=linux go build -mod=readonly -ldflags="-s -w" -o /out/calendar-module ./cmd/calendar-module

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=builder /out/calendar-module /app/calendar-module
COPY modules/calendar/module.yaml /app/module.yaml
EXPOSE 8082
ENTRYPOINT ["/app/calendar-module"]
