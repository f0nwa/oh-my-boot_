-- Support unified Linux ISO pipeline (linux_iso) and Debian (debian-installer + Preseed).

ALTER TABLE boot_profiles DROP CONSTRAINT IF EXISTS boot_profiles_kind_check;
ALTER TABLE boot_profiles ADD CONSTRAINT boot_profiles_kind_check
    CHECK (kind IN ('windows_iso','winpe_iso','custom_winpe_iso','custom_winpe_wim','ubuntu_builtin','ubuntu_iso','windows_wim','memtest_iso','linux_iso'));

ALTER TABLE image_inspections DROP CONSTRAINT IF EXISTS image_inspections_kind_check;
ALTER TABLE image_inspections ADD CONSTRAINT image_inspections_kind_check
    CHECK (kind IN ('windows','strelec','custom_winpe','ubuntu','memtest','linux','unsupported','error'));

ALTER TABLE script_revisions DROP CONSTRAINT IF EXISTS script_revisions_entity_kind_check;
ALTER TABLE script_revisions ADD CONSTRAINT script_revisions_entity_kind_check
    CHECK (entity_kind IN ('windows_answer', 'ubuntu_autoinstall', 'post_script', 'linux_answer'));

CREATE TABLE IF NOT EXISTS linux_sources (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    boot_profile_id BIGINT NOT NULL UNIQUE REFERENCES boot_profiles(id) ON DELETE RESTRICT,
    storage_id BIGINT NOT NULL CHECK (storage_id > 0),
    path TEXT NOT NULL CHECK (path <> ''),
    iso_sha256 TEXT NOT NULL CHECK (iso_sha256 ~ '^[0-9a-f]{64}$'),
    family TEXT NOT NULL CHECK (family IN ('debian_netboot', 'debian_repo')),
    distro TEXT NOT NULL DEFAULT '',
    version TEXT NOT NULL DEFAULT '',
    codename TEXT NOT NULL DEFAULT '',
    arch TEXT NOT NULL DEFAULT 'amd64',
    edition TEXT NOT NULL DEFAULT '',
    state TEXT NOT NULL CHECK (state IN ('unverified', 'verified', 'ready', 'error')),
    error TEXT NOT NULL DEFAULT '',
    meta JSONB NOT NULL DEFAULT '{}'::jsonb,
    UNIQUE (storage_id, path, iso_sha256)
);

CREATE TABLE IF NOT EXISTS linux_answers (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    format TEXT NOT NULL CHECK (format IN ('preseed')),
    title TEXT NOT NULL CHECK (btrim(title) <> ''),
    description TEXT NOT NULL DEFAULT '',
    content TEXT NOT NULL,
    sha256 TEXT NOT NULL CHECK (sha256 ~ '^[0-9a-f]{64}$'),
    wipes_disk BOOLEAN NOT NULL DEFAULT FALSE,
    created_by BIGINT REFERENCES users(id) ON DELETE SET NULL,
    updated_by BIGINT REFERENCES users(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS linux_installation_options (
    installation_id BIGINT PRIMARY KEY REFERENCES installations(id) ON DELETE CASCADE,
    answer_id BIGINT NULL REFERENCES linux_answers(id) ON DELETE RESTRICT,
    repo_mode TEXT NOT NULL DEFAULT 'mirror' CHECK (repo_mode IN ('iso', 'mirror', 'none')),
    repo_source_id BIGINT NULL REFERENCES linux_sources(id) ON DELETE RESTRICT,
    mirror_url TEXT NOT NULL DEFAULT '',
    kernel_cmdline TEXT NOT NULL DEFAULT '' CHECK (octet_length(kernel_cmdline) <= 512)
);

CREATE INDEX IF NOT EXISTS linux_installation_options_answer_idx
    ON linux_installation_options (answer_id)
    WHERE answer_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS linux_installation_options_repo_source_idx
    ON linux_installation_options (repo_source_id)
    WHERE repo_source_id IS NOT NULL;
