ALTER TABLE answer_installation_checks
    ADD COLUMN IF NOT EXISTS updated_at TIMESTAMPTZ;
