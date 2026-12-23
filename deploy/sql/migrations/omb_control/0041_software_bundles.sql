-- 0041_software_bundles.sql: Software bundles and unified ordered installation_software_items.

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

DO $$
BEGIN
    IF EXISTS (
        SELECT 1
        FROM information_schema.tables
        WHERE table_schema = 'public' AND table_name = 'installation_software_packages'
    ) THEN
        INSERT INTO installation_software_items (installation_id, item_kind, package_id, sort_order)
        SELECT installation_id, 'package', package_id, sort_order
        FROM installation_software_packages
        ON CONFLICT DO NOTHING;

        DROP TABLE installation_software_packages;
    END IF;
END $$;
