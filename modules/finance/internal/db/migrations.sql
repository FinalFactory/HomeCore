CREATE EXTENSION IF NOT EXISTS pg_trgm;
CREATE TABLE IF NOT EXISTS finance_connections (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 kind text NOT NULL CHECK(kind IN ('fints','paypal','csv_manual','mor_api')),
 name text NOT NULL CHECK(trim(name)<>''),
 institution_blz text, fints_url text, fints_product_id text, tan_mechanism text,
 encrypted_credentials text NOT NULL, encrypted_state_blob text,
 status text NOT NULL DEFAULT 'active' CHECK(status IN ('active','tan_required','auth_locked','error')),
 consecutive_auth_failures integer NOT NULL DEFAULT 0, last_sync_at timestamptz, last_error text,
 default_scope text NOT NULL DEFAULT 'private' CHECK(default_scope IN ('private','business','mixed')),
 sync_token uuid, sync_started_at timestamptz, created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS finance_accounts (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), connection_id uuid REFERENCES finance_connections ON DELETE SET NULL,
 external_id text, name text NOT NULL CHECK(trim(name)<>''), iban text, bic text,
 currency char(3) NOT NULL DEFAULT 'EUR' CHECK(currency ~ '^[A-Z]{3}$'),
 account_type text NOT NULL DEFAULT 'checking' CHECK(account_type IN ('checking','savings','credit_card','paypal','platform_balance','cash')),
 scope text NOT NULL DEFAULT 'private' CHECK(scope IN ('private','business','mixed')),
 current_balance_cents bigint NOT NULL DEFAULT 0, balance_updated_at timestamptz,
 color text, archived boolean NOT NULL DEFAULT false, created_at timestamptz NOT NULL DEFAULT now(),
 UNIQUE(connection_id,external_id)
);
CREATE TABLE IF NOT EXISTS finance_categories (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), name text UNIQUE NOT NULL CHECK(trim(name)<>''),
 parent_id uuid REFERENCES finance_categories ON DELETE SET NULL CHECK(parent_id<>id),
 scope text NOT NULL DEFAULT 'both' CHECK(scope IN ('private','business','both')),
 icon text, color text, default_euer_hint text, monthly_budget_cents bigint CHECK(monthly_budget_cents>=0),
 currency char(3) NOT NULL DEFAULT 'EUR' CHECK(currency ~ '^[A-Z]{3}$')
);
INSERT INTO finance_categories(name,scope,icon) VALUES
 ('Lebensmittel / Groceries','private','basket'),('Wohnen / Housing','private','home'),
 ('Gehalt / Salary','private','wallet'),('Freizeit / Leisure','private','heart'),
 ('Reisen / Travel','both','train'),('Software & Lizenzen / Licenses','business','code'),
 ('Hosting & Server','business','cloud'),('Plattform-Erlöse / Sales','business','shop'),
 ('Steuern / Taxes','business','receipt'),('Gebühren / Fees','both','card')
 ON CONFLICT DO NOTHING;
CREATE TABLE IF NOT EXISTS finance_transactions (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), account_id uuid NOT NULL REFERENCES finance_accounts,
 fingerprint text NOT NULL, bank_reference text,
 status text NOT NULL CHECK(status IN ('pending','booked')), booking_date date NOT NULL, value_date date,
 amount_cents bigint NOT NULL, currency char(3) NOT NULL DEFAULT 'EUR' CHECK(currency ~ '^[A-Z]{3}$'),
 original_amount_cents bigint, original_currency char(3) CHECK(original_currency ~ '^[A-Z]{3}$'), fx_rate numeric(18,8),
 fee_cents bigint, counterparty_name text, counterparty_iban text, counterparty_bic text, purpose text,
 normalized_merchant text, category_id uuid REFERENCES finance_categories ON DELETE SET NULL,
 tags text[] NOT NULL DEFAULT '{}', business_relevance text NOT NULL DEFAULT 'none'
 CHECK(business_relevance IN ('none','auto_business','privateinlage','privatentnahme','split')),
 business_share_bps integer CHECK(business_share_bps BETWEEN 0 AND 10000),
 CHECK(business_relevance<>'split' OR business_share_bps IS NOT NULL),
 linked_transfer_tx_id uuid REFERENCES finance_transactions ON DELETE SET NULL,
 llm_confidence real CHECK(llm_confidence BETWEEN 0 AND 1),
 llm_status text NOT NULL DEFAULT 'pending' CHECK(llm_status IN ('pending','tagged','manual_override','skipped')),
 possible_prompt_injection boolean NOT NULL DEFAULT false, is_recurring_candidate boolean NOT NULL DEFAULT false,
 raw_payload jsonb, created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(),
 UNIQUE(account_id,fingerprint)
);
CREATE INDEX IF NOT EXISTS finance_purpose ON finance_transactions USING gin(purpose gin_trgm_ops);
CREATE INDEX IF NOT EXISTS finance_party ON finance_transactions USING gin(counterparty_name gin_trgm_ops);
CREATE INDEX IF NOT EXISTS finance_merchant ON finance_transactions USING gin(normalized_merchant gin_trgm_ops);
CREATE INDEX IF NOT EXISTS finance_reference ON finance_transactions(account_id,bank_reference);
CREATE INDEX IF NOT EXISTS finance_pending ON finance_transactions(account_id,amount_cents,booking_date);
CREATE INDEX IF NOT EXISTS finance_feed ON finance_transactions(updated_at,id);
CREATE INDEX IF NOT EXISTS finance_recent ON finance_transactions(booking_date,id);
CREATE INDEX IF NOT EXISTS finance_tx_iban ON finance_transactions(counterparty_iban) WHERE counterparty_iban IS NOT NULL AND counterparty_iban <> '';
CREATE INDEX IF NOT EXISTS finance_tx_category ON finance_transactions(category_id);
CREATE INDEX IF NOT EXISTS finance_tx_llm ON finance_transactions(llm_status);
CREATE TABLE IF NOT EXISTS finance_settings (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 ai_enabled boolean NOT NULL DEFAULT true,
 ai_provider text NOT NULL DEFAULT 'ollama' CHECK(ai_provider IN ('ollama','openai')),
 ai_provider_id text NOT NULL DEFAULT '',
 ai_model text NOT NULL DEFAULT '',
 ollama_url text NOT NULL DEFAULT '',
 ollama_model text NOT NULL DEFAULT 'qwen3.5:4b',
 openai_base_url text NOT NULL DEFAULT '',
 openai_model text NOT NULL DEFAULT 'gpt-4o-mini',
 openai_api_key_enc text NOT NULL DEFAULT '',
 auto_tag_on_import boolean NOT NULL DEFAULT true,
 updated_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE finance_settings ADD COLUMN IF NOT EXISTS ai_provider_id text NOT NULL DEFAULT '';
ALTER TABLE finance_settings ADD COLUMN IF NOT EXISTS ai_model text NOT NULL DEFAULT '';
INSERT INTO finance_settings DEFAULT VALUES ON CONFLICT DO NOTHING;
CREATE TABLE IF NOT EXISTS finance_rules (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), counterparty_iban text, substring text,
 CHECK(coalesce(nullif(trim(counterparty_iban),''),nullif(trim(substring),'')) IS NOT NULL),
 normalized_merchant text, category_id uuid REFERENCES finance_categories ON DELETE SET NULL,
 tags text[] NOT NULL DEFAULT '{}', business_relevance text CHECK(business_relevance IN ('none','auto_business','privateinlage','privatentnahme','split')),
 business_share_bps integer CHECK(business_share_bps BETWEEN 0 AND 10000),
 CHECK(business_relevance<>'split' OR business_share_bps IS NOT NULL),
 priority integer NOT NULL DEFAULT 0, created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS finance_recurring (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), account_id uuid NOT NULL REFERENCES finance_accounts ON DELETE CASCADE,
 name text NOT NULL, frequency text NOT NULL CHECK(frequency IN ('monthly','quarterly','yearly')),
 expected_amount_cents bigint NOT NULL, currency char(3) NOT NULL DEFAULT 'EUR' CHECK(currency ~ '^[A-Z]{3}$'),
 next_due date NOT NULL, confirmed boolean NOT NULL DEFAULT false, price_change boolean NOT NULL DEFAULT false,
 UNIQUE(account_id,name,currency)
);
CREATE TABLE IF NOT EXISTS finance_merchant_profiles (
 merchant_key text PRIMARY KEY CHECK(trim(merchant_key) <> '' AND merchant_key = lower(trim(merchant_key))),
 display_name text NOT NULL CHECK(trim(display_name) <> ''),
 duplicate_check_level text NOT NULL DEFAULT 'normal' CHECK(duplicate_check_level IN ('strict','normal','relaxed','off')),
 notes text NOT NULL DEFAULT '',
 updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS finance_tan_sessions (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), connection_id uuid NOT NULL REFERENCES finance_connections ON DELETE CASCADE,
 encrypted_paused_blob text NOT NULL, challenge_text text NOT NULL, challenge_hhduc text,
 decoupled boolean NOT NULL, status text NOT NULL DEFAULT 'pending', expires_at timestamptz NOT NULL DEFAULT now()+interval '5 minutes'
);
-- A committed change and its JetStream notification must survive the same failures.
CREATE TABLE IF NOT EXISTS finance_outbox (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, subject text NOT NULL, envelope jsonb NOT NULL
);
CREATE OR REPLACE VIEW finance_entries AS
 SELECT t.*,a.scope AS account_scope,
 (a.scope='business' OR t.business_relevance IN ('auto_business','privateinlage','privatentnahme','split')) AS business
 FROM finance_transactions t JOIN finance_accounts a ON a.id=t.account_id;
