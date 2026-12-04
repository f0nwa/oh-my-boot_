CREATE TABLE IF NOT EXISTS windows_os_driver_packs (
	id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	slug TEXT NOT NULL UNIQUE CHECK (slug ~ '^[A-Za-z0-9._-]{1,120}$'),
	title TEXT NOT NULL DEFAULT '',
	description TEXT NOT NULL DEFAULT '',
	source_kind TEXT NOT NULL DEFAULT 'fs' CHECK (source_kind IN ('web', 'fs')),
	is_common BOOLEAN NOT NULL DEFAULT FALSE,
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
