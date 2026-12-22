# HomeCore Development Specification 02 — German Accounting & Tax Engine (`core.accounting`)

> **Target Repository:** `D:\Projects\HomeCore` (`github.com/FinalFactory/HomeCore`)  
> **Companion Document:** [dev-spec-01-finance-module.md](./dev-spec-01-finance-module.md) (`core.finance` & Core AI Chat)  
> **Orchestration Context:** `[HomeCore Orchestrator]` (`gemini-4-neon`)  
> **Status:** Implementation-Ready Specification (v1.0)

---

## 1. Orchestration & Multi-Agent Execution Plan

This module is developed in **parallel** with `core.finance` by **Lead 2** in an isolated git worktree (`feat/mod-accounting`) branched from Phase 0 (Core Foundation — see Spec 01 §1.2).

| Role | Provider / Model | Owned Scope | Key Deliverables |
| :--- | :--- | :--- | :--- |
| **Lead 2 — Accounting** | Worktree `feat/mod-accounting` | `modules/accounting/` + `mockups/accounting-*` | Full GoBD-compliant German EÜR & VAT accounting engine, 1-checkbox Kleinunternehmer ↔ Regelbesteuerung switch, E-Rechnung (XRechnung + ZUGFeRD), MoR/Unity/Steam splits, Buhl Steuer Kennzahl mapper, GoBD Z3 export, Pseudonymized AI Audit Bridge |
| **UI Mockup Designer** | `claudeAgent` / `claude-fable-5-2` (**Claude Fable 5.2**) | `mockups/accounting-fable-5.2*.html` | Desktop + mobile portrait HTML mockups adhering strictly to HomeCore Declarative Skin tokens |
| **Implementation Coder** | `codex` / `gpt-6.3-astra` (**GPT-6.3 Astra**) | Go backend, PostgreSQL `acc` schema + immutability triggers, E-Rechnung engine, pseudonymizer, UI, tests | Production code + exhaustive tax-math, GoBD immutability, pseudonymization leak-proof, and Z3 export tests |

---

## 2. Product Goals & Scope

* **Purpose:** Complete, automated replacement for **Lexware Office XL** tailored to a German *Einzelunternehmen* (sole proprietorship, EÜR § 4 Abs. 3 EStG) selling digital products/games/software (MoR platforms + future direct B2B/B2C), exporting 1:1 **Anlage EÜR / UStVA / ZM / OSS Kennzahlen** into **Buhl Steuer** (or Mein ELSTER).
* **Full Feature Parity — Including Outgrowing Kleinunternehmerregelung:**
  * Supports **Kleinunternehmerregelung (§ 19 UStG, 2025/2026 reform rules)** out of the box.
  * Switching to **Regelbesteuerung (full VAT)** is literally a **1-checkbox / effective-date toggle** in Settings—immediately unlocking 19%/7%/0% VAT splitting, Vorsteuer deduction, UStVA reports, ZM reports, EU OSS tracking, and VAT-compliant outgoing E-Rechnungen without breaking a single historical booking.
* **Core Pillars:**
  1. **GoBD-Hardened Append-Only Ledger & Immutable Document Vault** (separate PostgreSQL schema `acc` + read-only content-addressed file store `/data/accounting-vault`).
  2. **Automated Document & Payment Ingestion** from `core.finance` (business accounts + *Privateinlagen/Privatentnahmen*) and `core.mail` (PDFs, XRechnung XML, ZUGFeRD PDF/A-3).
  3. **Full E-Rechnung Support (EN 16931)** — inbound parsing/archiving (mandatory since Jan 1, 2025) AND outbound **XRechnung 3.0 + ZUGFeRD 2.x (PDF/A-3b)** generation + automated email dispatch via `core.mail`.
  4. **Game / Software Dev & MoR Intelligence** — Gross vs. Net settlement booking (Unity, Steam, itch.io, Paddle, Stripe, Lemon Squeezy), FX conversion, **§ 13b Reverse Charge** (even during Kleinunternehmer status!), GWG/AfA fixed assets, and the Dec 22–Jan 10 *10-Tage-Regel*.
  5. **Buhl Steuer / ELSTER Kennzahl Mapper** — eliminates name-mismatch friction forever by outputting official yearly *Anlage EÜR* & *UStVA* Kennzahlen (`Kz 111`, `Kz 112`, `Kz 183`, `Kz 81`, `Kz 46/47`, `Kz 66`, `Kz 67`, etc.).
  6. **Two-Layer Audit Engine:** Deterministic Go tax/completeness checks + **Reference-Censored (Pseudonymized) Tool Bridge** for HomeCore's Built-in Frontier AI Chat (with HomeWarden-style Hold-to-Approve consent).

---

## 3. Mandatory German Legal Requirements & Open-Source Disclaimer

### 3.1 Open-Source Legal Disclaimer (Mandatory UI & Repo Requirement)
Because HomeCore is public and open source, `core.accounting` MUST include:
1. `modules/accounting/DISCLAIMER.md` + non-dismissible **first-run onboarding acknowledgment** (persisted with timestamp in `acc_settings`) + subtle persistent footer note in Settings & Exports:
   > *"Open-source accounting module provided 'as is' without warranty, tax advice, or formal IDW PS 880 / GoBD software certification. Under German law, the business operator remains solely responsible for the accuracy of bookings, tax filings, backups, and maintaining an up-to-date Verfahrensdokumentation. Consult a Steuerberater for binding tax advice."*

### 3.2 GoBD Compliance Requirements (BMF-Schreiben zu den GoBD)
Every requirement below MUST be enforced in code and PostgreSQL schema—not just documented:
1. **Unveränderbarkeit (Immutability):**
   - `acc_bookings` and `acc_booking_lines` are **strictly append-only** once `status = 'posted'` or once their period is locked.
   - Install **PostgreSQL `BEFORE UPDATE OR DELETE` triggers** on `acc_bookings`, `acc_booking_lines`, `acc_documents`, and `acc_audit_log` that raise an exception if code attempts to mutate or delete a posted/locked record!
   - **Lexware-style Seamless Edit UX:** When a user edits a posted booking in the UI, the backend atomically (inside one DB transaction) inserts:
     1. A **Stornobuchung (reversal row)** with `entry_type = 'reversal'`, `reverses_booking_id = old_id`, negated amounts, and mandatory `reason`.
     2. A new **replacement row** with `entry_type = 'replacement'`, `supersedes_booking_id = old_id`, updated fields.
     3. An `acc_audit_log` entry recording `user_id`, `timestamp`, `action`, and `diff_json`.
   - The UI shows the current active view by default, with a **"Buchungshistorie / Storno-Verlauf"** toggle showing the full immutable chain.
2. **Festschreibung (Period Locking) & Hash Chain:**
   - Users lock completed UStVA periods (monthly/quarterly) or fiscal years (annual EÜR).
   - Locking computes a deterministic **SHA-256 chain hash** (`prev_lock_hash || ordered booking hashes || document hashes`) stored in `acc_period_locks`. Any historical tampering breaks chain verification (`GET /integrity/verify`).
3. **Belegarchivierung (Retention & Original Format):**
   - **8 years** for invoices & booking vouchers (BEG IV reform, effective 2025); **10 years** for books, EÜR evaluations, asset lists, and *Verfahrensdokumentation*.
   - Original files saved untouched under `/data/accounting-vault/YYYY/MM/<sha256>_<sanitized_filename>` with `0444` read-only permissions and SHA-256 recorded in `acc_documents`.
   - **NEVER flatten or re-encode incoming XRechnung XML or ZUGFeRD PDF/A-3 files!** Archive the exact original bytes received from email/upload.
4. **Maschinelle Auswertbarkeit — Z3 Datenzugriff Export (GDPdU / IDEA Standard):**
   - One-click `GET /export/z3?year=YYYY` generates a compliant ZIP archive containing:
     - `index.xml` (conforming strictly to the German tax administration *Beschreibungsstandard* for IDEA)
     - `gdpdu-01-08-2002.dtd` (bundled official DTD schema file)
     - UTF-8 semicolon-delimited CSVs (`journal.csv`, `accounts.csv`, `entities.csv`, `documents.csv`, `assets.csv`, `tax_regimes.csv`) with `YYYYMMDD` dates and explicit decimal separators
     - `documents/` folder with every referenced original invoice/XML file
     - `README.txt` + auto-generated `Verfahrensdokumentation.md`
5. **Living `Verfahrensdokumentation` Generator:**
   - Auto-generates a structured German `Verfahrensdokumentation.md` (and printable HTML/PDF) populated dynamically with the user's real business master data, active modules (`core.mail`, `core.finance`), storage paths, backup instructions, GoBD immutability design, hash-chain verification report, and version history.
6. **Uninstall Purge Guardrail:**
   - Document in Phase 0 / Core `UninstallModule`: refusing `purgeData=true` for `core.accounting` unless the operator explicitly downloads a verified Z3 archive and passes a separate confirmation token (prevents accidental violation of 8–10 year legal retention!).

### 3.3 E-Rechnung Mandate (EN 16931 — 2025–2028)
* **Library Choice (Go):** Use **`github.com/speedata/einvoice`** (pure Go EN 16931 CII + UBL parser/generator/validator) + PDF/A-3 attachment extractor/embedder (e.g., `gopdfrab` or `pdfcpu` attachment extraction + PDF/A-3b XMP writer).
* **Inbound (Mandatory since Jan 1, 2025, including Kleinunternehmer):**
  * Automatically watches `core.mail` (`mail.received` / `mail.enriched` where `category == 'invoice'` or attachment `.xml` / `.pdf`).
  * Detects **XRechnung (UBL / CII XML)** and **ZUGFeRD / Factur-X (PDF with embedded `factur-x.xml` / `zugferd-invoice.xml` / `xrechnung.xml`)**.
  * Archives raw original bytes in `acc_documents`, extracts structured fields (seller name, seller country, seller VAT ID, invoice number, invoice date, due date, line items, net/VAT/gross totals, VAT category codes `S`/`Z`/`E`/`AE`/`K`/`G`), and creates a **draft booking** matched against `core.finance` bank/PayPal transactions.
* **Outbound (Automated Invoicing — B2B 2028 mandate & Regelbesteuerung ready):**
  * Built-in invoice generator + API endpoint (`POST /invoices` for external shop/webhook automation!).
  * Gap-free sequential invoice numbering (`RE-YYYY-0001`, PostgreSQL sequence/advisory-locked counter, never reused after finalization; cancellations issue a *Stornorechnung / Gutschrift* referencing the original number).
  * Generates:
    1. Human-readable PDF/A-3b with embedded **ZUGFeRD 2.x (EN 16931)** CII XML, AND
    2. Pure **XRechnung 3.0 XML** (with `Leitweg-ID` field support for public-sector clients).
  * Automatically applies legal mandatory invoice text based on active tax regime on the invoice's **service date (*Leistungsdatum*)**:
    - Kleinunternehmer: *"Gemäß § 19 UStG wird keine Umsatzsteuer berechnet."*
    - EU B2B Reverse Charge: *"Steuerschuldnerschaft des Leistungsempfängers (Reverse Charge) gemäß § 13b UStG / Art. 196 MwStSystRL."* (validates both seller & buyer `USt-IdNr.` present!).
    - Non-EU B2B (§ 3a Abs. 2 UStG): *"Nicht steuerbare sonstige Leistung im Drittland (Reverse Charge)."*
  * Can automatically dispatch finalized invoices via `core.mail POST /send` (either via configurable auto-send for API-triggered invoices, or via Core Approval / Hold-to-Approve).

### 3.4 Kleinunternehmer (§ 19 UStG, 2025/2026 Reform) ↔ Regelbesteuerung ("1-Checkbox Switch")
* **CRITICAL 2025/2026 LEGAL THRESHOLDS (Jahressteuergesetz 2024 — DO NOT USE OLD €22k/€50k!):**
  * Prior calendar year net revenue: **≤ €25,000** (`2_500_000` cents)
  * Current calendar year net revenue: **≤ €100,000** (`10_000_000` cents) — **HARD MID-YEAR CUTOFF!** Crossing €100,000 immediately switches taxability starting **with the exact transaction that crosses €100,000**, NOT next Jan 1!
  * Founding year (*Gründungsjahr*): **≤ €25,000** hard limit (no annualization/Hochrechnung).
* **How the "1-Checkbox Switch" Works Safely (`acc_tax_regimes`):**
  * Settings displays a clean switch: **`[ ] Kleinunternehmerregelung (§ 19 UStG) aktiv`** ↔ **`[x] Regelbesteuerung (Umsatzsteuerpflichtig)`**.
  * Toggling it opens a confirmation dialog asking for **`effective_from` date** (default: next `YYYY-01-01`, or today if mid-year €100k breach / voluntary option), **`ustva_period`** (`monthly` | `quarterly` | `annual`), **`taxation_method`** (`ist_versteuerung` § 20 UStG [default for EÜR] | `soll_versteuerung`), and `USt-IdNr.`.
  * **NEVER mutates past bookings!** Every booking resolves its tax rules from the `acc_tax_regimes` row active on its `payment_date` (Ist-Versteuerung) or `invoice_date` (Soll-Versteuerung).
  * When switching from Kleinunternehmer → Regelbesteuerung, UI immediately reveals: **UStVA**, **ZM**, **EU OSS**, **Vorsteuer** column in bookings, and **VAT rates (19% / 7% / 0%)** on outgoing invoices.

### 3.5 Full German VAT, Reverse Charge (§ 13b), MoR & EÜR Rules
1. **§ 13b UStG Reverse Charge (Inbound Foreign B2B Services — APPLIES EVEN TO KLEINUNTERNEHMER!):**
   - If vendor is outside Germany (`country != 'DE'`) and `kind == 'B2B_COMPANY'` and service is digital/SaaS/consulting (AWS, GitHub, OpenAI, Adobe, foreign contractors):
     - System calculates **19% German USt liability** (`reverse_charge_vat_cents = round(net * 19 / 100)` → UStVA `Kz 46`/`Kz 47` for EU, `Kz 84`/`Kz 85` for non-EU).
     - If active regime == **Regelbesteuerung**: simultaneously books **19% Vorsteuer (`Kz 67`)** → net cash tax impact €0.
     - If active regime == **Kleinunternehmer**: **€0 Vorsteuer deduction!** Flags prominent warning + generates UStVA § 13b filing lines so the user never gets caught off-guard in a tax audit.
2. **MoR & Game/Software Dev Payouts (Unity, Steam, itch.io, Paddle, Lemon Squeezy):**
   - Configurable **Platform Settlement Profiles**:
     - Mode A (*Gross + Fee*): Books `gross_amount_cents` as revenue (`Kz 111`/`Kz 112`) and `platform_fee_cents` as deductible platform commission expense (`Kz 183`) so revenue is never illegally netted (*Saldierungsverbot*!).
     - Mode B (*Reseller / MoR Net Wholesale*): Books net payout as B2B license/royalty revenue to the MoR entity (e.g., Valve Corp US, Unity Technologies Ireland/Denmark, Paddle UK/IE) with correct EU B2B (`Kz 21` + ZM entry) vs. Non-EU B2B (`Kz 45`) tax classification.
   - Tracks `USt-IdNr.` & W-8BEN status per platform profile.
3. **EÜR Cash Basis (§ 11 EStG) & 10-Day Rule (*10-Tage-Regel*):**
   - Bookings assign `tax_year` from `payment_date` (*Zufluss-/Abflussprinzip*).
   - Automatic detector for recurring payments occurring between **Dec 22 and Jan 10**: prompts user / flags if the economic period (*Leistungszeitraum*) belongs to the adjacent fiscal year and adjusts `euer_tax_year` cleanly (while keeping `payment_date` intact!).
4. **Fixed Assets, GWG & AfA (`acc_assets`):**
   - Automatic **GWG threshold (€800 net)** check (§ 6 Abs. 2 EStG). **Critical Kleinunternehmer rule:** For a Kleinunternehmer, *Vorsteuer* is NOT deductible, so the net threshold check still compares against net €800, while the booked deductible cost is the **gross** amount!
   - Linear monthly AfA (*Absetzung für Abnutzung*) calculator for assets > €800 net, including **1-year depreciation option for computer hardware & software** (BMF-Schreiben Nutzungsdauer Computerhardware/Software), outputting *Anlage AVEÜR* figures.
5. **Buhl Steuer / Anlage EÜR 1:1 Kennzahl Mapper:**
   - Every accounting category stores: `skr03_code`, `skr04_code`, and versioned **`euer_kennzahl`** (`euer_mappings_2025.json`, `euer_mappings_2026.json`, etc., easily updatable yearly via JSON config!).
   - Dedicated **"Buhl Steuer / Anlage EÜR Übergabe"** view shows exact official ELSTER/Buhl line labels + Kennzahl (`Kz 111`, `Kz 112`, `Kz 140`, `Kz 183`, `Kz 125`, `Kz 126`, etc.), exact Euro/Cent totals, 1-click Copy buttons, and drill-down to every contributing booking.
   - Same exact Kennzahl view for **UStVA** (`Kz 81`, `Kz 86`, `Kz 21`, `Kz 45`, `Kz 46`/`47`, `Kz 84`/`85`, `Kz 66`, `Kz 67`, `Kz 83`), **ZM** (grouped by EU `USt-IdNr.`), and **EU OSS** (grouped by EU destination country, with €10,000 direct-B2C threshold meter).

---

## 4. HomeCore Integration & Database Schema (`modules/accounting/`)

### 4.1 `modules/accounting/module.yaml`
```yaml
id: core.accounting
name: German Accounting (EÜR & USt)
version: 0.1.0
description: GoBD-hardened German EÜR & VAT accounting with 1-click Kleinunternehmer/Regelbesteuerung switch, E-Rechnung (XRechnung/ZUGFeRD), Buhl Steuer Kennzahl export, and pseudonymized AI audit bridge.

runtime:
  type: container
  image: ghcr.io/finalfactory/homecore-accounting:latest
  endpoint: http://accounting:8086
  port: 8086
  health_path: /healthz
  resources:
    memory_limit_mb: 256
    gpu: false

dependencies:
  core_version: ">=0.2.0 <0.3.0"
  modules:
    - id: core.finance
      version: ">=0.1.0"
  database: true
  blob_store: true

permissions:
  api:
    - finance:read_business_feed
    - mail:read_list
    - mail:read_body
    - mail:read_attachments
    - mail:send
    - approvals:create
    - notifications:send
  events:
    subscribe:
      - finance.tx.business_flagged
      - finance.tx.updated
      - mail.received
      - mail.enriched
      - approvals.resolved
    publish:
      - accounting.booking.posted
      - accounting.audit.alert
      - accounting.invoice.issued
      - notify.push
  network:
    egress: [] # Zero direct internet egress! Purely internal; VIES VAT checks optional later, AI runs via Core Assistant.
  secrets: []

search:
  enabled: true
  endpoint: /search

ui:
  settings_path: /ui/?view=settings
  widget:
    enabled: true
    endpoint: /widget
    title: Accounting
  nav_items:
    - label: Accounting
      icon: landmark
      path: /m/core.accounting/ui/
      mobile_mode: webview
```
> **Security Bonus:** Because `network.egress: []` is empty, HomeCore's Docker network isolation can run `core.accounting` with **zero direct internet access**! All bank data comes from `core.finance`, all emails from `core.mail`, and all frontier AI audits go through Core's Hold-to-Approve Assistant!

### 4.2 Isolated PostgreSQL Schema (`CREATE SCHEMA IF NOT EXISTS acc;`)
All tables live in dedicated schema `acc` (clean logical isolation from `public` / `finance_*` / `mail_*`). All money in `BIGINT` cents!

1. **`acc.settings`** — Business master data (`business_name`, `owner_name`, `address`, `steuernummer`, `ust_idnr`, `iban_business`, `founding_date`, `disclaimer_accepted_at`, `invoice_prefix`, `skr_chart` [`SKR03` | `SKR04`]).
2. **`acc.tax_regimes`** — Time-bounded tax regime history (`id`, `effective_from DATE UNIQUE`, `regime` [`kleinunternehmer` | `regelbesteuerung`], `taxation_method` [`ist` | `soll`], `ustva_frequency` [`none` | `monthly` | `quarterly` | `annual`], `notes`, `created_at`).
3. **`acc.entities`** — Vendors, customers, MoR platforms (`id`, `pseudonym_code TEXT UNIQUE` e.g. `VENDOR_0019` / `CUSTOMER_10841`, `kind` [`b2b_company` | `b2c_private` | `mor_platform` | `tax_authority` | `owner_private`], `name`, `country CHAR(2)`, `eu_member BOOLEAN`, `vat_id`, `email`, `address_json`, `mor_mode` [`none` | `gross_plus_fee` | `net_wholesale`], `default_category_code`, `created_at`).
4. **`acc.documents`** — Immutable receipt & E-Rechnung registry (`id`, `pseudonym_doc_code TEXT UNIQUE` e.g. `DOC_2026_0042`, `source` [`mail` | `upload` | `generated_invoice`], `source_mail_id`, `original_filename`, `mime_type`, `format` [`pdf` | `xrechnung_xml` | `zugferd_pdf` | `image` | `csv`], `sha256 CHAR(64) UNIQUE`, `size_bytes`, `vault_rel_path`, `parsed_einvoice_json JSONB`, `archived_at TIMESTAMPTZ NOT NULL`). **Protected by DB trigger against UPDATE/DELETE of hash/path/format!**
5. **`acc.bookings`** — **Append-Only GoBD Journal**:
   - `id UUID PRIMARY KEY`, `journal_seq BIGSERIAL UNIQUE` (gap-free running number!)
   - `entry_type TEXT` (`draft` | `posted` | `reversal` | `replacement`)
   - `reverses_booking_id UUID REFERENCES acc.bookings(id)`
   - `supersedes_booking_id UUID REFERENCES acc.bookings(id)`
   - `correction_reason TEXT`
   - `finance_tx_id UUID` (frozen snapshot reference to `core.finance` tx, nullable for cash/non-bank AfA)
   - `finance_tx_snapshot JSONB` (immutable copy taken at booking time!)
   - `document_id UUID REFERENCES acc.documents(id)`
   - `entity_id UUID REFERENCES acc.entities(id)`
   - `direction TEXT` (`income` | `expense` | `privateinlage` | `privatentnahme` | `vat_payment` | `asset_afa`)
   - `invoice_date DATE`, `service_date DATE`, `payment_date DATE`, `euer_tax_year INT NOT NULL`
   - `is_ten_day_rule BOOLEAN NOT NULL DEFAULT FALSE`
   - `tax_regime_snapshot TEXT NOT NULL` (`kleinunternehmer` | `regelbesteuerung`)
   - `tax_rule TEXT NOT NULL` (`ku_19` | `ust_19` | `ust_7` | `ust_0_export` | `eu_b2b_rc_out` | `rc_13b_eu_in` | `rc_13b_noneu_in` | `oss_eu_b2c` | `non_taxable_private`)
   - `net_cents BIGINT NOT NULL`, `vat_cents BIGINT NOT NULL`, `gross_cents BIGINT NOT NULL`
   - `reverse_charge_vat_cents BIGINT NOT NULL DEFAULT 0`, `vorsteuer_cents BIGINT NOT NULL DEFAULT 0`
   - `original_currency CHAR(3) DEFAULT 'EUR'`, `original_amount_cents BIGINT`, `fx_rate NUMERIC(18,8)`
   - `category_code TEXT NOT NULL`, `euer_kennzahl TEXT`, `ustva_kennzahl TEXT`
   - `description TEXT NOT NULL`
   - `period_lock_id UUID REFERENCES acc.period_locks(id)`
   - `posted_at TIMESTAMPTZ`, `created_by TEXT`, `created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()`
   - **DB Immutability Trigger:** Once `entry_type != 'draft'`, ANY `UPDATE` (except attaching `period_lock_id` when `period_lock_id IS NULL`) or `DELETE` raises `EXCEPTION 'GoBD violation: posted accounting bookings are immutable; create a reversal entry instead'`.
6. **`acc.assets`** — Fixed asset & AfA register (`id`, `name`, `purchase_booking_id`, `acquisition_date`, `net_cents`, `gross_cents`, `depreciable_cents`, `method` [`gwg_instant` | `digital_1y` | `linear_afa`], `useful_life_months`, `disposal_date`, `created_at`).
7. **`acc.outgoing_invoices`** — Outgoing invoice ledger (`id`, `invoice_number TEXT UNIQUE`, `status` [`draft` | `issued` | `paid` | `cancelled`], `cancels_invoice_id`, `entity_id`, `issue_date`, `service_date`, `due_date`, `tax_regime_snapshot`, `lines_json JSONB`, `net_cents`, `vat_cents`, `gross_cents`, `zugferd_doc_id`, `xrechnung_doc_id`, `sent_via_mail_at`, `paid_booking_id`).
8. **`acc.period_locks`** — Cryptographic *Festschreibung* (`id`, `period_type` [`month` | `quarter` | `year`], `period_key TEXT UNIQUE` e.g. `2026-Q1` / `2026`, `booking_count INT`, `prev_hash CHAR(64)`, `chain_hash CHAR(64)`, `locked_by`, `locked_at`).
9. **`acc.audit_log`** — Append-only audit trail (`id BIGSERIAL`, `actor`, `action`, `target_type`, `target_id`, `details_json`, `created_at`). Trigger blocks UPDATE/DELETE!
10. **`acc.audit_findings`** — Persisted warnings from Tier-1 deterministic rules AND Tier-2 Frontier AI audits (`id`, `source` [`deterministic` | `ai_chat`], `severity` [`critical` | `warning` | `info`], `rule_code`, `booking_id`, `title`, `explanation`, `suggested_fix`, `status` [`open` | `resolved` | `dismissed`], `created_at`).

---

## 5. Two-Layer Audit Engine & Pseudonymized AI Chat Bridge

### 5.1 Layer 1: Deterministic Go Rules Engine (Continuous, Zero LLM Cost)
Runs automatically on every new booking, bank feed event, or on-demand ("Check Now"):
* `UNMATCHED_BANK_TX`: Business bank/PayPal transaction older than 7 days with no linked booking.
* `MISSING_RECEIPT`: Expense booking > €0 without an attached `acc_documents` row (Eigenbeleg reminder!).
* `KU_THRESHOLD_25K` / `KU_THRESHOLD_100K`: Live YTD net revenue progress bar against **€25,000** (next-year switch) and **€100,000** (immediate mid-year switch!) with alerts at 70%, 85%, 95%, 100%.
* `TEN_DAY_RULE_CHECK`: Recurring booking paid between Dec 22 and Jan 10 — prompts verification of `euer_tax_year`.
* `REVERSE_CHARGE_13B_SUSPECT`: Incoming expense from non-DE `b2b_company` with `vat_cents == 0` not tagged as `rc_13b_*`.
* `GWG_THRESHOLD_CHECK`: Equipment/hardware expense > €800 net booked as immediate operating expense instead of `acc_assets` AfA.
* `DUPLICATE_INVOICE`: Same `entity_id` + invoice number + gross amount within 365 days.
* `EINVOICE_MISSING_FIELDS`: Parsed invoice missing mandatory § 14 UStG fields (seller address, tax/VAT ID, invoice number, service date).
* `MOR_NET_BOOKING_SUSPECT`: Known MoR platform payout (Unity/Steam/PayPal) where `fee_cents > 0` wasn't split or configured.
* `OSS_THRESHOLD_10K`: Direct EU B2C sales approaching €10,000 EU-wide threshold.

### 5.2 Layer 2: Reference-Censored (Pseudonymized) Tool Bridge for Core AI Chat
Exposes `GET /assistant/tools` to HomeCore Core's Built-in AI Chat (**all tools require `consent_mode: hold_to_approve`**):
1. `accounting.get_audit_bundle` (`period`, `include_drafts`, `focus_area`)
2. `accounting.inspect_booking` (`booking_id`)
3. `accounting.get_tax_summary` (`year`, `quarter_optional`)
4. `accounting.propose_audit_findings` (writes ONLY non-destructive advisory rows into `acc.audit_findings` — NEVER modifies `acc.bookings`!)

#### Strict Pseudonymization & Scrubbing Pipeline (`modules/accounting/internal/redactor/`)
**ZERO-LEAK SECURITY INVARIANT:** Before any JSON leaves `core.accounting` toward Core AI Chat (and also shown in the Hold-to-Approve *"Exakte Daten prüfen"* preview!):
1. **Entity Tokenization:** Every `acc.entities` record is replaced with its deterministic `pseudonym_code` (`VENDOR_0019`, `CUSTOMER_10841`, `PERSON_0007`), preserving ONLY structural tax attributes: `{ ref, kind, country, eu_member, has_vat_id, vat_id_country, is_mor_platform, mor_mode }`.
2. **Owner / Business PII Stripping:** Never emit `owner_name`, `business_name`, `address`, `steuernummer`, `ust_idnr`, or real IBANs (emit `BUSINESS_IBAN_01`, `PRIVATE_IBAN_01`, `has_own_ust_idnr: true`).
3. **Free-Text Scrubbing (`description`, `Verwendungszweck`, invoice line items):**
   - Pass 1 (Dictionary scrub): Case-insensitive replacement of every known entity name, owner name, email, and IBAN from DB with its token.
   - Pass 2 (Regex scrub): Scrub any residual IBANs (`[A-Z]{2}\d{2}[A-Z0-9]{11,30}`), BICs, email addresses, phone numbers, German Steuernummern, and VAT IDs (preserving country prefix like `VAT_ID_IE_REDACTED`).
4. **Local UI Re-hydration:** HomeCore UI fetches a local-only session lookup map (`GET /m/core.accounting/pseudonyms/resolve`, authenticated to admin browser only, NEVER exposed to AI Chat!) so the user can toggle real names on/off when reading the AI's audit report.

---

## 6. Top Technical & Legal Traps (Must-Avoid Checklist for Astra 6.3)

| # | Trap | Why It Hurts | Mandatory Guardrail |
| :--- | :--- | :--- | :--- |
| **1** | **Retroactive Kleinunternehmer Toggle** | A single boolean `is_kleinunternehmer` corrupts past years' EÜR/UStVA when you flip it in 2027! | Always resolve regime from time-bounded `acc.tax_regimes` by booking date; store `tax_regime_snapshot` on every booking. |
| **2** | **Outdated €22k / €50k Thresholds** | Law changed Jan 1, 2025 (JStG 2024). Old thresholds cause wrong tax alerts. | Hardcode 2025+ limits: **€25,000 prior-year net**, **€100,000 hard mid-year current-year net** (immediate cutoff!), **€25,000 founding year**. |
| **3** | **Thinking Kleinunternehmer Skip § 13b Reverse Charge** | #1 indie dev audit trap: buying AWS/GitHub/OpenAI/Adobe triggers 19% German VAT owed *with €0 Vorsteuer deduction*. | Run § 13b Reverse Charge detector in **BOTH** Kleinunternehmer and Regelbesteuerung modes! |
| **4** | **Soft-Updating Posted Bookings** | Running `SQL UPDATE` on `acc.bookings` violates GoBD *Unveränderbarkeit* and can trigger *Finanzamt Hinzuschätzung*. | Enforce via **PostgreSQL `BEFORE UPDATE OR DELETE` trigger** + atomic Storno + Replacement helper. |
| **5** | **Flattening / Re-saving ZUGFeRD or XRechnung** | Losing the embedded XML invalidates legal E-Rechnung archiving (mandatory since 2025). | Store raw original bytes untouched in `/data/accounting-vault/` (`0444`) + SHA-256 before parsing. |
| **6** | **PII Leaking in Free-Text `Verwendungszweck`** | Tokenizing only `counterparty_name` fails if `"Max Mustermann DE89..."` is also inside `description`! | Mandatory 2-pass redactor (DB entity dictionary + IBAN/email/phone/tax-ID regex) + adversarial unit tests verifying zero leaks. |
| **7** | **GWG €800 Gross vs. Net Confusion** | Kleinunternehmer compare against €800 net for GWG eligibility, but deduct the full **gross** purchase price. | Separate `net_cents`, `gross_cents`, and `depreciable_cents` explicitly in `acc.assets`. |
| **8** | **Floating-Point VAT Rounding** | `19.99 * 0.19` in floats causes 1-cent ELSTER validation mismatches across 500 bookings. | Integer `BIGINT` cents everywhere + German *kaufmännische Rundung* (half-away-from-zero) helper with unit tests. |
| **9** | **Unity / Steam / MoR Payout Confusion** | Unity Technologies (Ireland/Denmark vs US) + 30% cut + USD→EUR FX causes net-booking errors and missed ZM/Reverse Charge rules. | Built-in MoR Platform Profile config (`gross_plus_fee` vs `net_wholesale`, counterparty country, FX actual-settlement EUR booking). |
| **10** | **Gaps in Outgoing Invoice Numbers** | Deleting a finalized invoice creates a gap (`RE-2026-0004` → `0006`) that auditors immediately flag. | Assign `invoice_number` ONLY on finalization (`draft → issued`) under a DB lock; cancel only via *Stornorechnung*. |
| **11** | **Accidental `purgeData` Uninstall** | Deleting `/data/accounting-vault` violates 8–10 year statutory retention (§ 147 AO). | Block `purgeData` in Core for `core.accounting` without explicit Z3 export confirmation + automated backup reminders. |
| **12** | **Hardcoded Yearly EÜR Kennzahlen** | BMF occasionally renumbers lines on *Anlage EÜR*. | Load Kennzahl mappings from versioned JSON files (`mappings/euer_2025.json`, `mappings/euer_2026.json`) selectable per tax year. |

---

## 7. UI Mockup Brief for Claude Fable 5.2

Lead 2 commissions **Claude Fable 5.2** for `mockups/accounting-fable-5.2.html` (desktop) and `mockups/accounting-fable-5.2-mobile.html` (mobile portrait), strictly using HomeCore skin variables (`sdk/go/moduleui/base.css`):

1. **Accounting Overview Dashboard:**
   - Current Tax Regime badge (`Kleinunternehmer § 19 UStG` vs `Regelbesteuerung`) + **€25k / €100k Revenue Progress Meter**,
   - YTD Income / Expenses / Preliminary Profit (EÜR), Open Action Inbox (unmatched bank tx, incoming email E-Rechnungen, open Audit Findings),
   - Primary CTA: **"KI-Audit im Chat starten"** (opens Core AI Chat pre-filled with `"Mach ein Audit für meine Buchführung (<period>)"`, triggering the Hold-to-Approve consent card!).
2. **Bookings Ledger & Document Inbox:**
   - Split view: incoming receipts/E-Rechnungen & unmatched `core.finance` business transactions on left; smart booking form on right (auto-filled from XRechnung/ZUGFeRD XML, tax rule selector, § 13b Reverse Charge indicator, 10-day rule toggle, GoBD Storno History drawer).
3. **Buhl Steuer / Tax Reports View (Tabbed):**
   - **Tab 1 — Anlage EÜR (Buhl Steuer Copy-Table):** Clean table grouped by official sections with `Kennzahl` pill (`Kz 111`, `Kz 183`, ...), official German label, exact EUR total, 1-click Copy button, and expandable booking breakdown.
   - **Tab 2 — UStVA** (visible in Regelbesteuerung OR whenever § 13b Reverse Charge liability exists!), **Tab 3 — ZM (EU B2B)**, **Tab 4 — EU OSS**, **Tab 5 — Anlagevermögen / AfA**.
4. **Outgoing Invoices:** Draft/Issue/Cancel flow, live ZUGFeRD PDF preview + XRechnung XML download, 1-click "Per Mail senden" (via `core.mail`).
5. **Settings & GoBD Compliance Vault:**
   - **1-Checkbox Tax Regime Switch** (with effective-date modal + timeline of past regimes),
   - MoR Platform Profiles (Unity / Steam / Paddle / Stripe),
   - **Period Locking (*Festschreibung*)** & live SHA-256 Chain Integrity Check badge,
   - One-click **GoBD Z3 Export ZIP** & **Verfahrensdokumentation** preview/download.

---

## 8. Verification & Definition of Done

* `go vet ./modules/accounting/...` & `go test -race ./modules/accounting/...` — 100% passing, including:
  * **GoBD Trigger Tests:** Attempt raw `SQL UPDATE` / `SQL DELETE` on posted `acc.bookings`, `acc.documents`, `acc.audit_log` → MUST fail with DB error!
  * **Storno & Hash-Chain Tests:** Edit posted booking → verifies reversal + replacement rows sum accurately; period lock hash chain detects any 1-byte tamper.
  * **Tax Regime Cutover Tests:** Flip checkbox mid-year or Jan 1 → verify historical Kleinunternehmer bookings remain untouched while new bookings calculate 19%/7% USt + Vorsteuer + UStVA Kennzahlen accurately.
  * **§ 13b Reverse Charge Tests:** Foreign EU & Non-EU SaaS in both Kleinunternehmer (owed USt, €0 Vorsteuer) and Regelbesteuerung (owed USt + matching Vorsteuer).
  * **E-Rechnung Roundtrip Tests:** Generate ZUGFeRD PDF/A-3b + XRechnung 3.0 XML → parse back with `speedata/einvoice` → assert exact roundtrip equality & untouched raw SHA-256 archive.
  * **Pseudonymization Zero-Leak Fuzz Tests:** Seed realistic German names, IBANs, emails, addresses, and Steuernummern into entities AND free-text `description`/`Verwendungszweck` → assert **zero occurrences** of any raw PII string in any `/assistant/execute/*` output!
  * **Z3 Export Validator Test:** Export ZIP → validate `index.xml` against `gdpdu-01-08-2002.dtd` and verify every CSV row & referenced document exists inside the archive.
* `docker build -f modules/accounting/Dockerfile .` succeeds as non-root `UID 10001` and runs cleanly with **zero internet egress** (`network.egress: []`).
* Verified in HomeCore Web UI (`forest-dusk` + `classic-split`, dark + light) and Android Companion WebView.
