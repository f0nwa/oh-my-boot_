-- Support RHEL-family Anaconda ISOs (Rocky Linux, AlmaLinux, Fedora, CentOS Stream) and Kickstart answer files.

ALTER TABLE linux_sources DROP CONSTRAINT IF EXISTS linux_sources_family_check;
ALTER TABLE linux_sources ADD CONSTRAINT linux_sources_family_check
    CHECK (family IN ('debian_netboot', 'debian_repo', 'live_sysrescue', 'live_clonezilla', 'live_gparted', 'live_debian', 'rhel_anaconda'));

ALTER TABLE linux_answers DROP CONSTRAINT IF EXISTS linux_answers_format_check;
ALTER TABLE linux_answers ADD CONSTRAINT linux_answers_format_check
    CHECK (format IN ('preseed', 'kickstart'));
