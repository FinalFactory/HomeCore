#!/bin/sh
set -eu

# Already running as non-root (e.g. Kubernetes / explicit user: 10001:10001).
if [ "$(id -u)" != "0" ]; then
  exec /app/homecore "$@"
fi

# Ensure embedded NATS storage is writable by UID 10001 (works with fresh host bind mounts on Unraid/LXC).
mkdir -p "${HOMECORE_NATS_DIR:-/data/nats}"
chown -R 10001:10001 "${HOMECORE_NATS_DIR:-/data/nats}" 2>/dev/null || true

# If a host Docker Unix socket is mounted, match its GID while still dropping to non-root UID 10001.
SOCK="${HOMECORE_DOCKER_SOCK:-/var/run/docker.sock}"
TARGET_GID="10001"
if [ -S "$SOCK" ]; then
  SOCK_GID="$(stat -c '%g' "$SOCK" 2>/dev/null || echo '')"
  if [ -n "$SOCK_GID" ]; then
    TARGET_GID="$SOCK_GID"
  fi
fi

exec su-exec "10001:${TARGET_GID}" /app/homecore "$@"
