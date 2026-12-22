ARG GO_VERSION=1.27.4
FROM golang:${GO_VERSION}-alpine AS builder
WORKDIR /src
COPY sdk/go ./sdk/go
COPY modules/finance/go.* ./modules/finance/
WORKDIR /src/modules/finance
RUN go mod download
COPY modules/finance/cmd ./cmd
COPY modules/finance/internal ./internal
RUN CGO_ENABLED=0 go build -mod=readonly -trimpath -ldflags="-s -w" -o /out/finance-module ./cmd/finance-module

FROM python:3.12-slim-bookworm
WORKDIR /app
COPY modules/finance/workers/requirements.txt .
RUN python -m venv /opt/finance && /opt/finance/bin/pip install --no-cache-dir -r requirements.txt && \
    mkdir -p /data/finance && chown 10001:10001 /data/finance
COPY --from=builder /out/finance-module .
COPY modules/finance/module.yaml .
COPY modules/finance/workers/fints_worker.py workers/
USER 10001:10001
EXPOSE 8085
HEALTHCHECK --interval=30s --timeout=5s CMD ["python","-c","import urllib.request; urllib.request.urlopen('http://127.0.0.1:8085/healthz',timeout=3)"]
ENTRYPOINT ["/app/finance-module"]
