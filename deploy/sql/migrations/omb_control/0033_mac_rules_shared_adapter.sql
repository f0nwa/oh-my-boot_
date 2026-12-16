-- Support 6-byte full MACs in MAC prefix rules and explicit shared_adapter flag
-- for portable USB-Ethernet adapters and docking stations.
ALTER TABLE mac_prefix_rules
    ADD COLUMN IF NOT EXISTS shared_adapter BOOLEAN NOT NULL DEFAULT FALSE;

ALTER TABLE mac_prefix_rule_prefixes
    DROP CONSTRAINT IF EXISTS mac_prefix_rule_prefixes_prefix_check;

ALTER TABLE mac_prefix_rule_prefixes
    ADD CONSTRAINT mac_prefix_rule_prefixes_prefix_check
    CHECK (prefix ~ '^[0-9a-f]{2}(:[0-9a-f]{2}){2,5}$');
