CREATE TABLE IF NOT EXISTS software_packages (
    id BIGSERIAL PRIMARY KEY,
    slug TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    target_os TEXT NOT NULL DEFAULT 'windows',
    action_mode TEXT NOT NULL DEFAULT 'install',
    exec_context TEXT NOT NULL DEFAULT 'system',
    first_user_only BOOLEAN NOT NULL DEFAULT FALSE,
    dest_dir_windows TEXT NOT NULL DEFAULT '',
    dest_dir_ubuntu TEXT NOT NULL DEFAULT '',
    install_command TEXT NOT NULL DEFAULT '',
    success_codes TEXT NOT NULL DEFAULT '0,3010',
    timeout_seconds INT NOT NULL DEFAULT 600,
    file_count INT NOT NULL DEFAULT 0,
    total_bytes BIGINT NOT NULL DEFAULT 0,
    files_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_by TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_by TEXT NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ
);

CREATE TABLE IF NOT EXISTS installation_software_packages (
    installation_id BIGINT NOT NULL REFERENCES installations(id) ON DELETE CASCADE,
    package_id BIGINT NOT NULL REFERENCES software_packages(id) ON DELETE RESTRICT,
    sort_order INT NOT NULL DEFAULT 0,
    PRIMARY KEY (installation_id, package_id)
);

CREATE INDEX IF NOT EXISTS idx_installation_software_packages_inst
    ON installation_software_packages (installation_id, sort_order);

ALTER TABLE machine_attention_policy
    ADD COLUMN IF NOT EXISTS check_software_errors BOOLEAN NOT NULL DEFAULT TRUE;

ALTER TABLE machines
    ADD COLUMN IF NOT EXISTS last_report_software_failed_count INT NOT NULL DEFAULT 0;

ALTER TABLE machines
    ADD COLUMN IF NOT EXISTS last_report_software_failed_preview TEXT NOT NULL DEFAULT '';
