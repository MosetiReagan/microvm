CREATE TABLE IF NOT EXISTS api_tokens (
    token_hash bytea PRIMARY KEY,
    subject text NOT NULL,
    namespace text NOT NULL,
    role text NOT NULL CHECK (role IN ('owner','administrator','publisher','reader','host-agent')),
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz,
    revoked_at timestamptz
);

CREATE TABLE IF NOT EXISTS artifacts (
    artifact_id bigserial PRIMARY KEY,
    namespace text NOT NULL,
    name text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    archived_at timestamptz,
    UNIQUE(namespace, name)
);

CREATE TABLE IF NOT EXISTS artifact_versions (
    version_id bigserial PRIMARY KEY,
    artifact_id bigint NOT NULL REFERENCES artifacts(artifact_id) ON DELETE CASCADE,
    version text NOT NULL,
    manifest jsonb NOT NULL,
    manifest_digest text NOT NULL,
    published_by text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE(artifact_id, version)
);

CREATE TABLE IF NOT EXISTS storage_objects (
    digest text PRIMARY KEY CHECK (digest ~ '^sha256:[a-f0-9]{64}$'),
    size_bytes bigint NOT NULL CHECK (size_bytes >= 0),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS artifact_resources (
    version_id bigint NOT NULL REFERENCES artifact_versions(version_id) ON DELETE CASCADE,
    resource_name text NOT NULL,
    role text NOT NULL,
    path text NOT NULL,
    digest text NOT NULL REFERENCES storage_objects(digest),
    size_bytes bigint NOT NULL,
    PRIMARY KEY(version_id, resource_name),
    UNIQUE(version_id, path)
);

CREATE INDEX IF NOT EXISTS artifact_versions_created_idx ON artifact_versions(created_at DESC);
CREATE INDEX IF NOT EXISTS artifact_resources_digest_idx ON artifact_resources(digest);

CREATE TABLE IF NOT EXISTS audit_events (
    event_id bigserial PRIMARY KEY,
    occurred_at timestamptz NOT NULL DEFAULT now(),
    subject text NOT NULL,
    namespace text NOT NULL,
    action text NOT NULL,
    resource text NOT NULL,
    request_id text NOT NULL,
    details jsonb NOT NULL DEFAULT '{}'::jsonb
);
CREATE INDEX IF NOT EXISTS audit_events_namespace_idx ON audit_events(namespace, occurred_at DESC);

CREATE TABLE IF NOT EXISTS hosts (
    host_id text PRIMARY KEY,
    namespace text NOT NULL,
    name text NOT NULL,
    profile jsonb NOT NULL,
    source text NOT NULL CHECK (source IN ('observed','simulated')),
    last_seen_at timestamptz NOT NULL DEFAULT now(),
    revoked_at timestamptz
);

CREATE TABLE IF NOT EXISTS transfers (
    transfer_id text PRIMARY KEY,
    namespace text NOT NULL,
    host_id text NOT NULL REFERENCES hosts(host_id),
    artifact_name text NOT NULL,
    artifact_version text NOT NULL,
    status text NOT NULL CHECK (status IN ('queued','running','complete','failed','cancelled')),
    simulated boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
