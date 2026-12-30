-- Restore memtest_iso and linux_iso in boot_profiles_kind_check for fresh installs (including OVA)
-- where deploy/sql/control.sql previously overwrote the constraint with an older list.

ALTER TABLE boot_profiles DROP CONSTRAINT IF EXISTS boot_profiles_kind_check;
ALTER TABLE boot_profiles ADD CONSTRAINT boot_profiles_kind_check
    CHECK (kind IN ('windows_iso', 'winpe_iso', 'custom_winpe_iso', 'custom_winpe_wim', 'ubuntu_builtin', 'ubuntu_iso', 'windows_wim', 'memtest_iso', 'linux_iso'));
