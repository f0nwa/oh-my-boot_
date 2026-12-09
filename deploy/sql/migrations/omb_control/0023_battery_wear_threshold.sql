ALTER TABLE machine_attention_policy ADD COLUMN IF NOT EXISTS battery_wear_threshold_pct INT NOT NULL DEFAULT 60 CHECK (battery_wear_threshold_pct >= 10 AND battery_wear_threshold_pct <= 95);
