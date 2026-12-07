CREATE TABLE IF NOT EXISTS install_reports (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    mac TEXT NOT NULL CHECK (mac ~ '^[0-9a-f]{2}(:[0-9a-f]{2}){5}$'),
    installation_id BIGINT NOT NULL DEFAULT 0,
    os_kind TEXT NOT NULL CHECK (os_kind IN ('windows', 'ubuntu')),
    hostname TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    report_json JSONB NOT NULL DEFAULT '{}'::jsonb
);

CREATE INDEX IF NOT EXISTS install_reports_mac_created_at_idx
    ON install_reports (mac, created_at DESC, id DESC);
