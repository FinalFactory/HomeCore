# HomeCore — Architecture & Module Contract Specification (V1)

> [!NOTE]
> **Working Title:** `HomeCore` (placeholder—rename anytime before repo initialization).
> **Design Goal:** A fast, slim, modular "Home Assistant for your digital life"—replacing sluggish monoliths like Nextcloud with a single-deployment Core and isolated, manifest-governed modules.

---

## 1. Core Architectural Principles

1. **Single Deployment Mode (No "OS vs. Core" Split):** Runs identically on bare-metal Linux, inside Docker, or inside Proxmox LXC—never requires a dedicated VM or custom OS.
2. **Process-Isolated Modules (Never "Maintenance Mode"):** Modules run as sibling Docker containers managed via the host Docker API (scoped to our label namespace, like Portainer/Coolify) or as externally hosted HTTP/NATS services. Updating or restarting `mail` never takes down `core`, `cloud`, or `calendar`.
3. **Explicit Manifest & Least-Privilege Permissions:** Every module declares its required permissions, event topics, dependencies, and hardware needs in `module.yaml`. Core issues a **scoped capability token** per module and enforces permissions on every API call and event subscription.
4. **Zero SaaS, Zero Google Lock-In:** Self-hosted end-to-end. No Google Play publishing (signed APKs via GitHub Releases → Obtainium), no Firebase required (single persistent WebSocket foreground service), no third-party mail proxies.
5. **Slim Footprint, Native Speed:** Go static binaries (~20–30 MB RAM per service), embedded NATS JetStream, and PostgreSQL (`pg_trgm` + `tsvector`)—comfortably handling 100k+ emails and dozens of modules on a tiny fraction of a 128 GB root server.

---

## 2. System Topology

```mermaid
flowchart TD
    subgraph Devices["Client Devices (Zero Per-Device Account Config)"]
        Desktop["Desktop Browser / Web App"]
        Notebook["Notebook Browser"]
        Android["Android Companion App\n(Kotlin Compose + WebView + 1 WS)"]
    end

    subgraph Edge["Network Access"]
        Proxy["Reverse Proxy\n(Caddy / Traefik HTTPS)"]
        TS["Optional Module: Tailscale\n(Go tsnet private HTTPS)"]
    end

    subgraph CoreBox["Core Container (Go ~30 MB RAM)"]
        API["Core Gateway + Auth + Secrets Vault\n(AES-256-GCM + Scoped Module Tokens)"]
        NATS["Embedded NATS JetStream\n(Durable Event Bus & Work Queues)"]
        WS["Unified Push & Live WebSocket Hub"]
        Mgr["Module Lifecycle Manager\n(Docker API Siblings + External HTTP)"]
        SPA["React/Vite Web UI Shell"]
    end

    subgraph Data["Core Storage"]
        PG[("PostgreSQL 17\npg_trgm GIN + tsvector")]
        FS[("Blob / Attachment Store\nLocal RAID / SSD")]
    end

    subgraph V1Mods["V1 Sibling Modules"]
        Mail["Module: Mail (Go)\n30 IMAP IDLE + SMTP Relay"]
        LLM["Module: LLM Sorter (Go)\nJSON Schema Enforcer + Queue"]
        Rules["Core/Module Rule Engine\nDeterministic + Approval Queue"]
    end

    subgraph External["Upstream & Remote Workers"]
        UpMail["10x Gmail + 20x Custom\n(IMAP IDLE + Real SMTP)"]
        GPU["GTX 1070 Ti (Ollama / llama.cpp)\nLocal or Remote over Tailscale"]
    end

    subgraph V2Mods["V2+ Plug-In Modules"]
        Cal["Calendar (CalDAV)"]
        ZA["ZeroAggro (Sink & Source)"]
        Cloud["Cloud (Sync-point)"]
        HB["Hausbuch"]
    end

    Desktop --> Proxy
    Notebook --> Proxy
    Android --> Proxy
    Android -.-> TS
    Desktop -.-> TS

    Proxy --> API
    TS --> API
    API --> SPA
    API <--> WS
    API <--> NATS
    API <--> PG
    API <--> FS
    Mgr -.-> Mail
    Mgr -.-> LLM
    Mgr -.-> V2Mods

    Mail <--> NATS
    Mail <--> PG
    Mail <--> UpMail
    LLM <--> NATS
    LLM --> GPU
    Rules <--> NATS
    V2Mods <--> NATS
    V2Mods <--> API
```

---

## 3. Tech Stack Summary

| Layer | Technology | Why |
|---|---|---|
| **Core & Official Modules** | **Go 1.24+** | ~20–30 MB RAM/container, static scratch/distroless images, native Docker SDK, native Tailscale `tsnet`, `emersion/go-imap` v2, sub-second builds for AI agents. |
| **Event Bus & Queues** | **Embedded NATS JetStream** (inside Core) | Durable pub/sub, work queues with retry/backoff (critical if the GPU PC sleeps), zero extra container. |
| **Database & Global Search** | **PostgreSQL 17** (`pg_trgm` + `tsvector`) | Sub-30ms German substring search (`"Holz"` → `"Holzleiste"`) across 100k+ emails and all future modules; zero external search index sync bugs. |
| **Web Frontend** | **React 19 + Vite + TypeScript + Tailwind + shadcn/ui** | Served statically by Core; supports dynamic module UI mounts (micro-views / iframe or Module Federation). |
| **Android Companion App** | **Kotlin + Jetpack Compose + Room (SQLite)** | Native Gmail-grade portrait Mail UX + offline cache, plus authenticated WebView shell so any newly installed Store module appears immediately with zero APK update. |
| **Android Push** | **Single WebSocket Foreground Service** | Instant `<1s` push for 2FA codes & all modules, zero Google/FCM/ntfy app needed, works over private Tailscale/LAN. *(Optional UnifiedPush fallback later.)* |
| **APK Distribution** | **GitHub Actions → Releases → Obtainium** | Automated signed APK builds + 1-tap updates on Android without touching Google Play. |

---

## 4. Module Contract & Permission System

Every module—first-party (`mail`, `llm`, `tailscale`), your existing apps (`zeroaggro`, `hausbuch`, `sync-point`), or a future community Store plugin—ships a **`module.yaml`** manifest.

### Example `module.yaml` (LLM Sorter Module)

```yaml
id: core.llm-sorter
name: Local & Cloud LLM Sorter
version: 0.1.0
runtime:
  type: container # container | external
  image: ghcr.io/homecore/mod-llm-sorter:0.1.0
  port: 8080
  health_path: /healthz
  resources:
    memory_limit_mb: 128
    gpu: false # true only if running local Ollama inside this container

dependencies:
  modules:
    - id: core.mail
      version: ">=0.1.0"

permissions:
  api:
    - mail:read_body          # Read plaintext email content
    - mail:write_labels       # Apply categories/labels
    - approvals:create        # Propose high-impact actions (e.g. Calendar)
  events:
    subscribe:
      - mail.received
    publish:
      - mail.enriched
      - mail.suspicious_prompt
  network:
    egress:
      - description: "Configured Ollama / OpenAI-compatible LLM endpoint"
        configurable_host: true
  secrets:
    - llm_api_key             # Optional, only if user configures a cloud endpoint

ui:
  nav_items:
    - label: "AI Sorter"
      icon: "sparkles"
      path: "/m/core.llm-sorter"
      mobile_mode: "webview"  # native | webview
  settings_schema: ./settings.schema.json
```

### How Core Enforces Permissions
1. **Install / Update Approval UI:** Before starting or upgrading a module, Core displays a clear permission diff (new scopes, network egress, dependencies) for user approval. If an update requests *new* permissions, Core pauses auto-update until approved.
2. **Scoped Capability Tokens:** Core mints a short-lived signed JWT (or opaque token verified by Core) bound to that module's approved `permissions`. Every Core API request and NATS subject ACL is checked against that token.
3. **Network Isolation:** Sibling module containers attach to an internal `homecore-net` Docker network. Modules that do **not** declare `network.egress` are placed on an `--internal` (no internet) Docker network—so a pure local module literally cannot phone home.
4. **Zero-Downtime Updates:** Pull new OCI image → start container → wait for `/healthz` → swap Core's internal reverse proxy route → stop old container. Core never goes down.

### 4.1 Declarative Skin System (`skin.yaml` — Layout + Semantic Roles, Future-Proof)
The Store also distributes **Skins** alongside Modules, governed by `sdk/manifest-schema/skin.schema.json`:
* **Strictly Declarative (Zero Code, Zero Raw CSS):** A skin is pure YAML/JSON data—never JavaScript, never HTML templates, never raw CSS injection. A skin cannot alter app behavior, read secrets, or hide security/permission prompts.
* **Future-Proof Semantic Vocabulary (Never Component-Specific):** Skins never reference specific UI elements like `LogoutButton` or `MailComposeHeader`. Instead, every Core view and every future Store module tags controls using generic semantic roles:
  * **Action Intents:** `primary`, `secondary`, `ghost`, `positive`, `danger_mild` (logout, reject, discard), `danger_destructive` (permanent delete)
  * **Surfaces & Roles:** `base`, `bar`, `panel`, `raised`, `hover`, `selected` + `accent`, `positive`, `warning`, `danger`, `info`, `ai`, and `category_palette[]`
* **Layout Power via Generic Archetypes:** Skins can reshape the entire app layout across Web and Android without knowing anything about individual modules by setting layout archetype rules:
  * `layout.nav_position` (`top-bar` | `left-rail` | `left-sidebar` | `bottom-dock`)
  * `layout.mobile_nav` (`bottom-bar` | `floating-pill` | `drawer-only`)
  * `layout.density` (`compact` | `balanced` | `comfortable`)
  * `layout.master_detail` (`list-left` | `list-right` | `top-bottom` — e.g. Thunderbird-style horizontal split)
  * `layout.sheet_presentation` (`centered-modal` | `docked-corner` | `right-drawer`)
  * `layout.hero_style` (`illustrated-banner` | `compact-strip` | `hidden`)
* **Automated Safety Floors:** Core's `sdk/go` validator enforces **WCAG AA contrast (≥ 4.5:1)** on every text/surface combination before a skin can be installed or activated.

---

## 5. V1 Modules Deep-Dive

### 5.1 Core (`core/`)
* **Auth & Household Users:** 1–5 trusted users. Built-in Argon2id password + Passkey/TOTP 2FA, session cookies for Web, revocable bearer tokens for Android.
* **Encrypted Secrets Vault:** AES-256-GCM using a master key mounted via env/file (`HOMECORE_MASTER_KEY`). Account passwords and API keys are never stored in plaintext.
* **Unified Push & Notification Router:** Any module with `notifications:send` publishes to `notify.push` on NATS. Core routes it over the active WebSocket to the user's Android device (with deep-link URI like `homecore://mail/msg/48192` or `homecore://approvals/99` so tapping opens the exact screen).
* **Global Search Endpoint (`GET /api/search?q=Holz`):** Queries each module's registered Postgres search index (using `pg_trgm` substring + `tsvector` ranking) and returns grouped instant results across Mail, and later Calendar/Cloud/Hausbuch.

### 5.2 Mail Module (`modules/mail/`)
* **Multi-Account Connection Manager:**
  * Supports **IMAP/SMTP + App Passwords** (V1 default—zero 7-day OAuth expiry for all 10 Gmails + 20 custom domains) with optional OAuth2 provider hook later.
  * Runs one lightweight Go goroutine per account holding an **IMAP IDLE** connection (`emersion/go-imap` v2) with automatic reconnect/keepalive (30 goroutines ≈ ~15 MB RAM total).
* **Per-Account Sync Modes:**
  * `two_way` *(default)*: Read/unread, star, archive, trash, and folder moves sync bidirectionally via IMAP UIDs/CONDSTORE.
  * `two_way_keep_archive`: Two-way flags/folders, but deletions upstream move the local copy to `Local Archive` so your 100k history is never lost.
  * `pull_only` / `pull_and_delete`: Configurable per account.
* **DMARC / SPF / DKIM Preservation:** Outgoing mail is submitted via authenticated SMTP directly to the matching account's real SMTP server (`smtp.gmail.com` or custom host). Replies automatically default `From:` to the `Delivered-To` / `To` address of the message being replied to.
* **PostgreSQL Storage & Substring Search (`100k+` emails):**
  * Raw `.eml` + attachments stored on disk (content-addressed SHA-256 deduplication); parsed headers, sanitized HTML, plaintext body, and thread graph stored in Postgres.
  * `CREATE EXTENSION pg_trgm;` + GIN trigram indexes on `subject`, `from_addr`, `to_addr`, and `body_plain` → `"Holz"` reliably matches `"Holzleiste"`, `"Brennholz"`, `"Holzbearbeitung"` in ~10–30ms.

### 5.3 Local LLM Enrichment & Two-Tier Rule Engine (`modules/llm-sorter/`)

```mermaid
sequenceDiagram
    participant Up as Gmail / Custom IMAP
    participant Mail as Mail Module
    participant Bus as NATS JetStream
    participant Rules as Rule Engine
    participant Phone as Android App (WS)
    participant LLM as LLM Worker (GTX 1070 Ti)

    Up->>Mail: IMAP IDLE (New Email)
    Mail->>Bus: Publish mail.received
    par Instant Delivery (~1-2s)
        Bus->>Rules: Run Tier-1 Deterministic Rules
        Bus->>Phone: Push Notification (2FA code arrives immediately!)
    and Async Background Enrichment (~6-12s)
        Bus->>LLM: Pull job from durable queue
        Note over LLM: Strip HTML -> Plaintext (~1k words)<br/>Grammar-enforced JSON Schema
        LLM->>Bus: Publish mail.enriched (typed JSON)
        Bus->>Rules: Run Tier-2 Rules on JSON fields
        alt Safe Action (Label / Category / Priority)
            Rules->>Mail: Auto-apply label & update UI live
        else High-Impact Action (Calendar / Delete / External Sink)
            Rules->>Phone: Send 1-Tap Approve Notification (unless auto-run enabled)
        end
    end
```

* **Strict Grammar-Enforced JSON Output (Prompt-Injection Hardening):**
  * The LLM has **zero tools and zero write permissions**. It only emits JSON constrained by Ollama/`llama.cpp` JSON Schema grammar:
    ```json
    {
      "category": "package | invoice | appointment | security_code | newsletter | personal | other",
      "labels": ["dhl", "shipping"],
      "summary": "Eiche Holzleiste 240cm shipped by Baumarkt GmbH",
      "possible_prompt_injection": false,
      "extracted": {
        "carrier": "DHL",
        "tracking_number": "00340434161094042557",
        "appointment": null,
        "invoice_amount": null
      }
    }
    ```
  * If `possible_prompt_injection: true`, automated actions are suppressed and the email is flagged for user review.
* **GTX 1070 Ti (8 GB VRAM) Config:** Recommended model `Qwen2.5-7B-Instruct` or `Qwen3-4B/8B` (`Q4_K_M`, 4K–8K context) via Ollama or `llama.cpp` (CUDA or Vulkan fallback for Pascal `sm_61`). Durable NATS JetStream queue buffers emails cleanly if the GPU PC is turned off and drains them when it wakes up.
* **Optional Cloud LLM:** Same OpenAI-compatible client adapter—if a user selects a cloud provider in settings, the UI displays a clear privacy warning that email plaintext leaves the server.

### 5.4 Optional Tailscale Module (`modules/tailscale/`)
* Uses Go's native **`tsnet`** library—embeds a Tailscale node directly without requiring host network privileges.
* Non-technical users enter a Tailscale auth key in Settings → instantly get private `https://homecore.<tailnet>.ts.net` access on Desktop, Notebook, and Android with zero port forwarding or DNS configuration.

---

## 6. Android Companion App (`android/`)

* **Shell:** Kotlin + Jetpack Compose + Material 3 + Room offline cache.
* **Native Mail Experience (Portrait-First):**
  * Unified Inbox (all 30 accounts with color-coded `To:` address pills) + filterable per-account drawer.
  * Gmail-style swipe actions (archive/delete/mark-read), fast server-side `pg_trgm` search + local Room search while offline, instant reply auto-selecting the matching sender identity.
  * Actionable notifications (tap opens exact message; inline "Copy 2FA Code", "Mark Read", "Archive", and "Approve Rule Action" buttons).
* **Dynamic Store Modules (Zero APK Updates):**
  * On login/sync, Android calls `GET /api/ui/manifest`.
  * Modules marked `mobile_mode: "native"` use native Compose screens (Mail, Approvals, Settings); all other installed modules (Calendar, ZeroAggro, Hausbuch, Cloud, Store plugins) automatically appear in the app drawer and render in an authenticated WebView sharing the native session cookie.
* **Updates:** GitHub Actions compiles & signs release APKs on tag push → Obtainium notifies and updates in 1 tap.

---

## 7. Monorepo Layout

```text
homecore/
├── core/                       # Go: Gateway, Auth, Vault, Embedded NATS, Docker Sibling Mgr, Global Search
├── sdk/
│   ├── go/                     # Shared Go SDK for writing modules (manifest, NATS client, auth middleware)
│   └── manifest-schema/        # JSON Schema for module.yaml validation & Store scanner
├── web/                        # React + Vite + TS unified shell + Mail & Module Store UI
├── android/                    # Kotlin + Jetpack Compose Companion App + Gradle CI
├── modules/
│   ├── mail/                   # Go: IMAP IDLE pool, SMTP sender, MIME parser, Postgres sync
│   ├── llm-sorter/             # Go: Durable NATS consumer, Ollama/OpenAI JSON-schema classifier
│   └── tailscale/              # Go: tsnet zero-config private HTTPS module
├── deploy/
│   ├── docker-compose.yml      # Core + Postgres (single command startup)
│   └── Caddyfile.example       # Optional public HTTPS reverse proxy
└── docs/
    └── module-authoring.md     # How to plug in ZeroAggro, Hausbuch, Sync-point, or Store modules
```

---

## 8. Phased Roadmap

| Phase | Deliverable | Outcome |
|---|---|---|
| **Phase 1 (V1 Core + Mail)** | Core (Auth, Vault, Embedded NATS, Postgres `pg_trgm`, Module Mgr) + `mail` module + Web UI | All 30 accounts unified, instant IMAP IDLE, valid DMARC, `"Holz"` → `"Holzleiste"` search across 100k emails, add account #31 once. |
| **Phase 2 (V1 Android + LLM)** | Kotlin Compose Companion App (WebSocket push + Obtainium CI) + `llm-sorter` + Two-Tier Rule Engine + `tailscale` | Gmail-grade Android portrait UX with `<1s` 2FA push + async GTX 1070 Ti auto-categorization & extraction. |
| **Phase 3 (Your Ecosystem)** | Snap in **`ZeroAggro`** (Sink & Source module), **`Calendar`** (CalDAV + LLM appointment proposals), **`Hausbuch`**, and **`Cloud` (`Sync-point`)** | Validates the language-agnostic Module Contract & cross-module event automations. |
| **Phase 4 (Integration Store)** | Public Git/JSON Store index + automated manifest/container security scan CI + 1-click install/update UI | Community-ready Home-Assistant-style modular personal cloud. |
