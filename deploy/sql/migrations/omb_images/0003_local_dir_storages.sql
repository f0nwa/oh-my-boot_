ALTER TABLE storages DROP CONSTRAINT IF EXISTS storages_kind_check;
ALTER TABLE storages ADD CONSTRAINT storages_kind_check CHECK (kind IN ('local','mounted','local_dir','smb','nfs'));
ALTER TABLE storages ADD COLUMN IF NOT EXISTS host_path TEXT NOT NULL DEFAULT '';
ALTER TABLE storages ADD COLUMN IF NOT EXISTS mount_point TEXT NOT NULL DEFAULT '';
ALTER TABLE storages ADD COLUMN IF NOT EXISTS fs_type TEXT NOT NULL DEFAULT '';
