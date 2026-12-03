DO $$
BEGIN
    IF EXISTS (
        SELECT 1
        FROM information_schema.columns
        WHERE table_schema = current_schema()
          AND table_name = 'mac_prefix_rules'
          AND column_name = 'prefix'
    ) THEN
        ALTER TABLE mac_prefix_rules RENAME TO mac_prefix_rules_v1;

        CREATE TABLE mac_prefix_rules (
            id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
            title TEXT NOT NULL CHECK (title <> ''),
            manufacturer TEXT NOT NULL DEFAULT '',
            note TEXT NOT NULL DEFAULT '',
            network_driver TEXT NOT NULL DEFAULT '' CHECK (network_driver IN ('', 'ipxe', 'snp')),
            updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
        );

        CREATE TABLE mac_prefix_rule_prefixes (
            prefix TEXT PRIMARY KEY CHECK (prefix ~ '^[0-9a-f]{2}(:[0-9a-f]{2}){2,4}$'),
            rule_id BIGINT NOT NULL REFERENCES mac_prefix_rules(id) ON DELETE CASCADE
        );
        CREATE INDEX mac_prefix_rule_prefixes_rule_idx ON mac_prefix_rule_prefixes (rule_id);

        WITH inserted AS (
            INSERT INTO mac_prefix_rules (title, manufacturer, note, network_driver, updated_at)
            SELECT title, manufacturer, note, network_driver, updated_at
            FROM mac_prefix_rules_v1
            ORDER BY prefix
            RETURNING id
        ),
        old_numbered AS (
            SELECT prefix, ROW_NUMBER() OVER (ORDER BY prefix) AS rn
            FROM mac_prefix_rules_v1
        ),
        new_numbered AS (
            SELECT id, ROW_NUMBER() OVER (ORDER BY id) AS rn
            FROM inserted
        )
        INSERT INTO mac_prefix_rule_prefixes (prefix, rule_id)
        SELECT o.prefix, n.id
        FROM old_numbered o
        JOIN new_numbered n ON n.rn = o.rn;

        DROP TABLE mac_prefix_rules_v1;
    ELSE
        CREATE TABLE IF NOT EXISTS mac_prefix_rule_prefixes (
            prefix TEXT PRIMARY KEY CHECK (prefix ~ '^[0-9a-f]{2}(:[0-9a-f]{2}){2,4}$'),
            rule_id BIGINT NOT NULL REFERENCES mac_prefix_rules(id) ON DELETE CASCADE
        );
        CREATE INDEX IF NOT EXISTS mac_prefix_rule_prefixes_rule_idx ON mac_prefix_rule_prefixes (rule_id);
    END IF;
END $$;
