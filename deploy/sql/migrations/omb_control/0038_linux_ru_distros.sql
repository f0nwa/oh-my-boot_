-- Support Russian Linux distributions: RED OS (rhel_anaconda), Astra Linux (astra_installer), ALT Linux (alt_propagator + alterator).

ALTER TABLE linux_sources DROP CONSTRAINT IF EXISTS linux_sources_family_check;
ALTER TABLE linux_sources ADD CONSTRAINT linux_sources_family_check
    CHECK (family IN ('debian_netboot', 'debian_repo', 'live_sysrescue', 'live_clonezilla', 'live_gparted', 'live_debian', 'rhel_anaconda', 'astra_installer', 'alt_propagator'));

ALTER TABLE linux_answers DROP CONSTRAINT IF EXISTS linux_answers_format_check;
ALTER TABLE linux_answers ADD CONSTRAINT linux_answers_format_check
    CHECK (format IN ('preseed', 'kickstart', 'alterator'));
