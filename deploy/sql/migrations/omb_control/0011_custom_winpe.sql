-- Custom WinPE (as-is) boot support: standalone boot.wim and WinPE ISO without install.wim.

ALTER TABLE windows_profiles DROP CONSTRAINT IF EXISTS windows_profiles_boot_mode_check;
ALTER TABLE windows_profiles ADD CONSTRAINT windows_profiles_boot_mode_check
    CHECK (boot_mode IN ('', 'strelec', 'custom_winpe'));

ALTER TABLE image_inspections DROP CONSTRAINT IF EXISTS image_inspections_kind_check;
ALTER TABLE image_inspections ADD CONSTRAINT image_inspections_kind_check
    CHECK (kind IN ('windows', 'strelec', 'custom_winpe', 'ubuntu', 'unsupported', 'error'));

ALTER TABLE boot_profiles DROP CONSTRAINT IF EXISTS boot_profiles_kind_check;
ALTER TABLE boot_profiles ADD CONSTRAINT boot_profiles_kind_check
    CHECK (kind IN ('windows_iso', 'winpe_iso', 'custom_winpe_iso', 'custom_winpe_wim', 'ubuntu_builtin', 'ubuntu_iso', 'windows_wim'));

CREATE TABLE IF NOT EXISTS windows_custom_winpe_boot_profiles (
    boot_profile_id BIGINT PRIMARY KEY REFERENCES boot_profiles(id) ON DELETE CASCADE,
    boot_image_id BIGINT NOT NULL UNIQUE REFERENCES windows_boot_images(id) ON DELETE RESTRICT
);

DO $$
DECLARE
    rec RECORD;
    bp_id BIGINT;
BEGIN
    FOR rec IN
        SELECT b.id, b.title
        FROM windows_boot_images b
        LEFT JOIN windows_custom_winpe_boot_profiles w ON w.boot_image_id = b.id
        WHERE b.source_kind = 'file' AND w.boot_profile_id IS NULL
    LOOP
        INSERT INTO boot_profiles (kind, title)
        VALUES ('custom_winpe_wim', COALESCE(NULLIF(btrim(rec.title), ''), 'WinPE #' || rec.id::text))
        RETURNING id INTO bp_id;
        INSERT INTO windows_custom_winpe_boot_profiles (boot_profile_id, boot_image_id)
        VALUES (bp_id, rec.id);
    END LOOP;
END $$;
