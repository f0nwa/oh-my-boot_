-- Add per-machine history clear timestamp to hide older journald DHCP/TFTP and SMB entries.
ALTER TABLE machines ADD COLUMN IF NOT EXISTS history_cleared_at TIMESTAMPTZ;
