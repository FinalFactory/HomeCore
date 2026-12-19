FROM golang:1.25-alpine AS builder
WORKDIR /src
COPY sdk/go ./sdk/go
COPY modules/llm-sorter ./modules/llm-sorter
WORKDIR /src/modules/llm-sorter
RUN CGO_ENABLED=0 GOOS=linux go build -mod=readonly -ldflags="-s -w" -o /out/llm-sorter ./cmd/llm-sorter

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=builder /out/llm-sorter /app/llm-sorter
COPY modules/llm-sorter/module.yaml /app/module.yaml
EXPOSE 8083
ENTRYPOINT ["/app/llm-sorter"]
