CREATE TABLE IF NOT EXISTS secure_boot_certs (
    id BIGSERIAL PRIMARY KEY,
    state TEXT NOT NULL CHECK (state IN ('pending_csr', 'active', 'archived')),
    source TEXT NOT NULL CHECK (source IN ('generated', 'csr', 'imported')),
    owner_guid TEXT NOT NULL,
    subject TEXT NOT NULL,
    issuer TEXT NOT NULL DEFAULT '',
    cert_sha256 TEXT NOT NULL DEFAULT '',
    cert_der BYTEA,
    csr_pem BYTEA,
    key_enc BYTEA NOT NULL,
    not_before TIMESTAMPTZ,
    not_after TIMESTAMPTZ,
    created_by TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    activated_at TIMESTAMPTZ
);

CREATE UNIQUE INDEX IF NOT EXISTS secure_boot_certs_one_active_idx
    ON secure_boot_certs (state) WHERE state = 'active';

CREATE UNIQUE INDEX IF NOT EXISTS secure_boot_certs_one_pending_csr_idx
    ON secure_boot_certs (state) WHERE state = 'pending_csr';
