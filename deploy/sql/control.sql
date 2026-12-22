CREATE TABLE IF NOT EXISTS users (
 id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 username TEXT NOT NULL,
 password_hash TEXT NOT NULL,
 role TEXT NOT NULL CHECK (role IN ('admin','operator','observer')),
 enabled BOOLEAN NOT NULL DEFAULT TRUE,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS users_username_lower_idx ON users (lower(username));

CREATE TABLE IF NOT EXISTS sessions (
 token_hash TEXT PRIMARY KEY,
 user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS sessions_expires_at_idx ON sessions (expires_at);

CREATE TABLE IF NOT EXISTS audit_events (
 id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 occurred_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 actor_id BIGINT REFERENCES users(id) ON DELETE SET NULL,
 action TEXT NOT NULL,
 result TEXT NOT NULL,
 detail TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS audit_events_occurred_at_idx ON audit_events (occurred_at DESC);
CREATE INDEX IF NOT EXISTS audit_events_action_occurred_idx ON audit_events (action, occurred_at DESC, id DESC);

CREATE TABLE IF NOT EXISTS menu_versions (
 id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 author_id BIGINT REFERENCES users(id) ON DELETE SET NULL,
 title TEXT NOT NULL,
 diagnostic_label TEXT NOT NULL,
 diagnostic_message TEXT NOT NULL,
 script TEXT NOT NULL,
 sha256 TEXT NOT NULL,
 active BOOLEAN NOT NULL DEFAULT FALSE,
 diagnostics_on BOOLEAN NOT NULL DEFAULT true,
 local_timeout INT NOT NULL DEFAULT 10 CHECK (local_timeout BETWEEN 1 AND 3600),
 local_timer BOOLEAN NOT NULL DEFAULT true,
 default_installation_id BIGINT NOT NULL DEFAULT 0,
 legacy_ubuntu_source_id BIGINT,
 look TEXT NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX IF NOT EXISTS menu_versions_one_active_idx ON menu_versions (active) WHERE active;

CREATE TABLE IF NOT EXISTS windows_profiles (
 boot_mode TEXT NOT NULL DEFAULT '' CHECK (boot_mode IN ('','strelec','custom_winpe')),
 id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 storage_id BIGINT NOT NULL CHECK (storage_id > 0),
 path TEXT NOT NULL,
 storage_root TEXT NOT NULL,
 size_bytes BIGINT NOT NULL CHECK (size_bytes > 0),
 modified_at TIMESTAMPTZ NOT NULL,
 title TEXT NOT NULL,
 folder TEXT NOT NULL DEFAULT '',
 install_file TEXT NOT NULL DEFAULT '' CHECK (install_file IN ('','install.wim','install.esd')),
 state TEXT NOT NULL DEFAULT 'pending' CHECK (state IN ('pending','preparing','ready','error','unavailable')),
 last_error TEXT NOT NULL DEFAULT '',
 wim_info JSONB NOT NULL DEFAULT '{}'::jsonb,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 UNIQUE (storage_id,path)
);

CREATE TABLE IF NOT EXISTS windows_answer_variants (
 id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 title TEXT NOT NULL,
 description TEXT NOT NULL DEFAULT '',
 folder TEXT NOT NULL DEFAULT '',
 sha256 TEXT NOT NULL CHECK (sha256 ~ '^[0-9a-f]{64}$'),
 size_bytes BIGINT NOT NULL CHECK (size_bytes > 0 AND size_bytes <= 1048576),
 state TEXT NOT NULL DEFAULT 'pending' CHECK (state IN ('pending','ready','error')),
 last_error TEXT NOT NULL DEFAULT '',
 created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

ALTER TABLE users ADD COLUMN IF NOT EXISTS language TEXT NOT NULL DEFAULT 'ru' CHECK (language IN ('ru','en'));
ALTER TABLE users ADD COLUMN IF NOT EXISTS theme TEXT NOT NULL DEFAULT 'system' CHECK (theme IN ('system','light','dark'));
ALTER TABLE users ADD COLUMN IF NOT EXISTS password_changed_at TIMESTAMPTZ NOT NULL DEFAULT now();
ALTER TABLE users ADD COLUMN IF NOT EXISTS must_change_password BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE users ADD COLUMN IF NOT EXISTS password_policy_mode TEXT NOT NULL DEFAULT 'policy' CHECK (password_policy_mode IN ('policy', 'never', 'custom'));
ALTER TABLE users ADD COLUMN IF NOT EXISTS password_max_age_days INT CHECK (password_max_age_days IS NULL OR password_max_age_days BETWEEN 1 AND 3650);
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_password_policy_custom_check;
ALTER TABLE users ADD CONSTRAINT users_password_policy_custom_check CHECK (
 (password_policy_mode = 'custom' AND password_max_age_days BETWEEN 1 AND 3650)
 OR (password_policy_mode <> 'custom' AND password_max_age_days IS NULL)
);

CREATE TABLE IF NOT EXISTS password_policy (
 id SMALLINT PRIMARY KEY CHECK (id = 1),
 max_age_days INT NOT NULL DEFAULT 0 CHECK (max_age_days BETWEEN 0 AND 3650),
 warn_days INT NOT NULL DEFAULT 7 CHECK (warn_days BETWEEN 0 AND 90),
 updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
INSERT INTO password_policy (id, max_age_days, warn_days) VALUES (1, 0, 7) ON CONFLICT (id) DO NOTHING;

ALTER TABLE windows_profiles ADD COLUMN IF NOT EXISTS wim_info JSONB NOT NULL DEFAULT '{}'::jsonb;
ALTER TABLE windows_answer_variants ADD COLUMN IF NOT EXISTS wipes_disk BOOLEAN;
ALTER TABLE windows_answer_variants ADD COLUMN IF NOT EXISTS description TEXT NOT NULL DEFAULT '';
ALTER TABLE windows_answer_variants ADD COLUMN IF NOT EXISTS disk_summary JSONB NOT NULL DEFAULT '{}'::jsonb;
ALTER TABLE windows_answer_variants ADD COLUMN IF NOT EXISTS target_summary JSONB NOT NULL DEFAULT '{}'::jsonb;
DROP INDEX IF EXISTS windows_answer_variants_profile_idx;
ALTER TABLE windows_answer_variants DROP COLUMN IF EXISTS profile_id;
CREATE TABLE IF NOT EXISTS menu_draft (id SMALLINT PRIMARY KEY CHECK (id = 1), title TEXT NOT NULL, label TEXT NOT NULL, message TEXT NOT NULL, local_timeout INT NOT NULL DEFAULT 10 CHECK (local_timeout BETWEEN 1 AND 3600), local_timer BOOLEAN NOT NULL DEFAULT true, diagnostics_on BOOLEAN NOT NULL DEFAULT true, default_installation_id BIGINT NOT NULL DEFAULT 0, updated_at TIMESTAMPTZ NOT NULL DEFAULT now());

CREATE TABLE IF NOT EXISTS machines (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    machine_key TEXT NOT NULL UNIQUE CHECK (machine_key <> ''),
    mac TEXT NOT NULL DEFAULT '' CHECK (mac = '' OR mac ~ '^[0-9a-f]{2}(:[0-9a-f]{2}){5}$'),
    first_seen TIMESTAMPTZ NOT NULL,
    last_seen TIMESTAMPTZ NOT NULL,
    last_ip TEXT NOT NULL DEFAULT '',
    firmware TEXT NOT NULL DEFAULT '',
    manufacturer TEXT NOT NULL DEFAULT '',
    product TEXT NOT NULL DEFAULT '',
    serial TEXT NOT NULL DEFAULT '',
    uuid TEXT NOT NULL DEFAULT '',
    detected_at TIMESTAMPTZ,
    name TEXT NOT NULL DEFAULT '',
    manufacturer_override TEXT NOT NULL DEFAULT '',
    product_override TEXT NOT NULL DEFAULT '',
    note TEXT NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS machines_last_seen_idx ON machines (last_seen DESC);
CREATE INDEX IF NOT EXISTS machines_mac_idx ON machines (mac);

CREATE TABLE IF NOT EXISTS machine_macs (
    machine_id BIGINT NOT NULL REFERENCES machines(id) ON DELETE CASCADE,
    mac TEXT NOT NULL CHECK (mac ~ '^[0-9a-f]{2}(:[0-9a-f]{2}){5}$'),
    first_seen TIMESTAMPTZ NOT NULL,
    last_seen TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (machine_id, mac)
);
CREATE INDEX IF NOT EXISTS machine_macs_mac_idx ON machine_macs (mac);

CREATE TABLE IF NOT EXISTS mac_overrides (
    mac TEXT PRIMARY KEY CHECK (mac ~ '^[0-9a-f]{2}(:[0-9a-f]{2}){5}$'),
    network_driver TEXT NOT NULL DEFAULT '' CHECK (network_driver IN ('', 'ipxe', 'snp')),
    dhcp_ignored BOOLEAN NOT NULL DEFAULT FALSE,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE machines ADD COLUMN IF NOT EXISTS manual BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE machines ADD COLUMN IF NOT EXISTS version TEXT NOT NULL DEFAULT '';
ALTER TABLE machines ADD COLUMN IF NOT EXISTS os_hostname TEXT NOT NULL DEFAULT '';
ALTER TABLE machines ADD COLUMN IF NOT EXISTS os_hostname_os TEXT NOT NULL DEFAULT '';
ALTER TABLE machines ADD COLUMN IF NOT EXISTS os_hostname_at TIMESTAMPTZ;
ALTER TABLE machines ADD COLUMN IF NOT EXISTS hardware_json JSONB;
ALTER TABLE machines ADD COLUMN IF NOT EXISTS hardware_os TEXT NOT NULL DEFAULT '';
ALTER TABLE machines ADD COLUMN IF NOT EXISTS hardware_at TIMESTAMPTZ;
ALTER TABLE machines ADD COLUMN IF NOT EXISTS hardware_prev_json JSONB;
ALTER TABLE machines ADD COLUMN IF NOT EXISTS hardware_prev_at TIMESTAMPTZ;
ALTER TABLE machines ADD COLUMN IF NOT EXISTS hardware_diff_json JSONB;
ALTER TABLE machines ADD COLUMN IF NOT EXISTS last_report_id BIGINT NOT NULL DEFAULT 0;
ALTER TABLE machines ADD COLUMN IF NOT EXISTS last_report_os TEXT NOT NULL DEFAULT '';
ALTER TABLE machines ADD COLUMN IF NOT EXISTS last_report_at TIMESTAMPTZ;
ALTER TABLE machines ADD COLUMN IF NOT EXISTS last_report_problem_count INT NOT NULL DEFAULT 0;
ALTER TABLE machines ADD COLUMN IF NOT EXISTS last_report_problem_preview TEXT NOT NULL DEFAULT '';
ALTER TABLE machines ADD COLUMN IF NOT EXISTS last_report_setup_err_count INT NOT NULL DEFAULT 0;
ALTER TABLE machines ADD COLUMN IF NOT EXISTS last_report_setup_err_preview TEXT NOT NULL DEFAULT '';
ALTER TABLE machines ADD COLUMN IF NOT EXISTS attention_ack_report_id BIGINT NOT NULL DEFAULT 0;
ALTER TABLE machines ADD COLUMN IF NOT EXISTS attention_ack_at TIMESTAMPTZ;
ALTER TABLE machines ADD COLUMN IF NOT EXISTS attention_ack_by TEXT NOT NULL DEFAULT '';
ALTER TABLE machines ADD COLUMN IF NOT EXISTS bios_version TEXT NOT NULL DEFAULT '';
ALTER TABLE machines ADD COLUMN IF NOT EXISTS last_report_software_failed_count INT NOT NULL DEFAULT 0;
ALTER TABLE machines ADD COLUMN IF NOT EXISTS last_report_software_failed_preview TEXT NOT NULL DEFAULT '';
ALTER TABLE machines ADD COLUMN IF NOT EXISTS history_cleared_at TIMESTAMPTZ;

CREATE TABLE IF NOT EXISTS machine_attention_policy (
    id SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    check_hardware BOOLEAN NOT NULL DEFAULT TRUE,
    check_problems BOOLEAN NOT NULL DEFAULT TRUE,
    check_setup_err BOOLEAN NOT NULL DEFAULT TRUE,
    check_disk_health BOOLEAN NOT NULL DEFAULT TRUE,
    check_battery BOOLEAN NOT NULL DEFAULT TRUE,
    check_secure_boot BOOLEAN NOT NULL DEFAULT TRUE,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
INSERT INTO machine_attention_policy (id) VALUES (1) ON CONFLICT (id) DO NOTHING;
ALTER TABLE machine_attention_policy ADD COLUMN IF NOT EXISTS check_disk_health BOOLEAN NOT NULL DEFAULT TRUE;
ALTER TABLE machine_attention_policy ADD COLUMN IF NOT EXISTS check_battery BOOLEAN NOT NULL DEFAULT TRUE;
ALTER TABLE machine_attention_policy ADD COLUMN IF NOT EXISTS check_secure_boot BOOLEAN NOT NULL DEFAULT TRUE;
ALTER TABLE machine_attention_policy ADD COLUMN IF NOT EXISTS check_software_errors BOOLEAN NOT NULL DEFAULT TRUE;
ALTER TABLE machine_attention_policy ADD COLUMN IF NOT EXISTS battery_wear_threshold_pct INT NOT NULL DEFAULT 80 CHECK (battery_wear_threshold_pct >= 10 AND battery_wear_threshold_pct <= 95);
CREATE TABLE IF NOT EXISTS mac_prefix_rules (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    title TEXT NOT NULL CHECK (title <> ''),
    manufacturer TEXT NOT NULL DEFAULT '',
    note TEXT NOT NULL DEFAULT '',
    network_driver TEXT NOT NULL DEFAULT '' CHECK (network_driver IN ('', 'ipxe', 'snp')),
    shared_adapter BOOLEAN NOT NULL DEFAULT FALSE,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS mac_prefix_rule_prefixes (
    prefix TEXT PRIMARY KEY CHECK (prefix ~ '^[0-9a-f]{2}(:[0-9a-f]{2}){2,5}$'),
    rule_id BIGINT NOT NULL REFERENCES mac_prefix_rules(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS mac_prefix_rule_prefixes_rule_idx ON mac_prefix_rule_prefixes (rule_id);

CREATE TABLE IF NOT EXISTS winpe_driver_packages (
 sha256 TEXT PRIMARY KEY CHECK (sha256 ~ '^[0-9a-f]{64}$'),
 title TEXT NOT NULL DEFAULT '',
 description TEXT NOT NULL DEFAULT '',
 inventory JSONB NOT NULL,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS winpe_driver_configs (
 id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 profile_id BIGINT NOT NULL REFERENCES windows_profiles(id) ON DELETE RESTRICT,
 answer_id BIGINT REFERENCES windows_answer_variants(id) ON DELETE RESTRICT,
 title TEXT NOT NULL,
 folder TEXT NOT NULL DEFAULT '',
 selected_infs JSONB NOT NULL CHECK (jsonb_typeof(selected_infs) = 'array' AND jsonb_array_length(selected_infs) BETWEEN 1 AND 128),
 state TEXT NOT NULL DEFAULT 'pending' CHECK (state IN ('pending','preparing','ready','error')),
 wim_key TEXT NOT NULL DEFAULT '',
 wim_sha256 TEXT NOT NULL DEFAULT '',
 script_sha256 TEXT NOT NULL DEFAULT '',
 last_error TEXT NOT NULL DEFAULT '',
 author TEXT NOT NULL DEFAULT '',
 author_inferred BOOLEAN NOT NULL DEFAULT FALSE,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE winpe_driver_configs ADD COLUMN IF NOT EXISTS author TEXT NOT NULL DEFAULT '';
ALTER TABLE winpe_driver_configs ADD COLUMN IF NOT EXISTS author_inferred BOOLEAN NOT NULL DEFAULT FALSE;
CREATE INDEX IF NOT EXISTS winpe_driver_configs_profile_idx ON winpe_driver_configs (profile_id);

CREATE TABLE IF NOT EXISTS boot_profiles (
 id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 kind TEXT NOT NULL CHECK (kind IN ('windows_iso','winpe_iso','custom_winpe_iso','custom_winpe_wim','ubuntu_builtin','ubuntu_iso','windows_wim','memtest_iso','linux_iso')),
 title TEXT NOT NULL CHECK (btrim(title) <> '')
);
CREATE UNIQUE INDEX IF NOT EXISTS boot_profiles_one_ubuntu_idx ON boot_profiles (kind) WHERE kind='ubuntu_builtin';

CREATE TABLE IF NOT EXISTS ubuntu_sources (
 id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 boot_profile_id BIGINT NOT NULL UNIQUE REFERENCES boot_profiles(id) ON DELETE RESTRICT,
 storage_id BIGINT NOT NULL CHECK (storage_id > 0),
 path TEXT NOT NULL CHECK (path <> ''),
 sha256 TEXT NOT NULL CHECK (sha256 ~ '^[0-9a-f]{64}$'),
 state TEXT NOT NULL CHECK (state IN ('unverified','checking','verified','preparing','ready','error')),
 error TEXT NOT NULL DEFAULT '',
 UNIQUE (storage_id,path,sha256)
);
CREATE OR REPLACE FUNCTION reject_ubuntu_source_identity_update() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF (OLD.boot_profile_id, OLD.path, OLD.sha256) IS DISTINCT FROM (NEW.boot_profile_id, NEW.path, NEW.sha256) OR NEW.storage_id <= 0 THEN
  RAISE EXCEPTION 'Ubuntu source identity is immutable';
 END IF;
 RETURN NEW;
END;
$$;
DROP TRIGGER IF EXISTS ubuntu_source_identity_immutable ON ubuntu_sources;
CREATE TRIGGER ubuntu_source_identity_immutable BEFORE UPDATE ON ubuntu_sources FOR EACH ROW EXECUTE FUNCTION reject_ubuntu_source_identity_update();

CREATE TABLE IF NOT EXISTS windows_boot_profiles (
 boot_profile_id BIGINT PRIMARY KEY REFERENCES boot_profiles(id) ON DELETE CASCADE,
 windows_profile_id BIGINT NOT NULL UNIQUE REFERENCES windows_profiles(id) ON DELETE RESTRICT
);

CREATE TABLE IF NOT EXISTS ubuntu_autoinstall_files (
 id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 title TEXT NOT NULL CHECK (btrim(title) <> ''),
 description TEXT NOT NULL DEFAULT '',
 source_kind TEXT NOT NULL DEFAULT 'editor' CONSTRAINT ubuntu_autoinstall_files_source_kind_check CHECK (source_kind IN ('editor','uploaded')),
 "values" JSONB NOT NULL CHECK (jsonb_typeof("values") = 'object' AND NOT ("values" ? 'Password')),
 user_data BYTEA NOT NULL CONSTRAINT ubuntu_autoinstall_files_user_data_check CHECK (octet_length(user_data) > 0 AND octet_length(user_data) <= 65536),
 sha256 CHAR(64) NOT NULL UNIQUE CHECK (sha256 ~ '^[0-9a-f]{64}$'),
 state TEXT NOT NULL CHECK (state = 'validated'),
 disk_mode TEXT NOT NULL CONSTRAINT ubuntu_autoinstall_files_disk_mode_check CHECK (disk_mode IN ('interactive','default','serial','custom','unknown')),
 disk_serial TEXT NOT NULL DEFAULT '',
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 CONSTRAINT ubuntu_autoinstall_files_disk_serial_check CHECK ((disk_mode IN ('interactive','default','custom','unknown') AND disk_serial = '') OR (disk_mode = 'serial' AND octet_length(disk_serial) BETWEEN 1 AND 128)),
 CONSTRAINT ubuntu_autoinstall_files_values_match_check CHECK (
  (source_kind = 'editor' AND "values"->>'DiskMode' = disk_mode AND "values"->>'DiskSerial' = disk_serial)
  OR (source_kind = 'uploaded' AND "values" = '{}'::jsonb)
 )
);
ALTER TABLE ubuntu_autoinstall_files ADD COLUMN IF NOT EXISTS description TEXT NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS installations (
 id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 boot_profile_id BIGINT NOT NULL REFERENCES boot_profiles(id) ON DELETE RESTRICT,
 title TEXT NOT NULL CHECK (btrim(title) <> ''),
 folder TEXT NOT NULL DEFAULT '',
 autoinstall_id BIGINT REFERENCES ubuntu_autoinstall_files(id) ON DELETE RESTRICT,
 after_install_server TEXT NOT NULL DEFAULT 'inherit' CHECK (after_install_server IN ('inherit', 'on', 'off')),
 after_install_client TEXT NOT NULL DEFAULT 'inherit' CHECK (after_install_client IN ('inherit', 'on', 'off'))
);
ALTER TABLE installations ADD COLUMN IF NOT EXISTS after_install_server TEXT NOT NULL DEFAULT 'inherit' CHECK (after_install_server IN ('inherit', 'on', 'off'));
ALTER TABLE installations ADD COLUMN IF NOT EXISTS after_install_client TEXT NOT NULL DEFAULT 'inherit' CHECK (after_install_client IN ('inherit', 'on', 'off'));
CREATE INDEX IF NOT EXISTS installations_boot_profile_idx ON installations (boot_profile_id);

CREATE TABLE IF NOT EXISTS windows_installation_options (
 installation_id BIGINT PRIMARY KEY REFERENCES installations(id) ON DELETE CASCADE,
 answer_id BIGINT REFERENCES windows_answer_variants(id) ON DELETE RESTRICT,
 driver_config_id BIGINT REFERENCES winpe_driver_configs(id) ON DELETE RESTRICT,
 CHECK (answer_id IS NULL OR driver_config_id IS NULL)
);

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

CREATE TABLE IF NOT EXISTS linux_sources (
 id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 boot_profile_id BIGINT NOT NULL UNIQUE REFERENCES boot_profiles(id) ON DELETE RESTRICT,
 storage_id BIGINT NOT NULL CHECK (storage_id > 0),
 path TEXT NOT NULL CHECK (path <> ''),
 iso_sha256 TEXT NOT NULL CHECK (iso_sha256 ~ '^[0-9a-f]{64}$'),
 family TEXT NOT NULL CHECK (family IN ('debian_netboot', 'debian_repo', 'live_sysrescue', 'live_clonezilla', 'live_gparted', 'live_debian', 'rhel_anaconda', 'astra_installer', 'alt_propagator')),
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
 format TEXT NOT NULL CHECK (format IN ('preseed', 'kickstart', 'alterator')),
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
CREATE INDEX IF NOT EXISTS linux_installation_options_answer_idx ON linux_installation_options (answer_id) WHERE answer_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS linux_installation_options_repo_source_idx ON linux_installation_options (repo_source_id) WHERE repo_source_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS menu_draft_items (
 position INT PRIMARY KEY CHECK (position >= 0),
 installation_id BIGINT NOT NULL UNIQUE REFERENCES installations(id) ON DELETE RESTRICT,
 folder TEXT NOT NULL DEFAULT '',
 title TEXT NOT NULL DEFAULT '',
 components JSONB
);

CREATE TABLE IF NOT EXISTS menu_version_items (
 version_id BIGINT NOT NULL REFERENCES menu_versions(id) ON DELETE CASCADE,
 -- History retains the entry identity after explicit deletion. New versions
 -- validate live entries transactionally in SaveActiveMenu.
 installation_id BIGINT NOT NULL,
 position INT NOT NULL CHECK (position >= 0),
 title TEXT NOT NULL DEFAULT '',
 folder TEXT NOT NULL DEFAULT '',
 components JSONB,
 PRIMARY KEY (version_id,position),
 UNIQUE (version_id,installation_id)
);

CREATE INDEX IF NOT EXISTS installations_autoinstall_idx ON installations (autoinstall_id) WHERE autoinstall_id IS NOT NULL;

CREATE OR REPLACE FUNCTION reject_ubuntu_autoinstall_update() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.id IS DISTINCT FROM OLD.id
    OR NEW.source_kind IS DISTINCT FROM OLD.source_kind
    OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
  RAISE EXCEPTION 'Ubuntu Autoinstall identity is immutable';
 END IF;
 IF OLD.source_kind = 'uploaded' AND (
    NEW."values" IS DISTINCT FROM OLD."values"
    OR NEW.user_data IS DISTINCT FROM OLD.user_data
    OR NEW.sha256 IS DISTINCT FROM OLD.sha256
    OR NEW.state IS DISTINCT FROM OLD.state
    OR NEW.disk_mode IS DISTINCT FROM OLD.disk_mode
    OR NEW.disk_serial IS DISTINCT FROM OLD.disk_serial
 ) THEN
  RAISE EXCEPTION 'Uploaded Ubuntu Autoinstall files are immutable';
 END IF;
 RETURN NEW;
END;
$$;
DROP TRIGGER IF EXISTS ubuntu_autoinstall_immutable ON ubuntu_autoinstall_files;
CREATE TRIGGER ubuntu_autoinstall_immutable BEFORE UPDATE ON ubuntu_autoinstall_files FOR EACH ROW EXECUTE FUNCTION reject_ubuntu_autoinstall_update();

-- Boot-entry bindings are editable; menu items retain their own component snapshot.
DROP TRIGGER IF EXISTS installation_autoinstall_immutable ON installations;
DROP FUNCTION IF EXISTS reject_autoinstall_binding_update();

CREATE TABLE IF NOT EXISTS image_names (
 storage_id BIGINT NOT NULL CHECK (storage_id > 0),
 path TEXT NOT NULL,
 name TEXT NOT NULL CHECK (char_length(name) BETWEEN 1 AND 120),
 PRIMARY KEY (storage_id, path)
);

CREATE TABLE IF NOT EXISTS image_inspections (
 storage_id BIGINT NOT NULL CHECK (storage_id > 0),
 path TEXT NOT NULL,
 storage_root TEXT NOT NULL,
 size_bytes BIGINT NOT NULL CHECK (size_bytes > 0),
 modified_at TIMESTAMPTZ NOT NULL,
 kind TEXT NOT NULL CHECK (kind IN ('windows','strelec','custom_winpe','ubuntu','memtest','linux','unsupported','error')),
 version TEXT NOT NULL DEFAULT '',
 arch TEXT NOT NULL DEFAULT '',
 summary TEXT NOT NULL DEFAULT '',
 wim_info JSONB NOT NULL DEFAULT '{}'::jsonb,
 PRIMARY KEY (storage_id,path)
);
CREATE TABLE IF NOT EXISTS answer_installation_checks (
 id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 windows_answer_id BIGINT REFERENCES windows_answer_variants(id) ON DELETE CASCADE,
 ubuntu_autoinstall_id BIGINT REFERENCES ubuntu_autoinstall_files(id) ON DELETE CASCADE,
 windows_profile_id BIGINT REFERENCES windows_profiles(id) ON DELETE SET NULL,
 profile_title TEXT NOT NULL DEFAULT '',
 sha256 TEXT NOT NULL CHECK (sha256 ~ '^[0-9a-f]{64}$'),
 result TEXT NOT NULL CHECK (result IN ('success','failure')),
 machine TEXT NOT NULL DEFAULT '' CHECK (char_length(machine) <= 200),
 comment TEXT NOT NULL DEFAULT '' CHECK (char_length(comment) <= 2000),
 user_id BIGINT REFERENCES users(id) ON DELETE SET NULL,
 author TEXT NOT NULL,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 updated_at TIMESTAMPTZ,
 CHECK (num_nonnulls(windows_answer_id,ubuntu_autoinstall_id) = 1)
);
ALTER TABLE answer_installation_checks ADD COLUMN IF NOT EXISTS windows_profile_id BIGINT REFERENCES windows_profiles(id) ON DELETE SET NULL;
ALTER TABLE answer_installation_checks ADD COLUMN IF NOT EXISTS profile_title TEXT NOT NULL DEFAULT '';
ALTER TABLE answer_installation_checks ADD COLUMN IF NOT EXISTS updated_at TIMESTAMPTZ;
CREATE INDEX IF NOT EXISTS answer_checks_windows_idx ON answer_installation_checks (windows_answer_id,id DESC) WHERE windows_answer_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS answer_checks_ubuntu_idx ON answer_installation_checks (ubuntu_autoinstall_id,id DESC) WHERE ubuntu_autoinstall_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS answer_checks_profile_idx ON answer_installation_checks (COALESCE(windows_answer_id,0), COALESCE(ubuntu_autoinstall_id,0), COALESCE(windows_profile_id,0), profile_title, id DESC);

CREATE TABLE IF NOT EXISTS image_migrations (
 id TEXT PRIMARY KEY,
 source_storage_id BIGINT NOT NULL CHECK (source_storage_id > 0),
 path TEXT NOT NULL,
 target_storage_id BIGINT NOT NULL CHECK (target_storage_id > 0),
 state TEXT NOT NULL CHECK (state IN ('copying', 'ready_to_rebind', 'rebinding', 'completed', 'failed', 'canceled')),
 total_bytes BIGINT NOT NULL DEFAULT 0,
 copied_bytes BIGINT NOT NULL DEFAULT 0,
 error TEXT NOT NULL DEFAULT '',
 user_id BIGINT REFERENCES users(id) ON DELETE SET NULL,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS image_migrations_active_idx ON image_migrations (source_storage_id, path, state);

CREATE TABLE IF NOT EXISTS maintenance_locks (
 id BIGSERIAL PRIMARY KEY,
 scope TEXT NOT NULL CHECK (scope IN ('storage', 'image')),
 storage_id BIGINT NOT NULL CHECK (storage_id > 0),
 image_path TEXT NOT NULL DEFAULT '',
 reason TEXT NOT NULL DEFAULT '',
 created_by BIGINT REFERENCES users(id) ON DELETE SET NULL,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 CONSTRAINT maintenance_locks_scope_path_check CHECK (
  (scope = 'storage' AND image_path = '') OR
  (scope = 'image' AND image_path <> '')
 ),
 UNIQUE (scope, storage_id, image_path)
);

CREATE TABLE IF NOT EXISTS system_events (
 id BIGSERIAL PRIMARY KEY,
 occurred_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 severity TEXT NOT NULL CHECK (severity IN ('error', 'warning', 'info')),
 category TEXT NOT NULL CHECK (category IN ('storage', 'service', 'network', 'task')),
 source_key TEXT NOT NULL DEFAULT '',
 title TEXT NOT NULL,
 detail TEXT NOT NULL DEFAULT '',
 link TEXT NOT NULL DEFAULT '',
 resolved_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS system_events_occurred_idx ON system_events (occurred_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS system_events_severity_idx ON system_events (severity, occurred_at DESC);
CREATE INDEX IF NOT EXISTS system_events_active_idx ON system_events (severity, occurred_at DESC) WHERE resolved_at IS NULL;

ALTER TABLE users ADD COLUMN IF NOT EXISTS fs_access_mode TEXT NOT NULL DEFAULT 'none'
	CHECK (fs_access_mode IN ('none', 'ro', 'rw'));
ALTER TABLE users ADD COLUMN IF NOT EXISTS fs_password_hash TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN IF NOT EXISTS fs_password_changed_at TIMESTAMPTZ;

CREATE TABLE IF NOT EXISTS file_server_settings (
	id SMALLINT PRIMARY KEY CHECK (id = 1),
	smb_enabled BOOLEAN NOT NULL DEFAULT FALSE,
	sftp_enabled BOOLEAN NOT NULL DEFAULT FALSE,
	sftp_port INT NOT NULL DEFAULT 2022 CHECK (sftp_port BETWEEN 1024 AND 65535),
	updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
INSERT INTO file_server_settings (id, smb_enabled, sftp_enabled, sftp_port)
VALUES (1, FALSE, FALSE, 2022)
ON CONFLICT (id) DO NOTHING;

-- External authentication: Active Directory / LDAP and Keycloak (OIDC).
ALTER TABLE users ADD COLUMN IF NOT EXISTS auth_source TEXT NOT NULL DEFAULT 'local';
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_auth_source_check;
ALTER TABLE users ADD CONSTRAINT users_auth_source_check CHECK (auth_source IN ('local', 'ldap', 'keycloak'));
ALTER TABLE users ADD COLUMN IF NOT EXISTS external_id TEXT;
ALTER TABLE users ADD COLUMN IF NOT EXISTS display_name TEXT NOT NULL DEFAULT '';
ALTER TABLE users ALTER COLUMN password_hash DROP NOT NULL;
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_password_hash_source_check;
ALTER TABLE users ADD CONSTRAINT users_password_hash_source_check CHECK (
	(auth_source = 'local' AND password_hash IS NOT NULL AND password_hash <> '') OR
	(auth_source <> 'local' AND password_hash IS NULL)
);
DROP INDEX IF EXISTS users_username_lower_idx;
CREATE UNIQUE INDEX IF NOT EXISTS users_local_username_lower_idx ON users (lower(username)) WHERE auth_source = 'local';
CREATE UNIQUE INDEX IF NOT EXISTS users_external_identity_idx ON users (auth_source, external_id) WHERE auth_source <> 'local';

ALTER TABLE sessions ADD COLUMN IF NOT EXISTS auth_source TEXT NOT NULL DEFAULT 'local';
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS external_sid TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS sessions_auth_source_idx ON sessions (auth_source);
CREATE INDEX IF NOT EXISTS sessions_external_sid_idx ON sessions (external_sid) WHERE external_sid <> '';

ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS actor_name TEXT NOT NULL DEFAULT '';
ALTER TABLE menu_versions ADD COLUMN IF NOT EXISTS author_name TEXT NOT NULL DEFAULT '';

ALTER TABLE system_events DROP CONSTRAINT IF EXISTS system_events_category_check;
ALTER TABLE system_events ADD CONSTRAINT system_events_category_check
	CHECK (category IN ('storage', 'service', 'network', 'task', 'auth', 'mail', 'api'));

CREATE TABLE IF NOT EXISTS auth_integrations (
	provider TEXT PRIMARY KEY CHECK (provider IN ('ldap', 'keycloak')),
	enabled BOOLEAN NOT NULL DEFAULT FALSE,
	config_json JSONB NOT NULL DEFAULT '{}'::jsonb,
	secrets_enc BYTEA,
	last_test_at TIMESTAMPTZ,
	last_test_ok BOOLEAN,
	last_test_detail TEXT NOT NULL DEFAULT '',
	updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS oidc_login_states (
	state TEXT PRIMARY KEY,
	nonce TEXT NOT NULL,
	code_verifier TEXT NOT NULL,
	created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
	expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS oidc_login_states_expires_idx ON oidc_login_states (expires_at);

CREATE TABLE IF NOT EXISTS oidc_logout_jti (
	jti_hash TEXT PRIMARY KEY,
	expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS oidc_logout_jti_expires_idx ON oidc_logout_jti (expires_at);

-- Local two-factor authentication (TOTP RFC 6238) and single-use recovery codes.
ALTER TABLE users ADD COLUMN IF NOT EXISTS totp_secret_enc BYTEA;
ALTER TABLE users ADD COLUMN IF NOT EXISTS totp_enabled BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE users ADD COLUMN IF NOT EXISTS totp_enabled_at TIMESTAMPTZ;
ALTER TABLE users ADD COLUMN IF NOT EXISTS totp_last_step BIGINT NOT NULL DEFAULT 0;

ALTER TABLE password_policy ADD COLUMN IF NOT EXISTS totp_policy TEXT NOT NULL DEFAULT 'off';
ALTER TABLE password_policy DROP CONSTRAINT IF EXISTS password_policy_totp_policy_check;
ALTER TABLE password_policy ADD CONSTRAINT password_policy_totp_policy_check
	CHECK (totp_policy IN ('off', 'admins', 'all'));

CREATE TABLE IF NOT EXISTS user_recovery_codes (
	id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	code_hash TEXT NOT NULL CHECK (code_hash ~ '^[0-9a-f]{64}$'),
	used_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS user_recovery_codes_user_idx ON user_recovery_codes (user_id) WHERE used_at IS NULL;

CREATE TABLE IF NOT EXISTS login_2fa_challenges (
	token_hash TEXT PRIMARY KEY,
	user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	expires_at TIMESTAMPTZ NOT NULL,
	attempts INT NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS login_2fa_challenges_expires_idx ON login_2fa_challenges (expires_at);

-- Trusted browsers for two-factor authentication (2FA).
CREATE TABLE IF NOT EXISTS user_trusted_browsers (
	id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	token_hash TEXT NOT NULL UNIQUE CHECK (token_hash ~ '^[0-9a-f]{64}$'),
	user_agent TEXT NOT NULL DEFAULT '',
	created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
	last_used_at TIMESTAMPTZ NOT NULL DEFAULT now(),
	expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS user_trusted_browsers_user_idx ON user_trusted_browsers (user_id);
CREATE INDEX IF NOT EXISTS user_trusted_browsers_token_idx ON user_trusted_browsers (token_hash);
CREATE INDEX IF NOT EXISTS user_trusted_browsers_expires_idx ON user_trusted_browsers (expires_at);

-- Split Windows boot.wim and install.wim/.esd management and independent swap support.
CREATE TABLE IF NOT EXISTS windows_boot_images (
	id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	source_kind TEXT NOT NULL CHECK (source_kind IN ('iso', 'file')),
	windows_profile_id BIGINT UNIQUE REFERENCES windows_profiles(id) ON DELETE CASCADE,
	storage_id BIGINT CHECK (storage_id IS NULL OR storage_id > 0),
	path TEXT NOT NULL DEFAULT '',
	storage_root TEXT NOT NULL DEFAULT '',
	size_bytes BIGINT NOT NULL DEFAULT 0 CHECK (size_bytes >= 0),
	modified_at TIMESTAMPTZ,
	title TEXT NOT NULL CHECK (btrim(title) <> ''),
	sha256 TEXT NOT NULL DEFAULT '' CHECK (sha256 = '' OR sha256 ~ '^[0-9a-f]{64}$'),
	has_setup_exe BOOLEAN NOT NULL DEFAULT FALSE,
	wim_info JSONB NOT NULL DEFAULT '{}'::jsonb,
	state TEXT NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'preparing', 'ready', 'error', 'unavailable')),
	last_error TEXT NOT NULL DEFAULT '',
	created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
	CHECK (
		(source_kind = 'iso' AND windows_profile_id IS NOT NULL AND storage_id IS NULL AND path = '')
		OR (source_kind = 'file' AND windows_profile_id IS NULL AND storage_id IS NOT NULL AND btrim(path) <> '')
	)
);
CREATE UNIQUE INDEX IF NOT EXISTS windows_boot_images_file_uniq
	ON windows_boot_images (storage_id, path) WHERE source_kind = 'file';

CREATE TABLE IF NOT EXISTS windows_install_images (
	id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	storage_id BIGINT NOT NULL CHECK (storage_id > 0),
	path TEXT NOT NULL CHECK (btrim(path) <> ''),
	storage_root TEXT NOT NULL,
	install_file TEXT NOT NULL CHECK (install_file IN ('install.wim', 'install.esd')),
	size_bytes BIGINT NOT NULL CHECK (size_bytes > 0),
	modified_at TIMESTAMPTZ NOT NULL,
	title TEXT NOT NULL CHECK (btrim(title) <> ''),
	wim_info JSONB NOT NULL DEFAULT '{}'::jsonb,
	state TEXT NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'preparing', 'ready', 'error', 'unavailable')),
	last_error TEXT NOT NULL DEFAULT '',
	created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
	UNIQUE (storage_id, path)
);

ALTER TABLE boot_profiles DROP CONSTRAINT IF EXISTS boot_profiles_kind_check;
ALTER TABLE boot_profiles ADD CONSTRAINT boot_profiles_kind_check
	CHECK (kind IN ('windows_iso', 'winpe_iso', 'custom_winpe_iso', 'custom_winpe_wim', 'ubuntu_builtin', 'ubuntu_iso', 'windows_wim'));

CREATE TABLE IF NOT EXISTS windows_install_boot_profiles (
	boot_profile_id BIGINT PRIMARY KEY REFERENCES boot_profiles(id) ON DELETE CASCADE,
	install_image_id BIGINT NOT NULL UNIQUE REFERENCES windows_install_images(id) ON DELETE RESTRICT
);

CREATE TABLE IF NOT EXISTS windows_custom_winpe_boot_profiles (
	boot_profile_id BIGINT PRIMARY KEY REFERENCES boot_profiles(id) ON DELETE CASCADE,
	boot_image_id BIGINT NOT NULL UNIQUE REFERENCES windows_boot_images(id) ON DELETE RESTRICT
);

ALTER TABLE windows_installation_options
	ADD COLUMN IF NOT EXISTS boot_image_id BIGINT REFERENCES windows_boot_images(id) ON DELETE RESTRICT;
ALTER TABLE windows_installation_options
	ADD COLUMN IF NOT EXISTS install_image_id BIGINT REFERENCES windows_install_images(id) ON DELETE RESTRICT;
CREATE INDEX IF NOT EXISTS windows_installation_options_boot_image_idx
	ON windows_installation_options (boot_image_id) WHERE boot_image_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS windows_installation_options_install_image_idx
	ON windows_installation_options (install_image_id) WHERE install_image_id IS NOT NULL;

INSERT INTO windows_boot_images (source_kind, windows_profile_id, title, has_setup_exe, state)
SELECT 'iso', id, COALESCE(NULLIF(btrim(title), ''), 'Windows ISO #' || id::text), TRUE, 'ready'
FROM windows_profiles
WHERE boot_mode = '' AND state = 'ready'
ON CONFLICT (windows_profile_id) DO NOTHING;

CREATE TABLE IF NOT EXISTS windows_os_driver_packs (
	id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	slug TEXT NOT NULL UNIQUE CHECK (slug ~ '^[A-Za-z0-9._-]{1,120}$'),
	title TEXT NOT NULL DEFAULT '',
	description TEXT NOT NULL DEFAULT '',
	source_kind TEXT NOT NULL DEFAULT 'fs' CHECK (source_kind IN ('web', 'fs')),
	is_common BOOLEAN NOT NULL DEFAULT FALSE,
	enabled BOOLEAN NOT NULL DEFAULT FALSE,
	disabled_entries TEXT[] NOT NULL DEFAULT '{}',
	model_patterns TEXT[] NOT NULL DEFAULT '{}',
	inf_count INT NOT NULL DEFAULT 0 CHECK (inf_count >= 0),
	file_count INT NOT NULL DEFAULT 0 CHECK (file_count >= 0),
	size_bytes BIGINT NOT NULL DEFAULT 0 CHECK (size_bytes >= 0),
	author TEXT NOT NULL DEFAULT '',
	created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
	updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS windows_os_driver_packs_common_idx
	ON windows_os_driver_packs (is_common DESC, lower(title), id);

ALTER TABLE windows_installation_options
	ADD COLUMN IF NOT EXISTS os_drivers_mode TEXT NOT NULL DEFAULT 'off';
ALTER TABLE windows_installation_options
	DROP CONSTRAINT IF EXISTS windows_installation_options_os_drivers_mode_check;
ALTER TABLE windows_installation_options
	ADD CONSTRAINT windows_installation_options_os_drivers_mode_check
	CHECK (os_drivers_mode IN ('off', 'auto', 'manual'));
ALTER TABLE windows_installation_options
	ADD COLUMN IF NOT EXISTS os_driver_pack_ids BIGINT[] NOT NULL DEFAULT '{}';

CREATE TABLE IF NOT EXISTS installation_revisions (
	installation_id BIGINT NOT NULL REFERENCES installations(id) ON DELETE CASCADE,
	version BIGINT NOT NULL CHECK (version > 0),
	changed_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
	actor_id BIGINT REFERENCES users(id) ON DELETE SET NULL,
	actor_name TEXT NOT NULL DEFAULT '',
	kind TEXT NOT NULL CHECK (kind IN ('created', 'edited', 'restored')),
	restored_from_version BIGINT,
	changes JSONB NOT NULL CHECK (jsonb_typeof(changes) = 'array'),
	snapshot JSONB,
	CHECK (kind IN ('created', 'restored') OR jsonb_array_length(changes) > 0),
	PRIMARY KEY (installation_id, version)
);

CREATE TABLE IF NOT EXISTS secure_boot_certs (
    id BIGSERIAL PRIMARY KEY,
    state TEXT NOT NULL CHECK (state IN ('pending_csr', 'active', 'archived')),
    source TEXT NOT NULL CHECK (source IN ('generated', 'csr', 'imported')),
    owner_guid TEXT NOT NULL,
    subject TEXT NOT NULL,
    issuer TEXT NOT NULL DEFAULT '',
    cert_sha256 TEXT NOT NULL DEFAULT '',
    cert_der BYTEA,
    csr_pem BYTEA,
    key_enc BYTEA NOT NULL,
    not_before TIMESTAMPTZ,
    not_after TIMESTAMPTZ,
    created_by TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    activated_at TIMESTAMPTZ
);

CREATE UNIQUE INDEX IF NOT EXISTS secure_boot_certs_one_active_idx
    ON secure_boot_certs (state) WHERE state = 'active';

CREATE UNIQUE INDEX IF NOT EXISTS secure_boot_certs_one_pending_csr_idx
    ON secure_boot_certs (state) WHERE state = 'pending_csr';

CREATE TABLE IF NOT EXISTS post_scripts (
    id BIGSERIAL PRIMARY KEY,
    os_kind TEXT NOT NULL CHECK (os_kind IN ('windows', 'ubuntu')),
    name TEXT NOT NULL CHECK (char_length(name) BETWEEN 1 AND 120),
    description TEXT NOT NULL DEFAULT '' CHECK (char_length(description) <= 400),
    script_type TEXT NOT NULL CHECK (script_type IN ('Ps1', 'Cmd', 'Reg', 'Vbs', 'Sh')),
    phase TEXT NOT NULL DEFAULT 'System',
    content TEXT NOT NULL DEFAULT '',
    sha256 TEXT NOT NULL CHECK (sha256 ~ '^[0-9a-f]{64}$'),
    created_by BIGINT REFERENCES users(id) ON DELETE SET NULL,
    updated_by BIGINT REFERENCES users(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS post_scripts_os_updated_idx
    ON post_scripts (os_kind, updated_at DESC, id DESC);

CREATE TABLE IF NOT EXISTS post_script_links (
    post_script_id BIGINT NOT NULL REFERENCES post_scripts(id) ON DELETE CASCADE,
    answer_kind TEXT NOT NULL CHECK (answer_kind IN ('windows', 'ubuntu')),
    answer_id BIGINT NOT NULL CHECK (answer_id > 0),
    slot_index INTEGER NOT NULL DEFAULT 0 CHECK (slot_index >= 0),
    synced_sha256 TEXT NOT NULL CHECK (synced_sha256 ~ '^[0-9a-f]{64}$'),
    content_sha256 TEXT NOT NULL CHECK (content_sha256 ~ '^[0-9a-f]{64}$'),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (answer_kind, answer_id, slot_index)
);

CREATE INDEX IF NOT EXISTS post_script_links_script_idx
    ON post_script_links (post_script_id);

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

CREATE TABLE IF NOT EXISTS software_bundles (
    id          BIGSERIAL PRIMARY KEY,
    name        TEXT NOT NULL UNIQUE,
    description TEXT NOT NULL DEFAULT '',
    target_os   TEXT NOT NULL DEFAULT 'windows' CHECK (target_os IN ('windows', 'ubuntu', 'any')),
    created_by  TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_by  TEXT NOT NULL DEFAULT '',
    updated_at  TIMESTAMPTZ
);

CREATE TABLE IF NOT EXISTS software_bundle_packages (
    bundle_id  BIGINT NOT NULL REFERENCES software_bundles(id) ON DELETE CASCADE,
    package_id BIGINT NOT NULL REFERENCES software_packages(id) ON DELETE RESTRICT,
    sort_order INT NOT NULL DEFAULT 0,
    PRIMARY KEY (bundle_id, package_id)
);

CREATE INDEX IF NOT EXISTS idx_software_bundle_packages_bundle
    ON software_bundle_packages (bundle_id, sort_order, package_id);

CREATE INDEX IF NOT EXISTS idx_software_bundle_packages_pkg
    ON software_bundle_packages (package_id);

CREATE TABLE IF NOT EXISTS installation_software_items (
    id              BIGSERIAL PRIMARY KEY,
    installation_id BIGINT NOT NULL REFERENCES installations(id) ON DELETE CASCADE,
    item_kind       TEXT NOT NULL CHECK (item_kind IN ('package', 'bundle')),
    package_id      BIGINT REFERENCES software_packages(id) ON DELETE RESTRICT,
    bundle_id       BIGINT REFERENCES software_bundles(id) ON DELETE RESTRICT,
    sort_order      INT NOT NULL DEFAULT 0,
    CHECK (
        (item_kind = 'package' AND package_id IS NOT NULL AND bundle_id IS NULL) OR
        (item_kind = 'bundle'  AND bundle_id  IS NOT NULL AND package_id IS NULL)
    )
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_installation_software_items_uniq_pkg
    ON installation_software_items (installation_id, package_id)
    WHERE package_id IS NOT NULL;

CREATE UNIQUE INDEX IF NOT EXISTS idx_installation_software_items_uniq_bundle
    ON installation_software_items (installation_id, bundle_id)
    WHERE bundle_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_installation_software_items_inst
    ON installation_software_items (installation_id, sort_order, id);

CREATE INDEX IF NOT EXISTS idx_installation_software_items_bundle
    ON installation_software_items (bundle_id)
    WHERE bundle_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS post_script_sync_batches (
    id                  BIGSERIAL PRIMARY KEY,
    post_script_id      BIGINT NOT NULL REFERENCES post_scripts(id) ON DELETE CASCADE,
    post_script_version BIGINT NOT NULL DEFAULT 0,
    actor_id            BIGINT REFERENCES users(id) ON DELETE SET NULL,
    actor_name          TEXT NOT NULL DEFAULT '',
    created_at          TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    rolled_back_at      TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS post_script_sync_batches_script_idx
    ON post_script_sync_batches (post_script_id, created_at DESC, id DESC);

CREATE TABLE IF NOT EXISTS script_revisions (
    id                    BIGSERIAL PRIMARY KEY,
    entity_kind           TEXT NOT NULL CHECK (entity_kind IN ('windows_answer', 'ubuntu_autoinstall', 'post_script', 'linux_answer')),
    entity_id             BIGINT NOT NULL CHECK (entity_id > 0),
    version               BIGINT NOT NULL CHECK (version > 0),
    changed_at            TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    actor_id              BIGINT REFERENCES users(id) ON DELETE SET NULL,
    actor_name            TEXT NOT NULL DEFAULT '',
    kind                  TEXT NOT NULL CHECK (kind IN ('created', 'edited', 'metadata', 'synced', 'restored')),
    restored_from_version BIGINT,
    sync_batch_id         BIGINT REFERENCES post_script_sync_batches(id) ON DELETE SET NULL,
    note                  TEXT NOT NULL DEFAULT '',
    title                 TEXT NOT NULL DEFAULT '',
    description           TEXT NOT NULL DEFAULT '',
    meta                  JSONB NOT NULL DEFAULT '{}'::jsonb,
    content               TEXT,
    sha256                TEXT NOT NULL DEFAULT '',
    UNIQUE (entity_kind, entity_id, version)
);

CREATE INDEX IF NOT EXISTS script_revisions_entity_idx
    ON script_revisions (entity_kind, entity_id, version DESC);

CREATE INDEX IF NOT EXISTS script_revisions_sync_batch_idx
    ON script_revisions (sync_batch_id)
    WHERE sync_batch_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS network_config_revisions (
    version               BIGINT PRIMARY KEY CHECK (version > 0),
    applied_at            TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    actor_id              BIGINT REFERENCES users(id) ON DELETE SET NULL,
    actor_name            TEXT NOT NULL DEFAULT '',
    kind                  TEXT NOT NULL CHECK (kind IN ('applied', 'restored')),
    restored_from_version BIGINT,
    summary               TEXT NOT NULL DEFAULT '',
    config                JSONB NOT NULL
);

CREATE INDEX IF NOT EXISTS network_config_revisions_applied_idx
    ON network_config_revisions (version DESC);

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

CREATE TABLE IF NOT EXISTS schema_migrations (
    id TEXT PRIMARY KEY,
    sha256 TEXT NOT NULL CHECK (sha256 ~ '^[0-9a-f]{64}$'),
    applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

