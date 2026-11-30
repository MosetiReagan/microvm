CREATE TABLE IF NOT EXISTS signatures (
    version_id bigint NOT NULL REFERENCES artifact_versions(version_id) ON DELETE CASCADE,
    key_id text NOT NULL,
    envelope jsonb NOT NULL,
    verified boolean NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY(version_id,key_id)
);
