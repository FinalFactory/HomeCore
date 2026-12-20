ARG GO_VERSION=1.27.4
FROM golang:${GO_VERSION}-alpine AS builder
WORKDIR /src
COPY sdk/go ./sdk/go
COPY modules/llm-sorter ./modules/llm-sorter
WORKDIR /src/modules/llm-sorter
RUN go mod download && CGO_ENABLED=0 GOOS=linux go build -mod=readonly -trimpath -ldflags="-s -w" -o /out/llm-sorter ./cmd/llm-sorter

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=builder /out/llm-sorter /app/llm-sorter
COPY modules/llm-sorter/module.yaml /app/module.yaml
USER 10001
EXPOSE 8083
ENTRYPOINT ["/app/llm-sorter"]
