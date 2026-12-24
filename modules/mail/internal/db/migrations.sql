-- Core installs pg_trgm before modules start.

CREATE TABLE IF NOT EXISTS mail_accounts (
    id TEXT PRIMARY KEY,
    label TEXT NOT NULL,
    email_address TEXT NOT NULL,
    color TEXT NOT NULL DEFAULT '#3b82f6',
    provider TEXT NOT NULL DEFAULT 'custom', -- gmail | custom
    imap_host TEXT NOT NULL,
    imap_port INTEGER NOT NULL DEFAULT 993,
    smtp_host TEXT NOT NULL,
    smtp_port INTEGER NOT NULL DEFAULT 465,
    username TEXT NOT NULL,
    password_enc TEXT NOT NULL,
    sync_mode TEXT NOT NULL DEFAULT 'two_way', -- two_way | two_way_keep_archive | pull_only | pull_and_delete
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    last_uid BIGINT NOT NULL DEFAULT 0,
    last_sync_at TIMESTAMPTZ,
    last_error TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS mail_messages (
    id TEXT PRIMARY KEY,
    account_id TEXT NOT NULL REFERENCES mail_accounts(id) ON DELETE CASCADE,
    folder TEXT NOT NULL DEFAULT 'INBOX',
    imap_uid BIGINT NOT NULL DEFAULT 0,
    message_id_hdr TEXT NOT NULL DEFAULT '',
    in_reply_to TEXT NOT NULL DEFAULT '',
    thread_key TEXT NOT NULL DEFAULT '',
    from_addr TEXT NOT NULL DEFAULT '',
    from_name TEXT NOT NULL DEFAULT '',
    to_addrs TEXT[] NOT NULL DEFAULT '{}',
    to_addrs_text TEXT NOT NULL DEFAULT '',
    cc_addrs TEXT[] NOT NULL DEFAULT '{}',
    subject TEXT NOT NULL DEFAULT '',
    snippet TEXT NOT NULL DEFAULT '',
    body_plain TEXT NOT NULL DEFAULT '',
    body_html TEXT NOT NULL DEFAULT '',
    is_read BOOLEAN NOT NULL DEFAULT FALSE,
    is_starred BOOLEAN NOT NULL DEFAULT FALSE,
    is_archived BOOLEAN NOT NULL DEFAULT FALSE,
    is_deleted BOOLEAN NOT NULL DEFAULT FALSE,
    labels TEXT[] NOT NULL DEFAULT '{}',
    has_attachments BOOLEAN NOT NULL DEFAULT FALSE,
    raw_blob_sha TEXT NOT NULL DEFAULT '',
    received_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    uidvalidity BIGINT NOT NULL DEFAULT 0
);

-- Trigram GIN indexes enable instant German compound substring search ("Holz" -> "Holzleiste")
CREATE INDEX IF NOT EXISTS idx_mail_subject_trgm ON mail_messages USING GIN (subject gin_trgm_ops);
CREATE INDEX IF NOT EXISTS idx_mail_body_trgm ON mail_messages USING GIN (body_plain gin_trgm_ops);
CREATE INDEX IF NOT EXISTS idx_mail_from_trgm ON mail_messages USING GIN (from_addr gin_trgm_ops);
CREATE INDEX IF NOT EXISTS idx_mail_to_trgm ON mail_messages USING GIN (to_addrs_text gin_trgm_ops);
CREATE INDEX IF NOT EXISTS idx_mail_received ON mail_messages (is_deleted, is_archived, received_at DESC);
CREATE INDEX IF NOT EXISTS idx_mail_account ON mail_messages (account_id, received_at DESC);

CREATE TABLE IF NOT EXISTS mail_attachments (
    id TEXT PRIMARY KEY,
    message_id TEXT NOT NULL REFERENCES mail_messages(id) ON DELETE CASCADE,
    filename TEXT NOT NULL,
    content_type TEXT NOT NULL,
    size_bytes BIGINT NOT NULL DEFAULT 0,
    blob_sha TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_mail_attachments_message ON mail_attachments(message_id);

CREATE TABLE IF NOT EXISTS mail_rules (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    priority INTEGER NOT NULL DEFAULT 100,
    match_mode TEXT NOT NULL DEFAULT 'all', -- all | any | none
    conditions JSONB NOT NULL DEFAULT '[]'::jsonb,
    actions JSONB NOT NULL DEFAULT '{}'::jsonb,
    safety_mode TEXT NOT NULL DEFAULT 'auto', -- auto | approve
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

ALTER TABLE mail_accounts
    ADD COLUMN IF NOT EXISTS uidvalidity BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS backfill_until BIGINT,
    ADD COLUMN IF NOT EXISTS initial_since TIMESTAMPTZ;

-- Mark legacy rows delivered once, without replaying the entire mailbox.
ALTER TABLE mail_messages
    ADD COLUMN IF NOT EXISTS published_at TIMESTAMPTZ DEFAULT NOW(),
    ADD COLUMN IF NOT EXISTS backfill BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS uidvalidity BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS llm_category TEXT,
    ADD COLUMN IF NOT EXISTS llm_labels TEXT[] NOT NULL DEFAULT '{}',
    ADD COLUMN IF NOT EXISTS llm_summary TEXT,
    ADD COLUMN IF NOT EXISTS llm_extracted JSONB,
    ADD COLUMN IF NOT EXISTS llm_provider TEXT,
    ADD COLUMN IF NOT EXISTS llm_model TEXT,
    ADD COLUMN IF NOT EXISTS possible_prompt_injection BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS enriched_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS bcc_addrs TEXT[] NOT NULL DEFAULT '{}',
    ADD COLUMN IF NOT EXISTS auth_spf TEXT NOT NULL DEFAULT 'none',
    ADD COLUMN IF NOT EXISTS auth_dkim TEXT NOT NULL DEFAULT 'none',
    ADD COLUMN IF NOT EXISTS auth_dmarc TEXT NOT NULL DEFAULT 'none';
ALTER TABLE mail_messages ALTER COLUMN published_at DROP DEFAULT,
    DROP CONSTRAINT IF EXISTS mail_messages_account_id_folder_imap_uid_key;
CREATE UNIQUE INDEX IF NOT EXISTS mail_uid ON mail_messages(account_id,folder,uidvalidity,imap_uid);
CREATE INDEX IF NOT EXISTS mail_outbox ON mail_messages(created_at) WHERE published_at IS NULL AND folder='INBOX';

CREATE TABLE IF NOT EXISTS mail_ingest_failures (
    account_id TEXT NOT NULL REFERENCES mail_accounts(id) ON DELETE CASCADE,
    uidvalidity BIGINT NOT NULL,
    imap_uid BIGINT NOT NULL,
    attempts INTEGER NOT NULL,
    last_error TEXT NOT NULL,
    quarantined_at TIMESTAMPTZ,
    PRIMARY KEY (account_id,uidvalidity,imap_uid)
);

CREATE TABLE IF NOT EXISTS mail_providers (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    imap_host TEXT NOT NULL,
    imap_port INTEGER NOT NULL DEFAULT 993,
    smtp_host TEXT NOT NULL,
    smtp_port INTEGER NOT NULL DEFAULT 465,
    default_sync_mode TEXT NOT NULL DEFAULT 'two_way', -- two_way | two_way_keep_archive | pull_only | pull_and_delete
    username_mode TEXT NOT NULL DEFAULT 'email',       -- email | local_part | manual
    auth_hint TEXT NOT NULL DEFAULT '',
    builtin BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_mail_providers_name_lower ON mail_providers (lower(name));

INSERT INTO mail_providers (id, name, imap_host, imap_port, smtp_host, smtp_port, default_sync_mode, username_mode, auth_hint, builtin)
VALUES ('gmail', 'Gmail', 'imap.gmail.com', 993, 'smtp.gmail.com', 465, 'two_way', 'email', 'Use a Google App Password (16 characters).', TRUE)
ON CONFLICT (id) DO NOTHING;

ALTER TABLE mail_accounts
    ADD COLUMN IF NOT EXISTS provider_id TEXT REFERENCES mail_providers(id) ON DELETE SET NULL;

UPDATE mail_accounts
SET provider_id = 'gmail'
WHERE provider_id IS NULL AND (provider = 'gmail' OR lower(imap_host) = 'imap.gmail.com');

ALTER TABLE mail_accounts
    ADD COLUMN IF NOT EXISTS account_group TEXT NOT NULL DEFAULT '';

ALTER TABLE mail_messages
    ADD COLUMN IF NOT EXISTS is_spam BOOLEAN NOT NULL DEFAULT FALSE;

CREATE INDEX IF NOT EXISTS idx_mail_labels ON mail_messages USING GIN (labels);

-- Ensure previously enriched messages carry their AI category as a real label.
UPDATE mail_messages
SET labels = array_append(labels, lower(trim(llm_category)))
WHERE enriched_at IS NOT NULL
  AND llm_category IS NOT NULL
  AND trim(llm_category) <> ''
  AND lower(trim(llm_category)) <> 'other'
  AND NOT (lower(trim(llm_category)) = ANY(labels));
