-- 0042_mail_notifications.sql: EWS / SMTP mail connector, triggers, cursors, and delivery log.

ALTER TABLE system_events DROP CONSTRAINT IF EXISTS system_events_category_check;
ALTER TABLE system_events ADD CONSTRAINT system_events_category_check
    CHECK (category IN ('storage', 'service', 'network', 'task', 'auth', 'mail'));

CREATE TABLE IF NOT EXISTS mail_connector_config (
    id                      SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    enabled                 BOOLEAN NOT NULL DEFAULT FALSE,
    mode                    TEXT NOT NULL DEFAULT 'ews' CHECK (mode IN ('ews', 'smtp', 'ews_smtp')),
    config_json             JSONB NOT NULL DEFAULT '{}'::jsonb,
    secrets_enc             BYTEA,
    last_notified_report_id BIGINT NOT NULL DEFAULT 0,
    last_notified_event_id  BIGINT NOT NULL DEFAULT 0,
    last_digest_sent_at     TIMESTAMPTZ,
    last_test_at            TIMESTAMPTZ,
    last_test_ok            BOOLEAN,
    last_test_detail        TEXT NOT NULL DEFAULT '',
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS mail_deliveries (
    id              BIGSERIAL PRIMARY KEY,
    sent_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    kind            TEXT NOT NULL,
    transport       TEXT NOT NULL DEFAULT '',
    fallback_used   BOOLEAN NOT NULL DEFAULT FALSE,
    recipients      TEXT NOT NULL DEFAULT '',
    subject         TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL,
    error_detail    TEXT NOT NULL DEFAULT '',
    machine_id      BIGINT,
    report_id       BIGINT,
    triggered_by    TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS mail_deliveries_sent_at_idx ON mail_deliveries (sent_at DESC);
