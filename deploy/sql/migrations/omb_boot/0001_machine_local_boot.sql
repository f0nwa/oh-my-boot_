CREATE TABLE IF NOT EXISTS machine_local_boot (
    mac TEXT PRIMARY KEY CHECK (mac ~ '^[0-9a-f]{2}(:[0-9a-f]{2}){5}$'),
    installation_id BIGINT NOT NULL DEFAULT 0,
    source TEXT NOT NULL CHECK (source IN ('choice', 'manual')),
    set_by TEXT NOT NULL DEFAULT '',
    set_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
