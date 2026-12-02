CREATE TABLE IF NOT EXISTS install_report_tokens (
    token_hash TEXT PRIMARY KEY CHECK (token_hash ~ '^[0-9a-f]{64}$'),
    mac TEXT NOT NULL CHECK (mac ~ '^[0-9a-f]{2}(:[0-9a-f]{2}){5}$'),
    installation_id BIGINT NOT NULL DEFAULT 0,
    os_kind TEXT NOT NULL CHECK (os_kind IN ('windows', 'ubuntu')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ NOT NULL,
    used_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS install_report_tokens_expires_at_idx
    ON install_report_tokens (expires_at);
