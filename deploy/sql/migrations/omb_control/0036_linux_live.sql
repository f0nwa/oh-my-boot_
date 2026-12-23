-- Support service Live Linux ISO families (SystemRescue, Clonezilla Live, GParted Live, Debian Live).

ALTER TABLE linux_sources DROP CONSTRAINT IF EXISTS linux_sources_family_check;
ALTER TABLE linux_sources ADD CONSTRAINT linux_sources_family_check
    CHECK (family IN ('debian_netboot', 'debian_repo', 'live_sysrescue', 'live_clonezilla', 'live_gparted', 'live_debian'));
