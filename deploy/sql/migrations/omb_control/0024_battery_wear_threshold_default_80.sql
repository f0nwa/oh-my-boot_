ALTER TABLE machine_attention_policy ALTER COLUMN battery_wear_threshold_pct SET DEFAULT 80;
UPDATE machine_attention_policy SET battery_wear_threshold_pct = 80 WHERE id = 1 AND battery_wear_threshold_pct = 60;
