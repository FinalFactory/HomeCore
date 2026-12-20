-- Core installs pg_trgm before modules start.
CREATE TABLE IF NOT EXISTS calendar_calendars (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL CHECK (btrim(name) <> ''),
    color TEXT NOT NULL DEFAULT '#387858'
);
INSERT INTO calendar_calendars (id,name) VALUES ('default','Personal') ON CONFLICT DO NOTHING;

CREATE TABLE IF NOT EXISTS calendar_events (
    id TEXT PRIMARY KEY,
    calendar_id TEXT NOT NULL REFERENCES calendar_calendars(id),
    title TEXT NOT NULL CHECK (btrim(title) <> ''),
    location TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    start_at TIMESTAMPTZ NOT NULL,
    end_at TIMESTAMPTZ NOT NULL CHECK (end_at > start_at),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE calendar_events ADD COLUMN IF NOT EXISTS all_day BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE calendar_events ADD COLUMN IF NOT EXISTS uid TEXT NOT NULL DEFAULT '';
-- Match native events against the UID written by the export, too.
CREATE UNIQUE INDEX IF NOT EXISTS calendar_event_uid ON calendar_events
    (calendar_id, COALESCE(NULLIF(uid,''),id || '@homecore'));
CREATE INDEX IF NOT EXISTS calendar_events_range ON calendar_events(start_at,end_at);
CREATE INDEX IF NOT EXISTS calendar_title_trgm ON calendar_events USING gin(title gin_trgm_ops);
CREATE INDEX IF NOT EXISTS calendar_location_trgm ON calendar_events USING gin(location gin_trgm_ops);
CREATE INDEX IF NOT EXISTS calendar_description_trgm ON calendar_events USING gin(description gin_trgm_ops);

-- Retain consumed IDs even if the user later deletes the event.
CREATE TABLE IF NOT EXISTS calendar_applied_approvals (
    approval_id TEXT PRIMARY KEY
);
