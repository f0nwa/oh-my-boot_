CREATE TABLE IF NOT EXISTS installation_revisions (
	installation_id BIGINT NOT NULL REFERENCES installations(id) ON DELETE CASCADE,
	version BIGINT NOT NULL CHECK (version > 0),
	changed_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
	actor_id BIGINT REFERENCES users(id) ON DELETE SET NULL,
	actor_name TEXT NOT NULL DEFAULT '',
	kind TEXT NOT NULL CHECK (kind IN ('created', 'edited')),
	changes JSONB NOT NULL CHECK (jsonb_typeof(changes) = 'array'),
	CHECK (kind = 'created' OR jsonb_array_length(changes) > 0),
	PRIMARY KEY (installation_id, version)
);
