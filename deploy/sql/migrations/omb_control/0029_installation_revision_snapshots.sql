ALTER TABLE installation_revisions
    DROP CONSTRAINT IF EXISTS installation_revisions_kind_check;

ALTER TABLE installation_revisions
    ADD CONSTRAINT installation_revisions_kind_check
    CHECK (kind IN ('created', 'edited', 'restored'));

ALTER TABLE installation_revisions
    DROP CONSTRAINT IF EXISTS installation_revisions_check;

ALTER TABLE installation_revisions
    ADD CONSTRAINT installation_revisions_check
    CHECK (kind IN ('created', 'restored') OR jsonb_array_length(changes) > 0);

ALTER TABLE installation_revisions
    ADD COLUMN IF NOT EXISTS restored_from_version BIGINT;

ALTER TABLE installation_revisions
    ADD COLUMN IF NOT EXISTS snapshot JSONB;

-- Backfill snapshot for the latest revision of each existing installation
-- so the current state is immediately restorable after the next edit.
UPDATE installation_revisions r
   SET snapshot = jsonb_build_object(
       'boot_profile_id', i.boot_profile_id,
       'title', i.title,
       'folder', i.folder,
       'answer_id', COALESCE(w.answer_id, 0),
       'driver_config_id', COALESCE(w.driver_config_id, 0),
       'boot_image_id', COALESCE(w.boot_image_id, 0),
       'install_image_id', COALESCE(w.install_image_id, 0),
       'autoinstall_id', COALESCE(i.autoinstall_id, 0),
       'os_drivers_mode', COALESCE(w.os_drivers_mode, ''),
       'os_driver_pack_ids', COALESCE(to_jsonb(w.os_driver_pack_ids), '[]'::jsonb),
       'after_install_server', i.after_install_server,
       'after_install_client', i.after_install_client,
       'software_package_ids', COALESCE((
           SELECT jsonb_agg(isp.package_id ORDER BY isp.sort_order, isp.package_id)
             FROM installation_software_packages isp
            WHERE isp.installation_id = i.id
       ), '[]'::jsonb)
   )
  FROM installations i
  LEFT JOIN windows_installation_options w ON w.installation_id = i.id
 WHERE r.installation_id = i.id
   AND r.snapshot IS NULL
   AND r.version = (
       SELECT MAX(r2.version)
         FROM installation_revisions r2
        WHERE r2.installation_id = i.id
   );
