CREATE TABLE IF NOT EXISTS boot_events (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    occurred_at TIMESTAMPTZ NOT NULL,
    kind TEXT NOT NULL,
    path TEXT NOT NULL,
    remote_addr TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS boot_events_occurred_at_idx ON boot_events (occurred_at DESC);

ALTER TABLE boot_events ADD COLUMN IF NOT EXISTS mac TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS boot_events_mac_idx ON boot_events (mac, occurred_at DESC);

ALTER TABLE boot_events ADD COLUMN IF NOT EXISTS machine_key TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS boot_events_machine_key_idx ON boot_events (machine_key, occurred_at DESC);

ALTER TABLE boot_events ADD COLUMN IF NOT EXISTS status INTEGER NOT NULL DEFAULT 0;
ALTER TABLE boot_events ADD COLUMN IF NOT EXISTS bytes BIGINT NOT NULL DEFAULT 0;
ALTER TABLE boot_events ADD COLUMN IF NOT EXISTS size BIGINT NOT NULL DEFAULT 0;

CREATE TABLE IF NOT EXISTS machine_local_boot (
    machine_key TEXT PRIMARY KEY CHECK (machine_key <> ''),
    mac TEXT NOT NULL DEFAULT '' CHECK (mac = '' OR mac ~ '^[0-9a-f]{2}(:[0-9a-f]{2}){5}$'),
    installation_id BIGINT NOT NULL DEFAULT 0,
    source TEXT NOT NULL CHECK (source IN ('choice', 'manual')),
    set_by TEXT NOT NULL DEFAULT '',
    set_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS install_report_tokens (
    token_hash TEXT PRIMARY KEY CHECK (token_hash ~ '^[0-9a-f]{64}$'),
    machine_key TEXT NOT NULL DEFAULT '',
    mac TEXT NOT NULL CHECK (mac ~ '^[0-9a-f]{2}(:[0-9a-f]{2}){5}$'),
    installation_id BIGINT NOT NULL DEFAULT 0,
    os_kind TEXT NOT NULL CHECK (os_kind IN ('windows', 'ubuntu')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ NOT NULL,
    used_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS install_report_tokens_expires_at_idx ON install_report_tokens (expires_at);

CREATE TABLE IF NOT EXISTS install_reports (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    machine_key TEXT NOT NULL DEFAULT '',
    mac TEXT NOT NULL CHECK (mac ~ '^[0-9a-f]{2}(:[0-9a-f]{2}){5}$'),
    installation_id BIGINT NOT NULL DEFAULT 0,
    os_kind TEXT NOT NULL CHECK (os_kind IN ('windows', 'ubuntu')),
    hostname TEXT NOT NULL DEFAULT '',
    serial TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    report_json JSONB NOT NULL DEFAULT '{}'::jsonb
);

ALTER TABLE install_reports ADD COLUMN IF NOT EXISTS serial TEXT NOT NULL DEFAULT '';
ALTER TABLE install_reports ADD COLUMN IF NOT EXISTS machine_key TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS install_reports_mac_created_at_idx ON install_reports (mac, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS install_reports_machine_key_created_at_idx ON install_reports (machine_key, created_at DESC, id DESC);

CREATE TABLE IF NOT EXISTS os_driver_pack_stats (
    pack_slug TEXT PRIMARY KEY CHECK (pack_slug <> ''),
    applied_count BIGINT NOT NULL DEFAULT 0,
    ok_count BIGINT NOT NULL DEFAULT 0,
    error_count BIGINT NOT NULL DEFAULT 0,
    last_applied_at TIMESTAMPTZ,
    recent_json JSONB NOT NULL DEFAULT '[]'::jsonb
);

CREATE TABLE IF NOT EXISTS answer_script_stats (
    kind TEXT NOT NULL CHECK (kind IN ('windows', 'ubuntu', 'linux')),
    ref_key TEXT NOT NULL CHECK (ref_key <> ''),
    applied_count BIGINT NOT NULL DEFAULT 0,
    last_applied_at TIMESTAMPTZ,
    PRIMARY KEY (kind, ref_key)
);

CREATE TABLE IF NOT EXISTS schema_migrations (
    id TEXT PRIMARY KEY,
    sha256 TEXT NOT NULL CHECK (sha256 ~ '^[0-9a-f]{64}$'),
    applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

