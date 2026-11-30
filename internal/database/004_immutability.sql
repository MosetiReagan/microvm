CREATE TABLE version_tombstones(namespace text NOT NULL,name text NOT NULL,version text NOT NULL,manifest_digest text NOT NULL,deleted_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(namespace,name,version));
CREATE FUNCTION tombstone_version() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO version_tombstones(namespace,name,version,manifest_digest) SELECT namespace,name,OLD.version,OLD.manifest_digest FROM artifacts WHERE artifact_id=OLD.artifact_id ON CONFLICT DO NOTHING;
 DELETE FROM tags WHERE artifact_id=OLD.artifact_id AND version=OLD.version;
 RETURN OLD;
END;
$$;
CREATE TRIGGER immutable_version_deletion BEFORE DELETE ON artifact_versions FOR EACH ROW EXECUTE FUNCTION tombstone_version();
CREATE TABLE provenance_attestations(version_id bigint NOT NULL REFERENCES artifact_versions ON DELETE CASCADE,digest text NOT NULL,envelope jsonb NOT NULL,key_id text NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(version_id,digest));
