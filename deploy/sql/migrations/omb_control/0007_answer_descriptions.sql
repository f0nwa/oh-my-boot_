-- Add optional human-readable description to Windows and Ubuntu installation scripts.

ALTER TABLE windows_answer_variants
    ADD COLUMN IF NOT EXISTS description TEXT NOT NULL DEFAULT '';

ALTER TABLE ubuntu_autoinstall_files
    ADD COLUMN IF NOT EXISTS description TEXT NOT NULL DEFAULT '';
