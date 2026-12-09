-- Migration 0025: hardware-based machine identity (id + machine_key), machine_macs, and mac_overrides.

CREATE TABLE IF NOT EXISTS mac_overrides (
    mac TEXT PRIMARY KEY CHECK (mac ~ '^[0-9a-f]{2}(:[0-9a-f]{2}){5}$'),
    network_driver TEXT NOT NULL DEFAULT '' CHECK (network_driver IN ('', 'ipxe', 'snp')),
    dhcp_ignored BOOLEAN NOT NULL DEFAULT FALSE,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM information_schema.columns
        WHERE table_schema = current_schema()
          AND table_name = 'machines'
          AND column_name = 'network_driver'
    ) THEN
        INSERT INTO mac_overrides (mac, network_driver, dhcp_ignored, updated_at)
        SELECT mac, network_driver, dhcp_ignored, updated_at
          FROM machines
         WHERE mac ~ '^[0-9a-f]{2}(:[0-9a-f]{2}){5}$'
           AND (network_driver <> '' OR dhcp_ignored)
        ON CONFLICT (mac) DO UPDATE SET
            network_driver = CASE WHEN EXCLUDED.network_driver <> '' THEN EXCLUDED.network_driver ELSE mac_overrides.network_driver END,
            dhcp_ignored = mac_overrides.dhcp_ignored OR EXCLUDED.dhcp_ignored,
            updated_at = GREATEST(mac_overrides.updated_at, EXCLUDED.updated_at);
    END IF;
END $$;

ALTER TABLE machines ADD COLUMN IF NOT EXISTS id BIGINT GENERATED ALWAYS AS IDENTITY;
ALTER TABLE machines ADD COLUMN IF NOT EXISTS machine_key TEXT NOT NULL DEFAULT '';

-- Populate machine_key for existing rows (uuid -> serial -> mac), keeping uniqueness safe.
WITH candidates AS (
    SELECT mac,
           last_seen,
           CASE
               WHEN lower(trim(uuid)) ~ '^[0-9a-f-]{8,64}$'
                    AND lower(trim(uuid)) NOT IN (
                        '00000000-0000-0000-0000-000000000000',
                        'ffffffff-ffff-ffff-ffff-ffffffffffff',
                        '03000200-0400-0500-0006-000700080009'
                    )
                    AND length(regexp_replace(replace(lower(trim(uuid)), '-', ''), '^(.)\1*$', '')) > 0
               THEN 'uuid:' || lower(trim(uuid))
               WHEN length(trim(both '-' from regexp_replace(lower(trim(serial)), '[^a-z0-9._:-]+', '-', 'g'))) >= 2
                    AND lower(trim(serial)) NOT IN (
                        '', 'to be filled by o.e.m.', 'default string',
                        'system serial number', 'not specified', 'not settable',
                        'not present', 'none', 'n/a', 'unknown', '0',
                        '00000000', '000000000000', '123456789', '1234567890', '0123456789'
                    )
                    AND length(regexp_replace(trim(both '-' from regexp_replace(lower(trim(serial)), '[^a-z0-9._:-]+', '-', 'g')), '^(.)\1*$', '')) > 0
               THEN 'serial:' || left(trim(both '-' from regexp_replace(lower(trim(serial)), '[^a-z0-9._:-]+', '-', 'g')), 80)
               ELSE 'mac:' || mac
           END AS cand_key
      FROM machines
     WHERE machine_key = ''
),
dedup AS (
    SELECT mac,
           CASE
               WHEN row_number() OVER (PARTITION BY cand_key ORDER BY last_seen DESC, mac ASC) = 1
               THEN cand_key
               ELSE 'mac:' || mac
           END AS final_key
      FROM candidates
)
UPDATE machines m
   SET machine_key = d.final_key
  FROM dedup d
 WHERE m.mac = d.mac
   AND m.machine_key = '';

DO $$
DECLARE
    pk_name TEXT;
    pk_cols TEXT;
BEGIN
    SELECT c.conname,
           string_agg(a.attname, ',' ORDER BY u.ord)
      INTO pk_name, pk_cols
      FROM pg_constraint c
      JOIN unnest(c.conkey) WITH ORDINALITY AS u(attnum, ord) ON true
      JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = u.attnum
     WHERE c.conrelid = 'machines'::regclass
       AND c.contype = 'p'
     GROUP BY c.conname;
    IF pk_name IS NOT NULL AND pk_cols <> 'id' THEN
        EXECUTE format('ALTER TABLE machines DROP CONSTRAINT %I', pk_name);
        ALTER TABLE machines ADD PRIMARY KEY (id);
    END IF;
END $$;

ALTER TABLE machines DROP CONSTRAINT IF EXISTS machines_mac_check;
ALTER TABLE machines ADD CONSTRAINT machines_mac_check CHECK (mac = '' OR mac ~ '^[0-9a-f]{2}(:[0-9a-f]{2}){5}$');
CREATE UNIQUE INDEX IF NOT EXISTS machines_machine_key_uniq ON machines (machine_key);
CREATE INDEX IF NOT EXISTS machines_mac_idx ON machines (mac);

CREATE TABLE IF NOT EXISTS machine_macs (
    machine_id BIGINT NOT NULL REFERENCES machines(id) ON DELETE CASCADE,
    mac TEXT NOT NULL CHECK (mac ~ '^[0-9a-f]{2}(:[0-9a-f]{2}){5}$'),
    first_seen TIMESTAMPTZ NOT NULL,
    last_seen TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (machine_id, mac)
);
CREATE INDEX IF NOT EXISTS machine_macs_mac_idx ON machine_macs (mac);

INSERT INTO machine_macs (machine_id, mac, first_seen, last_seen)
SELECT id, mac, first_seen, last_seen
  FROM machines
 WHERE mac ~ '^[0-9a-f]{2}(:[0-9a-f]{2}){5}$'
ON CONFLICT (machine_id, mac) DO NOTHING;

ALTER TABLE machines DROP COLUMN IF EXISTS network_driver;
ALTER TABLE machines DROP COLUMN IF EXISTS dhcp_ignored;
