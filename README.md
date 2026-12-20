# HomeCore (`v0.1.0-rc.5`)

A fast, slim, self-hosted **modular personal digital home**—the process-isolated, security-hardened alternative to Nextcloud.

## Architecture
- **Core (`core/`):** Go (~25–30 MB RAM) — Argon2id household auth (rate-limited + timing-safe + advisory-lock setup), AES-256-GCM HKDF-derived vault, Ed25519 capability token authority, embedded **NATS JetStream** event bus, unified WebSocket push hub, Declarative Skin engine, Approval queue, Global Search fan-out, CSRF/CSP security headers, and SPA host.
- **SDK (`sdk/go/` & `sdk/manifest-schema/`):** Shared Go SDK (`module.yaml` + `skin.yaml` schemas, Ed25519 module auth middleware, HKDF key derivation, UTF-8/JSON safety helpers, and automated WCAG AA ≥ 4.5:1 skin contrast enforcement).
- **Declarative Skins (`skins/`):** Future-proof semantic role & layout archetype skins (`forest-dusk`, `classic-split`) — zero executable code, zero module-specific selectors.
- **Modules (`modules/`):**
  - `modules/mail/` — Multi-account **IMAP IDLE** (batched streaming sync, `UIDVALIDITY`, UTF-8 safe) + direct SMTP (TLS 465 / STARTTLS 587, Bcc, CRLF defense, `Authentication-Results` SPF/DKIM/DMARC parsing), PostgreSQL `pg_trgm` German compound substring search (`"Holz"` → `"Holzleiste"`), Tier-1 rules, and durable `mail.enriched` persistence.
  - `modules/llm-sorter/` — Durable NATS JetStream worker calling local **Ollama** (e.g. GTX 1070 Ti) or optional cloud OpenAI-compatible APIs with grammar-enforced JSON Schema, prompt-injection detection, and 1-tap Approval proposals.
  - `modules/calendar/` — De-Googled PostgreSQL Calendar with Month/Week/Agenda API, `pg_trgm` search, RFC 5545 `.ics` export, and automatic reconciliation of approved appointment proposals.
  - `modules/tailscale/` — Optional native Go `tsnet` zero-port-forwarding private HTTPS bridge.
- **Web UI (`web/`):** React 19 + Vite + TypeScript unified workspace implementing the HomeCore Master Design & live Declarative Skin Runtime (switches both colors and layout archetypes live across Desktop & Notebook).
- **Android Companion App (`android/`):** Native Kotlin + Jetpack Compose + Room offline cache, single persistent WebSocket foreground push service (zero Google FCM / zero Play Store, `BootReceiver`, 401 handling, deep links), native Mail & Approvals screens, dynamic authenticated Module WebView shell, R8 minification, and GitHub Actions **Obtainium** signed APK releases (`.github/workflows/android-release.yml`).

## Quick Start

HomeCore runs the same way everywhere (Unraid, Proxmox LXC, bare-metal Linux, or Docker) — deploy **PostgreSQL 17 + HomeCore Core**, then install, update, start, and stop isolated sibling modules (`Mail`, `Calendar`, `Mail Sorter`, `Tailscale`, or custom `module.yaml` apps) directly from the Web UI **Modules & Store** with zero host port conflicts.

### Path A — Unraid Single Container (existing PostgreSQL 17)

1. Download the Unraid template once in the Unraid Web Terminal:
   ```bash
   curl -fsSL https://raw.githubusercontent.com/FinalFactory/HomeCore/master/deploy/unraid/my-homecore.xml \
     -o /boot/config/plugins/dockerMan/templates-user/my-homecore.xml
   ```
2. In Unraid → **Docker → Add Container → Template: `HomeCore`**, set `DATABASE_URL`, `HOMECORE_MASTER_KEY`, and `HOMECORE_INTERNAL_SECRET` (generate keys with `openssl rand -hex 32`), then click **Apply**.
3. Open `http://<UNRAID_IP>:8080` → **Modules & Store** → click **Install & Start** on any module you want (for the Local LLM Sorter, point it at your Ollama container URL right inside the dashboard).

### Path B — Universal 2-Container Stack (`postgres` + `core`)

Works on **Unraid Compose Manager**, **Proxmox LXC (with Docker)**, or **any Linux host** without configuring PostgreSQL separately:

```bash
cp deploy/.env.example deploy/.env
# Generate required secrets and fill them into deploy/.env:
#   openssl rand -hex 32   -> HOMECORE_MASTER_KEY
#   openssl rand -hex 32   -> HOMECORE_INTERNAL_SECRET
#   openssl rand -base64 24 -> POSTGRES_PASSWORD

docker compose -f deploy/docker-compose.core.yml --env-file deploy/.env up -d
```

Open `http://<HOST_IP>:8080`, create your first admin account, and install modules directly from **Modules & Store**.

> Prefer no Docker socket mount? Use the static all-in-one stack [deploy/docker-compose.prod.yml](deploy/docker-compose.prod.yml) instead.

All containers run as non-root (`UID 10001`), verify Ed25519 module tokens on every internal request, and gate startup on HTTP health checks. See [deploy/README.md](deploy/README.md), [deploy/phase2.md](deploy/phase2.md), and [android/README.md](android/README.md) for deployment options, LLM/Tailscale configuration, and Obtainium setup.

## Verification Commands

```bash
# Go workspace (all 6 modules)
go vet ./sdk/go/... ./core/... ./modules/mail/... ./modules/calendar/... ./modules/llm-sorter/... ./modules/tailscale/...
go test ./sdk/go/... ./core/... ./modules/mail/... ./modules/calendar/... ./modules/llm-sorter/... ./modules/tailscale/...
go build -mod=readonly ./sdk/go/... ./core/... ./modules/mail/... ./modules/calendar/... ./modules/llm-sorter/... ./modules/tailscale/...

# Web UI
cd web && node --experimental-strip-types --test client.test.mjs && npm run build

# Android Companion App
cd android && ./gradlew testDebugUnitTest lintDebug assembleRelease
```
