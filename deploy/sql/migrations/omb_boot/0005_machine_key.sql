-- Migration 0005: add cross-service hardware machine_key (uuid/serial/mac) to omb_boot tables.

ALTER TABLE boot_events ADD COLUMN IF NOT EXISTS machine_key TEXT NOT NULL DEFAULT '';
UPDATE boot_events SET machine_key = 'mac:' || mac WHERE mac <> '' AND machine_key = '';
CREATE INDEX IF NOT EXISTS boot_events_machine_key_idx ON boot_events (machine_key, occurred_at DESC);

ALTER TABLE machine_local_boot ADD COLUMN IF NOT EXISTS machine_key TEXT NOT NULL DEFAULT '';
UPDATE machine_local_boot SET machine_key = 'mac:' || mac WHERE mac <> '' AND machine_key = '';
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
     WHERE c.conrelid = 'machine_local_boot'::regclass
       AND c.contype = 'p'
     GROUP BY c.conname;
    IF pk_name IS NOT NULL AND pk_cols <> 'machine_key' THEN
        EXECUTE format('ALTER TABLE machine_local_boot DROP CONSTRAINT %I', pk_name);
        ALTER TABLE machine_local_boot ADD PRIMARY KEY (machine_key);
    END IF;
END $$;
ALTER TABLE machine_local_boot DROP CONSTRAINT IF EXISTS machine_local_boot_mac_check;
ALTER TABLE machine_local_boot ADD CONSTRAINT machine_local_boot_mac_check CHECK (mac = '' OR mac ~ '^[0-9a-f]{2}(:[0-9a-f]{2}){5}$');

ALTER TABLE install_report_tokens ADD COLUMN IF NOT EXISTS machine_key TEXT NOT NULL DEFAULT '';
UPDATE install_report_tokens SET machine_key = 'mac:' || mac WHERE mac <> '' AND machine_key = '';

ALTER TABLE install_reports ADD COLUMN IF NOT EXISTS machine_key TEXT NOT NULL DEFAULT '';
UPDATE install_reports SET machine_key = 'mac:' || mac WHERE mac <> '' AND machine_key = '';
CREATE INDEX IF NOT EXISTS install_reports_machine_key_created_at_idx ON install_reports (machine_key, created_at DESC, id DESC);
