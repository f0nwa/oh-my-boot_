CREATE TABLE IF NOT EXISTS post_scripts (
    id BIGSERIAL PRIMARY KEY,
    os_kind TEXT NOT NULL CHECK (os_kind IN ('windows', 'ubuntu')),
    name TEXT NOT NULL CHECK (char_length(name) BETWEEN 1 AND 120),
    description TEXT NOT NULL DEFAULT '' CHECK (char_length(description) <= 400),
    script_type TEXT NOT NULL CHECK (script_type IN ('Ps1', 'Cmd', 'Reg', 'Vbs', 'Sh')),
    phase TEXT NOT NULL DEFAULT 'System',
    content TEXT NOT NULL DEFAULT '',
    sha256 TEXT NOT NULL CHECK (sha256 ~ '^[0-9a-f]{64}$'),
    created_by BIGINT REFERENCES users(id) ON DELETE SET NULL,
    updated_by BIGINT REFERENCES users(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS post_scripts_os_updated_idx
    ON post_scripts (os_kind, updated_at DESC, id DESC);

CREATE TABLE IF NOT EXISTS post_script_links (
    post_script_id BIGINT NOT NULL REFERENCES post_scripts(id) ON DELETE CASCADE,
    answer_kind TEXT NOT NULL CHECK (answer_kind IN ('windows', 'ubuntu')),
    answer_id BIGINT NOT NULL CHECK (answer_id > 0),
    slot_index INTEGER NOT NULL DEFAULT 0 CHECK (slot_index >= 0),
    synced_sha256 TEXT NOT NULL CHECK (synced_sha256 ~ '^[0-9a-f]{64}$'),
    content_sha256 TEXT NOT NULL CHECK (content_sha256 ~ '^[0-9a-f]{64}$'),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (answer_kind, answer_id, slot_index)
);

CREATE INDEX IF NOT EXISTS post_script_links_script_idx
    ON post_script_links (post_script_id);
