# HomeCore

A fast, slim, self-hosted **modular personal digital home**—the modern, process-isolated alternative to Nextcloud.

## Architecture
- **Core (`core/`):** Go (~25 MB RAM) — Auth, AES-256-GCM Secrets Vault, Embedded NATS JetStream Event Bus, WebSocket Push Hub, Docker Sibling Module Manager, Global Search Gateway, and SPA Host.
- **SDK (`sdk/go/` & `sdk/manifest-schema/`):** Shared Go module SDK + `module.yaml` JSON Schema enforcing explicit permissions, event scopes, and dependencies.
- **Web UI (`web/`):** React + Vite + TypeScript unified shell with dynamic module navigation, Mail Unified Inbox, Account Manager, and Module/Permission Inspector.
- **Modules (`modules/`):**
  - `modules/mail/` — Multi-account IMAP IDLE + direct SMTP (valid SPF/DKIM/DMARC), PostgreSQL `pg_trgm` substring search (`"Holz"` → `"Holzleiste"`), and Tier-1 rule engine.
- **Deploy (`deploy/`):** Single-command `docker compose up -d` (Core + PostgreSQL 17 + Mail module). No VM or custom OS required.

## Quick Start (Docker)

```bash
cd deploy
cp .env.example .env
# Edit HOMECORE_MASTER_KEY in .env (32-byte hex string)
docker compose up -d --build
```

Open `http://localhost:8080` to create your household admin account and add your first email accounts.

## Local Development

```bash
# 1. Start PostgreSQL
docker compose -f deploy/docker-compose.yml up -d postgres

# 2. Build Web UI
cd web && npm install && npm run build

# 3. Run Core (embedded NATS + Web UI + API)
cd ../core && go run ./cmd/homecore

# 4. Run Mail Module (in another terminal)
cd ../modules/mail && go run ./cmd/mail-module
```
