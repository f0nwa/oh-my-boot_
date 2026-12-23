-- Persistent per-machine hardware change history independent of 20-report rotation and standard boot/report cleanup.

CREATE TABLE IF NOT EXISTS machine_hardware_changes (
    id                 BIGSERIAL PRIMARY KEY,
    machine_id         BIGINT NOT NULL REFERENCES machines(id) ON DELETE CASCADE,
    report_id          BIGINT NOT NULL DEFAULT 0,
    observed_at        TIMESTAMPTZ NOT NULL,
    os_kind            TEXT NOT NULL DEFAULT '',
    diff_json          JSONB NOT NULL,
    prev_hardware_json JSONB,
    new_hardware_json  JSONB,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS machine_hardware_changes_machine_report_uidx
    ON machine_hardware_changes (machine_id, report_id)
    WHERE report_id > 0;

CREATE INDEX IF NOT EXISTS machine_hardware_changes_machine_observed_idx
    ON machine_hardware_changes (machine_id, observed_at DESC, id DESC);

INSERT INTO machine_hardware_changes (
    machine_id,
    report_id,
    observed_at,
    os_kind,
    diff_json,
    prev_hardware_json,
    new_hardware_json
)
SELECT
    id,
    last_report_id,
    COALESCE(hardware_at, last_report_at, now()),
    COALESCE(hardware_os, last_report_os, ''),
    hardware_diff_json,
    hardware_prev_json,
    hardware_json
FROM machines
WHERE hardware_prev_json IS NOT NULL
  AND hardware_json IS NOT NULL
  AND hardware_diff_json IS NOT NULL
  AND jsonb_typeof(hardware_diff_json) = 'array'
  AND jsonb_array_length(hardware_diff_json) > 0
  AND last_report_id > 0
ON CONFLICT DO NOTHING;
