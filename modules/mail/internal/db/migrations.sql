CREATE EXTENSION IF NOT EXISTS pg_trgm;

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
    UNIQUE (account_id, folder, imap_uid)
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
