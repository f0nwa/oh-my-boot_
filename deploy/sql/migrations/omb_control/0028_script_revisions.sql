CREATE TABLE IF NOT EXISTS post_script_sync_batches (
    id                  BIGSERIAL PRIMARY KEY,
    post_script_id      BIGINT NOT NULL REFERENCES post_scripts(id) ON DELETE CASCADE,
    post_script_version BIGINT NOT NULL DEFAULT 0,
    actor_id            BIGINT REFERENCES users(id) ON DELETE SET NULL,
    actor_name          TEXT NOT NULL DEFAULT '',
    created_at          TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    rolled_back_at      TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS post_script_sync_batches_script_idx
    ON post_script_sync_batches (post_script_id, created_at DESC, id DESC);

CREATE TABLE IF NOT EXISTS script_revisions (
    id                    BIGSERIAL PRIMARY KEY,
    entity_kind           TEXT NOT NULL CHECK (entity_kind IN ('windows_answer', 'ubuntu_autoinstall', 'post_script')),
    entity_id             BIGINT NOT NULL CHECK (entity_id > 0),
    version               BIGINT NOT NULL CHECK (version > 0),
    changed_at            TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    actor_id              BIGINT REFERENCES users(id) ON DELETE SET NULL,
    actor_name            TEXT NOT NULL DEFAULT '',
    kind                  TEXT NOT NULL CHECK (kind IN ('created', 'edited', 'metadata', 'synced', 'restored')),
    restored_from_version BIGINT,
    sync_batch_id         BIGINT REFERENCES post_script_sync_batches(id) ON DELETE SET NULL,
    note                  TEXT NOT NULL DEFAULT '',
    title                 TEXT NOT NULL DEFAULT '',
    description           TEXT NOT NULL DEFAULT '',
    meta                  JSONB NOT NULL DEFAULT '{}'::jsonb,
    content               TEXT,
    sha256                TEXT NOT NULL DEFAULT '',
    UNIQUE (entity_kind, entity_id, version)
);

CREATE INDEX IF NOT EXISTS script_revisions_entity_idx
    ON script_revisions (entity_kind, entity_id, version DESC);

CREATE INDEX IF NOT EXISTS script_revisions_sync_batch_idx
    ON script_revisions (sync_batch_id)
    WHERE sync_batch_id IS NOT NULL;
