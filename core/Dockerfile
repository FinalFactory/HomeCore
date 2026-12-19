# Stage 1: Build React Web UI
FROM node:22-alpine AS web-builder
WORKDIR /src/web
COPY web/package.json web/package-lock.json* ./
RUN npm install
COPY web/ ./
RUN npm run build

# Stage 2: Build Go Core binary
FROM golang:1.25-alpine AS go-builder
WORKDIR /src
COPY sdk/go ./sdk/go
COPY core ./core
WORKDIR /src/core
RUN go mod tidy && CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /out/homecore ./cmd/homecore

# Stage 3: Minimal runtime image (~25 MB)
FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=go-builder /out/homecore /app/homecore
COPY --from=web-builder /src/web/dist /app/web/dist
COPY skins/ /app/skins/
RUN --mount=type=bind,source=modules,target=/src/modules \
    cd /src && for file in modules/*/module.yaml; do mkdir -p "/app/$(dirname "$file")" && cp "$file" "/app/$file"; done

ENV HOMECORE_ADDR=:8080 \
    HOMECORE_SKINS_DIR=/app/skins \
    HOMECORE_WEB_DIR=/app/web/dist \
    HOMECORE_MODULES_DIR=/app/modules \
    HOMECORE_NATS_DIR=/data/nats

EXPOSE 8080 4222
ENTRYPOINT ["/app/homecore"]
