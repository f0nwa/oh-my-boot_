-- Support Memtest86+ bootable ISO images (extracted hybrid BIOS+UEFI binary + optional kernel cmdline).

ALTER TABLE boot_profiles DROP CONSTRAINT IF EXISTS boot_profiles_kind_check;
ALTER TABLE boot_profiles ADD CONSTRAINT boot_profiles_kind_check
    CHECK (kind IN ('windows_iso','winpe_iso','custom_winpe_iso','custom_winpe_wim','ubuntu_builtin','ubuntu_iso','windows_wim','memtest_iso'));

ALTER TABLE image_inspections DROP CONSTRAINT IF EXISTS image_inspections_kind_check;
ALTER TABLE image_inspections ADD CONSTRAINT image_inspections_kind_check
    CHECK (kind IN ('windows','strelec','custom_winpe','ubuntu','memtest','unsupported','error'));

CREATE TABLE IF NOT EXISTS memtest_sources (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    boot_profile_id BIGINT NOT NULL UNIQUE REFERENCES boot_profiles(id) ON DELETE RESTRICT,
    storage_id BIGINT NOT NULL CHECK (storage_id > 0),
    path TEXT NOT NULL CHECK (path <> ''),
    bin_sha256 TEXT NOT NULL CHECK (bin_sha256 ~ '^[0-9a-f]{64}$'),
    version TEXT NOT NULL DEFAULT '',
    binary_data BYTEA NOT NULL CHECK (octet_length(binary_data) BETWEEN 32768 AND 2097152),
    state TEXT NOT NULL CHECK (state IN ('ready','error')),
    error TEXT NOT NULL DEFAULT '',
    UNIQUE (storage_id, path, bin_sha256)
);

CREATE TABLE IF NOT EXISTS memtest_installation_options (
    installation_id BIGINT PRIMARY KEY REFERENCES installations(id) ON DELETE CASCADE,
    kernel_cmdline TEXT NOT NULL DEFAULT '' CHECK (octet_length(kernel_cmdline) <= 512)
);
