CREATE TABLE IF NOT EXISTS os_driver_pack_stats (
    pack_slug TEXT PRIMARY KEY CHECK (pack_slug <> ''),
    applied_count BIGINT NOT NULL DEFAULT 0,
    ok_count BIGINT NOT NULL DEFAULT 0,
    error_count BIGINT NOT NULL DEFAULT 0,
    last_applied_at TIMESTAMPTZ,
    recent_json JSONB NOT NULL DEFAULT '[]'::jsonb
);

WITH assigned_raw AS (
    SELECT DISTINCT
        e.id,
        e.occurred_at,
        e.machine_key,
        e.mac,
        split_part(
            replace(replace(btrim(elem), '%2F', '/'), '%2f', '/'),
            '/',
            1
        ) AS pack_slug
    FROM boot_events e
    CROSS JOIN LATERAL regexp_split_to_table(
        replace(
            replace(
                COALESCE(substring(e.path FROM '[?&]packs=([^&]+)'), ''),
                '%2C',
                ','
            ),
            '%2c',
            ','
        ),
        ','
    ) AS elem
    WHERE e.kind = 'os_drivers'
),
assigned AS (
    SELECT id, occurred_at, machine_key, mac, pack_slug
    FROM assigned_raw
    WHERE pack_slug ~ '^[A-Za-z0-9._-]+$'
),
runs_raw AS (
    SELECT
        e.id,
        e.occurred_at,
        e.machine_key,
        e.mac,
        split_part(
            replace(replace(COALESCE(substring(e.path FROM '[?&]pack=([^&]+)'), ''), '%2F', '/'), '%2f', '/'),
            '/',
            1
        ) AS pack_slug,
        lower(COALESCE(substring(e.path FROM '[?&]status=([^&]+)'), 'error')) AS status,
        CASE
            WHEN substring(e.path FROM '[?&]code=([0-9]+)') IS NOT NULL
            THEN substring(e.path FROM '[?&]code=([0-9]+)')::INT
            ELSE 0
        END AS code
    FROM boot_events e
    WHERE e.kind = 'os_drivers_run'
),
runs AS (
    SELECT id, occurred_at, machine_key, mac, pack_slug, status, code
    FROM runs_raw
    WHERE pack_slug ~ '^[A-Za-z0-9._-]+$'
),
assigned_agg AS (
    SELECT
        pack_slug,
        COUNT(*)::BIGINT AS applied_count,
        MAX(occurred_at) AS last_at
    FROM assigned
    GROUP BY pack_slug
),
runs_agg AS (
    SELECT
        pack_slug,
        COUNT(*) FILTER (WHERE status = 'ok')::BIGINT AS ok_count,
        COUNT(*) FILTER (WHERE status <> 'ok')::BIGINT AS error_count,
        MAX(occurred_at) AS last_at
    FROM runs
    GROUP BY pack_slug
),
all_slugs AS (
    SELECT pack_slug FROM assigned_agg
    UNION
    SELECT pack_slug FROM runs_agg
),
combined_events AS (
    SELECT pack_slug, machine_key, mac, status, code, occurred_at, 1 AS prio, id
    FROM runs
    UNION ALL
    SELECT pack_slug, machine_key, mac, 'assigned' AS status, 0 AS code, occurred_at, 0 AS prio, id
    FROM assigned
),
ranked_recent AS (
    SELECT
        pack_slug,
        machine_key,
        mac,
        status,
        code,
        occurred_at,
        ROW_NUMBER() OVER (PARTITION BY pack_slug ORDER BY occurred_at DESC, prio DESC, id DESC) AS rn
    FROM combined_events
),
recent_agg AS (
    SELECT
        pack_slug,
        jsonb_agg(
            jsonb_build_object(
                'machine_key', machine_key,
                'mac', mac,
                'status', status,
                'code', code,
                'at', occurred_at
            )
            ORDER BY occurred_at DESC, rn ASC
        ) AS recent_json
    FROM ranked_recent
    WHERE rn <= 10
    GROUP BY pack_slug
)
INSERT INTO os_driver_pack_stats (pack_slug, applied_count, ok_count, error_count, last_applied_at, recent_json)
SELECT
    s.pack_slug,
    GREATEST(COALESCE(a.applied_count, 0), COALESCE(r.ok_count, 0) + COALESCE(r.error_count, 0)),
    COALESCE(r.ok_count, 0),
    COALESCE(r.error_count, 0),
    GREATEST(a.last_at, r.last_at),
    COALESCE(rec.recent_json, '[]'::jsonb)
FROM all_slugs s
LEFT JOIN assigned_agg a ON a.pack_slug = s.pack_slug
LEFT JOIN runs_agg r ON r.pack_slug = s.pack_slug
LEFT JOIN recent_agg rec ON rec.pack_slug = s.pack_slug
ON CONFLICT (pack_slug) DO NOTHING;
