CREATE TABLE IF NOT EXISTS answer_script_stats (
    kind TEXT NOT NULL CHECK (kind IN ('windows', 'ubuntu', 'linux')),
    ref_key TEXT NOT NULL CHECK (ref_key <> ''),
    applied_count BIGINT NOT NULL DEFAULT 0,
    last_applied_at TIMESTAMPTZ,
    PRIMARY KEY (kind, ref_key)
);

WITH parsed AS (
    SELECT
        e.occurred_at,
        CASE
            WHEN split_part(e.path, '?', 1) ~ '^/assets/windows-answers/[1-9][0-9]*/([0-9a-f]{64}/)?omb-answer\.xml$'
                THEN 'windows'
            WHEN split_part(e.path, '?', 1) ~ '^/assets/ubuntu-autoinstall/[1-9][0-9]*/[0-9a-f]{64}/(mac/[0-9a-fA-F]{12}/)?user-data$'
                THEN 'ubuntu'
            WHEN split_part(e.path, '?', 1) ~ '^/boot/linux/[1-9][0-9]*/[0-9a-f]{64}/mac/[0-9a-fA-F]{12}/(preseed\.cfg|ks\.cfg|autoinstall\.scm)$'
                THEN 'linux'
            ELSE NULL
        END AS kind,
        CASE
            WHEN split_part(e.path, '?', 1) ~ '^/assets/windows-answers/[1-9][0-9]*/([0-9a-f]{64}/)?omb-answer\.xml$'
                THEN substring(split_part(e.path, '?', 1) FROM '^/assets/windows-answers/([1-9][0-9]*)/')
            WHEN split_part(e.path, '?', 1) ~ '^/assets/ubuntu-autoinstall/[1-9][0-9]*/[0-9a-f]{64}/(mac/[0-9a-fA-F]{12}/)?user-data$'
                THEN 'inst:'
                     || substring(split_part(e.path, '?', 1) FROM '^/assets/ubuntu-autoinstall/([1-9][0-9]*)/')
                     || ':'
                     || substring(split_part(e.path, '?', 1) FROM '^/assets/ubuntu-autoinstall/[1-9][0-9]*/([0-9a-f]{64})/')
            WHEN split_part(e.path, '?', 1) ~ '^/boot/linux/[1-9][0-9]*/[0-9a-f]{64}/mac/[0-9a-fA-F]{12}/(preseed\.cfg|ks\.cfg|autoinstall\.scm)$'
                THEN 'inst:'
                     || substring(split_part(e.path, '?', 1) FROM '^/boot/linux/([1-9][0-9]*)/')
                     || ':'
                     || substring(split_part(e.path, '?', 1) FROM '^/boot/linux/[1-9][0-9]*/([0-9a-f]{64})/')
            ELSE NULL
        END AS ref_key
    FROM boot_events e
    WHERE e.kind = 'asset'
      AND ((e.status = 200 AND e.size > 0) OR e.status = 0)
)
INSERT INTO answer_script_stats (kind, ref_key, applied_count, last_applied_at)
SELECT
    kind,
    ref_key,
    COUNT(*)::BIGINT AS applied_count,
    MAX(occurred_at) AS last_applied_at
FROM parsed
WHERE kind IS NOT NULL AND ref_key IS NOT NULL AND ref_key <> ''
GROUP BY kind, ref_key
ON CONFLICT (kind, ref_key) DO NOTHING;
