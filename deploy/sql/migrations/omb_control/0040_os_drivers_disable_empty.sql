ALTER TABLE windows_os_driver_packs
	ALTER COLUMN enabled SET DEFAULT FALSE;

UPDATE windows_os_driver_packs
SET enabled = FALSE,
    updated_at = now()
WHERE inf_count = 0 AND enabled = TRUE;
