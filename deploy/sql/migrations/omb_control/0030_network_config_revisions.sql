CREATE TABLE IF NOT EXISTS network_config_revisions (
    version               BIGINT PRIMARY KEY CHECK (version > 0),
    applied_at            TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    actor_id              BIGINT REFERENCES users(id) ON DELETE SET NULL,
    actor_name            TEXT NOT NULL DEFAULT '',
    kind                  TEXT NOT NULL CHECK (kind IN ('applied', 'restored')),
    restored_from_version BIGINT,
    summary               TEXT NOT NULL DEFAULT '',
    config                JSONB NOT NULL
);

CREATE INDEX IF NOT EXISTS network_config_revisions_applied_idx
    ON network_config_revisions (version DESC);
