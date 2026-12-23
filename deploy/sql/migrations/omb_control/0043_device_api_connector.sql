-- 0043_device_api_connector.sql: Outgoing device API connector config, outbox queue, and 'api' system_events category.

ALTER TABLE system_events DROP CONSTRAINT IF EXISTS system_events_category_check;
ALTER TABLE system_events ADD CONSTRAINT system_events_category_check
    CHECK (category IN ('storage', 'service', 'network', 'task', 'auth', 'mail', 'api'));

CREATE TABLE IF NOT EXISTS device_api_config (
    id                     SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    enabled                BOOLEAN NOT NULL DEFAULT FALSE,
    config_json            JSONB NOT NULL DEFAULT '{}'::jsonb,
    secrets_enc            BYTEA,
    last_synced_report_id  BIGINT NOT NULL DEFAULT 0,
    last_scheduled_sync_at TIMESTAMPTZ,
    last_test_at           TIMESTAMPTZ,
    last_test_ok           BOOLEAN,
    last_test_detail       TEXT NOT NULL DEFAULT '',
    updated_at             TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS device_api_outbox (
    id            BIGSERIAL PRIMARY KEY,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    event_id      TEXT NOT NULL UNIQUE,
    event_type    TEXT NOT NULL,
    machine_id    BIGINT,
    machine_label TEXT NOT NULL DEFAULT '',
    report_id     BIGINT,
    payload_hash  TEXT NOT NULL DEFAULT '',
    payload_json  BYTEA NOT NULL,
    status        TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'delivered', 'failed')),
    attempts      INT NOT NULL DEFAULT 0,
    next_retry_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    delivered_at  TIMESTAMPTZ,
    http_status   INT NOT NULL DEFAULT 0,
    last_error    TEXT NOT NULL DEFAULT '',
    triggered_by  TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS device_api_outbox_pending_idx
    ON device_api_outbox (status, next_retry_at)
    WHERE status = 'pending';

CREATE INDEX IF NOT EXISTS device_api_outbox_created_idx
    ON device_api_outbox (created_at DESC);

CREATE INDEX IF NOT EXISTS device_api_outbox_machine_delivered_idx
    ON device_api_outbox (machine_id, delivered_at DESC)
    WHERE status = 'delivered';
