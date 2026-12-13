CREATE INDEX IF NOT EXISTS audit_events_action_occurred_idx
    ON audit_events (action, occurred_at DESC, id DESC);
