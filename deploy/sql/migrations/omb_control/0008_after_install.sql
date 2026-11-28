ALTER TABLE installations
    ADD COLUMN IF NOT EXISTS after_install_server TEXT NOT NULL DEFAULT 'inherit'
        CHECK (after_install_server IN ('inherit', 'on', 'off')),
    ADD COLUMN IF NOT EXISTS after_install_client TEXT NOT NULL DEFAULT 'inherit'
        CHECK (after_install_client IN ('inherit', 'on', 'off'));
